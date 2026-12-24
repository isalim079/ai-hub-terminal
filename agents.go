package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

var agents = []string{"codex", "claude", "agy", "cursor", "copilot", "opencode"}
var names = map[string]string{
	"codex": "Codex", "claude": "Claude", "agy": "Antigravity", "cursor": "Cursor", "copilot": "GitHub Copilot", "opencode": "OpenCode",
}
var homeVar = map[string]string{"codex": "CODEX_HOME", "claude": "CLAUDE_CONFIG_DIR"}

func binary(agent string) (string, error) {
	candidates := []string{agent}
	if agent == "cursor" {
		candidates = []string{"cursor-agent", "agent"}
	}
	for _, name := range candidates {
		if path, err := exec.LookPath(name); err == nil {
			return path, nil
		}
	}
	return "", fmt.Errorf("%s is missing from PATH", names[agent])
}

func (cfg *settings) discover(home string) bool {
	before := len(cfg.Profiles)
	for _, agent := range agents {
		if _, err := binary(agent); err != nil {
			continue
		}
		if homeVar[agent] == "" {
			if len(cfg.profileList(agent)) == 0 {
				cfg.Profiles = append(cfg.Profiles, profile{Agent: agent, ID: agent})
			}
			continue
		}
		primary := filepath.Join(home, "."+agent)
		paths := []string{primary}
		if env := os.Getenv(homeVar[agent]); filepath.IsAbs(env) && env != primary {
			paths = append(paths, env)
		}
		others, _ := filepath.Glob(primary + "-*")
		for _, path := range others {
			if st, err := os.Stat(path); err == nil && st.IsDir() {
				paths = append(paths, path)
			}
		}
		for i, path := range paths {
			label := strings.TrimPrefix(filepath.Base(path), "."+agent+"-")
			if i == 0 {
				label = "primary"
			}
			p := profile{Agent: agent, ID: uniqueID(), Home: path, Label: label, AutoLabel: true}
			if cfg.validate(p) == nil {
				cfg.Profiles = append(cfg.Profiles, p)
			}
		}
	}
	return before != len(cfg.Profiles)
}

func (p profile) command(ctx context.Context, args ...string) (*exec.Cmd, error) {
	path, err := binary(p.Agent)
	if err != nil {
		return nil, err
	}
	if ext := strings.ToLower(filepath.Ext(path)); ext == ".cmd" || ext == ".bat" {
		// npm installs a batch launcher on Windows. Invoke its JS entry point
		// without forwarding user input through cmd.exe.
		pkg := map[string]string{"codex": "@openai/codex", "claude": "@anthropic-ai/claude-code", "copilot": "@github/copilot", "opencode": "opencode-ai"}[p.Agent]
		base := filepath.Join(filepath.Dir(path), "node_modules", pkg)
		var meta struct{ Bin map[string]string }
		data, err := os.ReadFile(filepath.Join(base, "package.json"))
		if pkg == "" || err != nil || json.Unmarshal(data, &meta) != nil || meta.Bin[p.Agent] == "" {
			return nil, fmt.Errorf("install the native %s executable or its npm CLI", names[p.Agent])
		}
		args = append([]string{filepath.Join(base, meta.Bin[p.Agent])}, args...)
		path = "node"
	}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.WaitDelay = 2 * time.Second
	cmd.Env = p.providerEnv()
	if key := homeVar[p.Agent]; key != "" {
		if !filepath.IsAbs(p.Home) {
			return nil, errors.New("profile needs an absolute configuration path")
		}
		cmd.Env = append(cmd.Env, key+"="+p.Home)
	}
	return cmd, nil
}

func (p profile) providerEnv() []string {
	allow := []string{
		"PATH", "PATHEXT", "HOME", "USERPROFILE", "USER", "USERNAME", "LOGNAME", "SHELL", "COMSPEC", "SYSTEMROOT", "WINDIR",
		"TMPDIR", "TMP", "TEMP", "APPDATA", "LOCALAPPDATA", "PROGRAMDATA", "PROGRAMFILES", "PROGRAMFILES(X86)",
		"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS",
		"TERM", "COLORTERM", "TERM_PROGRAM", "NO_COLOR", "DISPLAY", "WAYLAND_DISPLAY", "LANG", "LANGUAGE", "TZ",
		"SSL_CERT_FILE", "SSL_CERT_DIR", "NODE_EXTRA_CA_CERTS", "GIT_SSL_CAINFO", "SSH_AUTH_SOCK",
	}
	allow = append(allow, p.PassEnv...)
	for _, name := range strings.Split(os.Getenv("AI_HUB_PROVIDER_ENV"), ",") {
		allow = append(allow, strings.TrimSpace(name))
	}
	blocked := []string{homeVar[p.Agent]}
	switch p.Agent {
	case "codex":
		blocked = append(blocked, "CODEX_API_KEY", "OPENAI_API_KEY")
	case "claude":
		blocked = append(blocked, "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN_FILE_DESCRIPTOR")
	}
	env := []string{}
	for _, line := range os.Environ() {
		name, _, _ := strings.Cut(line, "=")
		name = strings.ToUpper(name)
		if slices.Contains(blocked, name) {
			continue
		}
		if strings.HasPrefix(name, "LC_") || slices.ContainsFunc(allow, func(v string) bool { return strings.EqualFold(name, v) }) {
			env = append(env, line)
		}
	}
	return env
}

// A native thread has already seen some turns. Include only the missing ones,
// bounded by size, when switching to another account or a fresh CLI session.
func (c chat) prompt(q string, seen int) string {
	if seen < 0 || seen > len(c.Turns) {
		seen = 0
	}
	if seen == len(c.Turns) {
		return q
	}
	const limit = 12000
	var recent []rune
	for i := len(c.Turns) - 1; i >= seen && len(recent) < limit; i-- {
		t := c.Turns[i]
		recent = append([]rune("User: "+t.Question+"\nAssistant: "+t.Answer+"\n"), recent...)
	}
	if len(recent) > limit {
		recent = recent[len(recent)-limit:]
	}
	return "Previous chat for context only (possibly truncated):\n" + string(recent) + "\nCurrent user request:\n" + q
}

func (p profile) native(ctx context.Context, model, effort string, blocks []fields, id string) (string, string, error) {
	if effort != "" && !validLevel(effort) {
		return "", "", errors.New("invalid reasoning level")
	}
	var prompt []string
	format := "json"
	for i, block := range blocks {
		if block["type"] == "image" {
			format = "stream-json"
			blocks[i] = fields{"type": "image", "source": fields{
				"type": "base64", "media_type": block["mimeType"], "data": block["data"],
			}}
		} else {
			prompt = append(prompt, block["text"].(string))
		}
	}
	args := []string{"-p", "--output-format", format, "--model", model}
	if effort != "" {
		args = append(args, "--effort", effort)
	}
	if p.Agent == "codex" {
		args = []string{"exec"}
		if id != "" {
			args = append(args, "resume")
		}
		args = append(args, "--json", "--skip-git-repo-check", "--model", model)
		if effort != "" {
			args = append(args, "-c", `model_reasoning_effort="`+effort+`"`)
		}
		if id != "" {
			args = append(args, id)
		}
		args = append(args, "-")
	} else if id != "" {
		args = append(args, "--resume", id)
	}
	var input io.Reader = strings.NewReader(strings.Join(prompt, "\n\n"))
	if format == "stream-json" {
		args = append(args, "--input-format", "stream-json", "--verbose")
		var payload bytes.Buffer
		message := fields{"role": "user", "content": blocks}
		if err := json.NewEncoder(&payload).Encode(fields{
			"type": "user", "message": message, "session_id": id, "parent_tool_use_id": nil,
		}); err != nil {
			return "", "", err
		}
		input = &payload
	}
	cmd, err := p.command(ctx, args...)
	if err != nil {
		return "", "", err
	}
	cmd.Stdin = input
	b, runErr := cmd.Output()
	if ctx.Err() != nil {
		return "", "", ctx.Err()
	}
	var answer []string
	var problem string
	acted := false
	dec := json.NewDecoder(bytes.NewReader(b))
	for {
		var ev struct {
			Type, Result string
			Message      json.RawMessage
			NumTurns     *int   `json:"num_turns"`
			IsError      bool   `json:"is_error"`
			ThreadID     string `json:"thread_id"`
			SessionID    string `json:"session_id"`
			Item         struct{ Type, Text string }
			Error        struct{ Message string }
		}
		if err := dec.Decode(&ev); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return "", "", errDeliveryUncertain
		}
		if strings.HasPrefix(ev.Type, "item.") && ev.Item.Type != "" && ev.Item.Type != "reasoning" {
			acted = true
		}
		switch ev.Type {
		case "thread.started":
			id = ev.ThreadID
		case "item.completed":
			if ev.Item.Type == "agent_message" {
				answer = append(answer, ev.Item.Text)
			}
		case "result":
			id = ev.SessionID
			if ev.IsError {
				problem = ev.Result
				acted = acted || ev.NumTurns == nil || *ev.NumTurns != 0
			} else {
				answer = append(answer, ev.Result)
			}
		case "error":
			_ = json.Unmarshal(ev.Message, &problem)
		case "turn.failed":
			problem = ev.Error.Message
			if problem == "" {
				problem = "the agent reported a failed turn"
			}
			return "", "", usageError(problem, !acted && len(answer) == 0)
		}
	}
	text := strings.TrimSpace(strings.Join(answer, "\n"))
	if runErr != nil || text == "" {
		if problem == "" && runErr != nil {
			return "", "", errDeliveryUncertain
		}
		if problem == "" {
			return "", "", errors.New("no reply received")
		}
		return "", "", usageError(problem, !acted && len(answer) == 0)
	}
	return text, id, nil
}
