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
	if key := homeVar[p.Agent]; key != "" {
		if !filepath.IsAbs(p.Home) {
			return nil, errors.New("profile needs an absolute configuration path")
		}
		// Keep the shell's API credentials from overriding the chosen CLI login.
		skip := map[string]bool{key: true}
		if p.Agent == "claude" {
			for _, k := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN_FILE_DESCRIPTOR"} {
				skip[k] = true
			}
		} else {
			skip["CODEX_API_KEY"] = true
			skip["OPENAI_API_KEY"] = true
		}
		cmd.Env = []string{key + "=" + p.Home}
		for _, line := range os.Environ() {
			k, _, _ := strings.Cut(line, "=")
			if !skip[strings.ToUpper(k)] {
				cmd.Env = append(cmd.Env, line)
			}
		}
	}
	return cmd, nil
}

func (p profile) login() error {
	args := []string{"login"}
	if p.Agent == "claude" {
		args = []string{"auth", "login"}
	}
	cmd, err := p.command(context.Background(), args...)
	if err != nil {
		return err
	}
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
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

func (p profile) native(ctx context.Context, model, prompt, id string) (string, string, error) {
	args := []string{"-p", "--output-format", "json", "--model", model}
	if p.Agent == "codex" {
		args = []string{"exec"}
		if id != "" {
			args = append(args, "resume")
		}
		args = append(args, "--json", "--skip-git-repo-check", "--model", model)
		if id != "" {
			args = append(args, id)
		}
		args = append(args, "-")
	} else if id != "" {
		args = append(args, "--resume", id)
	}
	cmd, err := p.command(ctx, args...)
	if err != nil {
		return "", "", err
	}
	cmd.Stdin = strings.NewReader(prompt)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	b, runErr := cmd.Output()
	if ctx.Err() != nil {
		return "", "", ctx.Err()
	}
	var answer []string
	var problem string
	dec := json.NewDecoder(bytes.NewReader(b))
	for {
		var ev struct {
			Type, Result, Message string
			IsError               bool   `json:"is_error"`
			ThreadID              string `json:"thread_id"`
			SessionID             string `json:"session_id"`
			Item                  struct{ Type, Text string }
			Error                 struct{ Message string }
		}
		if err := dec.Decode(&ev); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return "", "", fmt.Errorf("invalid reply from %s: %w", names[p.Agent], err)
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
			} else {
				answer = append(answer, ev.Result)
			}
		case "error":
			problem = ev.Message
		case "turn.failed":
			problem = ev.Error.Message
			if problem == "" {
				problem = "the agent reported a failed turn"
			}
			return "", "", errors.New(problem)
		}
	}
	text := strings.TrimSpace(strings.Join(answer, "\n"))
	if runErr != nil || text == "" {
		if problem == "" {
			problem = strings.TrimSpace(stderr.String())
		}
		if problem == "" {
			problem = "no reply received. Check the model, login and CLI version"
		}
		return "", "", errors.New(problem)
	}
	return text, id, nil
}
