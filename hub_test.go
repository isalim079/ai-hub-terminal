package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// Use this test binary as a local CLI stand-in. No provider accounts or network.
func TestMain(m *testing.M) {
	if os.Getenv("AI_HUB_TEST_AGENT") == "yes" {
		fakeCLI()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func fakeCLI() {
	args := os.Args[1:]
	if args[0] == "usage" && slices.Contains(args, "--json") {
		fmt.Println(`{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"Gemini Models","model_ids":["new","old"],"buckets":[{"id":"weekly","window":"weekly","remaining_fraction":0.42},{"id":"unknown","window":"5h"}]}]}}}`)
		return
	}
	switch os.Getenv("AI_HUB_TEST_BEHAVIOR") {
	case "signed-out":
		fmt.Println(`{"isAuthenticated":false,"loggedIn":false,"email":"old@example.test"}`)
		return
	case "truncated", "failure":
		fmt.Println(`{"type":"item.completed","item":{"type":"agent_message","text":"partial"}}`)
		if os.Getenv("AI_HUB_TEST_BEHAVIOR") == "failure" {
			fmt.Println(`{"type":"turn.failed","error":{"message":"failed"}}`)
		} else {
			fmt.Print(`{"type":`)
		}
		return
	case "hang":
		time.Sleep(time.Minute)
		return
	}
	if args[0] == "login" && slices.Contains(args, "--help") {
		fmt.Println("--device-auth --with-api-key")
		return
	}
	if args[0] == "auth" {
		if os.Getenv("AI_HUB_TEST_BEHAVIOR") == "opencode-login" && slices.Equal(args, []string{"auth", "list", "--format", "json"}) {
			fmt.Println(`[{"id":"github-copilot","name":"GitHub Copilot","connections":[{"type":"credential","label":"work"}]}]`)
			return
		}
		if args[1] == "status" {
			fmt.Println(`{"loggedIn":true,"email":"a@example.com"}`)
		}
		return
	}
	if args[0] == "login" {
		return
	}
	if args[0] == "-p" && slices.Contains(args, "--input-format") {
		if os.Getenv("AI_HUB_TEST_BEHAVIOR") == "claude-image" {
			var request struct {
				Type    string
				Message struct {
					Role    string
					Content []struct {
						Type, Text string
						Source     struct {
							Type, Data string
							MediaType  string `json:"media_type"`
						}
					}
				}
			}
			if json.NewDecoder(os.Stdin).Decode(&request) != nil || request.Type != "user" || request.Message.Role != "user" || len(request.Message.Content) != 2 {
				os.Exit(3)
			}
			prompt, image := request.Message.Content[0], request.Message.Content[1]
			data, err := base64.StdEncoding.DecodeString(image.Source.Data)
			if prompt.Type != "text" || prompt.Text != "Please review the attached files." || image.Type != "image" || image.Source.Type != "base64" || image.Source.MediaType != "image/png" || err != nil || attachmentMIME(data) != "image/png" {
				os.Exit(3)
			}
			fmt.Println(`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Image received"}]}}`)
			fmt.Println(`{"type":"result","result":"Image received","session_id":"claude-id"}`)
			return
		}
		if os.Getenv("AI_HUB_TEST_BEHAVIOR") == "efforts" {
			fmt.Println(`{"type":"control_response","response":{"response":{"models":[{"value":"sonnet","supportsEffort":true,"supportedEffortLevels":["low","high"]}]}}}`)
			return
		}
		fmt.Println(`{"type":"control_response","response":{"response":{"models":[{"value":"sonnet"},{"value":"opus"},{"value":"haiku"},{"value":"fable"}]}}}`)
		return
	}
	if args[0] == "exec" || args[0] == "-p" {
		prompt, _ := io.ReadAll(os.Stdin)
		behavior := os.Getenv("AI_HUB_TEST_BEHAVIOR")
		if args[0] == "exec" && slices.Contains(args, "limited") && (behavior == "quota" || behavior == "quota-after-tool") {
			if behavior == "quota-after-tool" {
				fmt.Println(`{"type":"item.completed","item":{"type":"command_execution"}}`)
			}
			fmt.Println(`{"type":"turn.failed","error":{"message":"Usage limit reached"}}`)
			return
		}
		label := filepath.Base(os.Getenv("CLAUDE_CONFIG_DIR"))
		if args[0] == "exec" {
			label = filepath.Base(os.Getenv("CODEX_HOME"))
		}
		answer := label + " " + strings.Join(args, " ") + " " + string(prompt)
		enc := json.NewEncoder(os.Stdout)
		if args[0] == "exec" {
			enc.Encode(fields{"type": "thread.started", "thread_id": "codex-id"})
			enc.Encode(fields{"type": "item.completed", "item": fields{"type": "agent_message", "text": answer}})
		} else {
			enc.Encode(fields{"type": "result", "result": answer, "session_id": "claude-id"})
		}
		return
	}
	behavior := os.Getenv("AI_HUB_TEST_BEHAVIOR")
	if strings.HasPrefix(behavior, "copilot-sdk") && slices.Equal(args, []string{"--server", "--stdio"}) {
		wire := &copilotFrames{in: bufio.NewReader(os.Stdin), out: os.Stdout}
		catalogue := fields{"models": []fields{{
			"id": "available-model", "name": "Available Model",
			"defaultReasoningEffort": "medium", "supportedReasoningEfforts": []string{"low", "medium"},
		}}}
		wire.Encode(fields{"method": "host.event", "params": fields{}})
		for {
			var req struct {
				ID     any
				Method string
			}
			if wire.Decode(&req) != nil {
				return
			}
			result := fields{}
			switch req.Method {
			case "models.list":
				if behavior == "copilot-sdk" {
					result = catalogue
				}
			case "session.create":
				result["sessionId"] = "sdk-check"
			case "session.model.list":
				if behavior == "copilot-sdk-session" {
					result = catalogue
				}
			case "session.destroy":
			default:
				os.Exit(4)
			}
			wire.Encode(fields{"id": req.ID, "result": result})
		}
	}
	dec := json.NewDecoder(os.Stdin)
	enc := json.NewEncoder(os.Stdout)
	chunk := func(text string) {
		enc.Encode(fields{"method": "session/update", "params": fields{"update": fields{"sessionUpdate": "agent_message_chunk", "content": fields{"type": "text", "text": text}}}})
	}
	model := "old"
	effort := ""
	mode := "default"
	modeOption := func() fields {
		return fields{"id": "mode", "category": "mode", "currentValue": mode, "options": []fields{{"name": "Default", "value": "default"}, {"name": "Plan", "value": "plan"}}}
	}
	if i := slices.Index(args, "--model"); i >= 0 && i+1 < len(args) {
		model = args[i+1]
	}
	if i := slices.Index(args, "--reasoning-effort"); i >= 0 && i+1 < len(args) {
		effort = args[i+1]
	}
	for {
		var msg struct {
			ID     any
			Method string
			Params fields
		}
		if dec.Decode(&msg) != nil {
			return
		}
		if msg.ID == nil {
			continue
		}
		result := fields{}
		switch msg.Method {
		case "initialize":
			result["agentCapabilities"] = fields{"loadSession": true, "promptCapabilities": fields{"image": behavior == "image-reply"}}
		case "account/read":
			result["account"] = fields{"email": "work@example.org"}
		case "account/rateLimits/read":
			result["rateLimits"] = fields{"limitId": "codex", "primary": fields{"usedPercent": 25, "windowDurationMins": 300}}
		case "collaborationMode/list":
			result["data"] = []fields{{"mode": "default"}, {"mode": "plan"}}
		case "model/list":
			result["data"] = []fields{{"model": "one"}, {"model": "two"}}
			if os.Getenv("AI_HUB_TEST_BEHAVIOR") == "efforts" {
				result["data"] = []fields{{"model": "one", "defaultReasoningEffort": "low", "supportedReasoningEfforts": []fields{{"reasoningEffort": "low"}, {"reasoningEffort": "high"}}}}
			}
		case "thread/start", "thread/resume":
			if !strings.HasPrefix(behavior, "codex-turn") {
				os.Exit(2)
			}
			result["thread"] = fields{"id": "codex-app-thread"}
		case "turn/start":
			input, _ := msg.Params["input"].([]any)
			present := false
			for _, raw := range input {
				block, _ := raw.(map[string]any)
				if block["type"] == "localImage" {
					path, _ := block["path"].(string)
					if data, err := os.ReadFile(path); err == nil && len(data) > 0 {
						present = true
					}
				}
			}
			if behavior == "codex-turn-image" && !present {
				os.Exit(3)
			}
			enc.Encode(fields{"id": msg.ID, "result": fields{"turn": fields{"id": "turn-1", "status": "inProgress"}}})
			ev := func(method string, params fields) {
				params["threadId"], params["turnId"] = "codex-app-thread", "turn-1"
				enc.Encode(fields{"method": method, "params": params})
			}
			if behavior == "codex-turn-approval" {
				ev("item/started", fields{"item": fields{"id": "action", "type": "commandExecution", "command": "go test ./..."}})
				enc.Encode(fields{"id": "approval", "method": "item/commandExecution/requestApproval", "params": fields{"threadId": "codex-app-thread", "turnId": "turn-1", "itemId": "action", "command": "go test ./..."}})
				var reply struct {
					ID     string
					Result struct{ Decision string }
				}
				if dec.Decode(&reply) != nil || reply.ID != "approval" || reply.Result.Decision != "accept" {
					os.Exit(4)
				}
				ev("item/completed", fields{"item": fields{"id": "action", "type": "commandExecution", "command": "go test ./...", "status": "completed", "aggregatedOutput": "tests passed"}})
			}
			if behavior == "codex-turn-plan" {
				collaboration, _ := msg.Params["collaborationMode"].(map[string]any)
				switch collaboration["mode"] {
				case "plan":
					enc.Encode(fields{"id": "question", "method": "item/tool/requestUserInput", "params": fields{
						"threadId": "codex-app-thread", "turnId": "turn-1", "questions": []fields{{"id": "scope", "question": "Which scope?", "options": []fields{{"label": "Small", "description": "One file"}}}},
					}})
					var reply struct {
						ID     string
						Result struct {
							Answers map[string]struct{ Answers []string }
						}
					}
					if dec.Decode(&reply) != nil || reply.ID != "question" || !slices.Equal(reply.Result.Answers["scope"].Answers, []string{"Small"}) {
						os.Exit(4)
					}
					ev("item/plan/delta", fields{"itemId": "plan", "delta": "Preliminary"})
					ev("item/completed", fields{"item": fields{"id": "plan", "type": "plan", "text": "Final plan"}})
					ev("turn/completed", fields{"turn": fields{"id": "turn-1", "status": "completed"}})
					continue
				case "default":
				default:
					os.Exit(4)
				}
			}
			ev("item/agentMessage/delta", fields{"delta": "Result "})
			ev("item/agentMessage/delta", fields{"delta": "ready"})
			ev("turn/completed", fields{"turn": fields{"id": "turn-1", "status": "completed"}})
			continue
		case "session/new", "session/load":
			if msg.Method == "session/load" {
				chunk("replayed")
			}
			result["sessionId"] = "acp-id"
			if strings.HasPrefix(behavior, "copilot-sdk") {
				break
			}
			result["configOptions"] = []fields{{"id": "engine", "category": "model", "currentValue": "old", "options": []fields{{"value": "new"}}}}
			if behavior == "agy-plan" {
				result["configOptions"] = append(result["configOptions"].([]fields), modeOption())
			}
		case "session/set_config_option":
			if msg.Params["configId"] == "mode" {
				mode = msg.Params["value"].(string)
				result["configOptions"] = []fields{modeOption()}
			} else if msg.Params["configId"] == "budget" {
				effort = msg.Params["value"].(string)
			} else {
				model = msg.Params["value"].(string)
				if os.Getenv("AI_HUB_TEST_BEHAVIOR") == "efforts" {
					result["configOptions"] = []fields{{"id": "budget", "category": "thought_level", "currentValue": "light", "options": []fields{{"value": "light"}, {"value": "deep"}}}}
				}
				if behavior == "agy-plan" {
					result["configOptions"] = []fields{modeOption()}
				}
			}
		case "session/prompt":
			if behavior == "agy-plan" {
				chunk("ACP " + mode)
				break
			}
			if behavior == "image-reply" {
				parts, _ := msg.Params["prompt"].([]any)
				for _, part := range parts {
					block, _ := part.(map[string]any)
					if block["type"] == "image" && block["mimeType"] == "image/png" && block["data"] != "" {
						chunk("Image received")
						break
					}
				}
				break
			}
			if behavior == "tool-permission" {
				enc.Encode(fields{"jsonrpc": "2.0", "id": "permission", "method": "session/request_permission", "params": fields{
					"toolCall": fields{"title": "Read the input file", "kind": "read", "locations": []fields{{"path": "/example/input.png"}}},
					"options": []fields{
						{"optionId": "yes", "kind": "allow_once"}, {"optionId": "no", "kind": "reject_once"},
						{"optionId": "all", "kind": "allow_always"},
					},
				}})
				var response struct {
					ID     string
					Result struct {
						Outcome struct{ Outcome, OptionID string }
					}
				}
				if dec.Decode(&response) != nil || response.ID != "permission" {
					os.Exit(4)
				}
				if response.Result.Outcome.OptionID == "yes" && response.Result.Outcome.Outcome == "selected" {
					chunk("I read the file.")
				}
				result["stopReason"] = "end_turn"
				break
			}
			if behavior == "mixed-acp-updates" {
				update := func(payload fields) {
					enc.Encode(fields{"method": "session/update", "params": fields{"update": payload}})
				}
				update(fields{"sessionUpdate": "tool_call_update", "content": []fields{{
					"type": "content", "content": fields{"type": "text", "text": "tool output"},
				}}})
				update(fields{"sessionUpdate": "config_option_update", "configOptions": []fields{
					{"id": "flag", "type": "boolean", "currentValue": true},
					{"id": "effort", "category": "thought_level", "currentValue": "medium", "options": []fields{{"value": "medium"}}},
				}})
				update(fields{"sessionUpdate": "agent_thought_chunk", "content": "provider extension"})
				chunk("First ")
				update(fields{"sessionUpdate": "agent_message_chunk", "content": []any{
					fields{"type": "text", "text": "second"}, fields{"type": "text", "text": []string{"unexpected"}},
					fields{"type": "image"}, fields{"type": "text", "text": " third"},
				}})
				result["stopReason"] = "end_turn"
				break
			}
			if strings.HasPrefix(behavior, "copilot-sdk") {
				chunk(strings.Join(args, " "))
				break
			}
			chunk("reply ")
			chunk(model + effort)
		default:
			os.Exit(2)
		}
		enc.Encode(fields{"id": msg.ID, "result": result})
	}
}

func sandbox(t *testing.T, agents ...string) store {
	t.Helper()
	tmp := t.TempDir()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range agents {
		if runtime.GOOS == "windows" {
			key += ".exe"
		}
		path := filepath.Join(tmp, key)
		if err = os.Link(bin, path); err != nil {
			data, err := os.ReadFile(bin)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(path, data, 0700); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, k := range []string{"HOME", "USERPROFILE", "PATH"} {
		t.Setenv(k, tmp)
	}
	t.Setenv("AI_HUB_TEST_AGENT", "yes")
	t.Setenv("AI_HUB_PROVIDER_ENV", "AI_HUB_TEST_AGENT,AI_HUB_TEST_BEHAVIOR")
	t.Setenv("CODEX_HOME", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	return store{filepath.Join(tmp, "config"), tmp}
}

func runInput(t *testing.T, s store, lines ...string) (*hub, string) {
	t.Helper()
	var out bytes.Buffer
	u := &ui{in: bufio.NewReader(strings.NewReader(strings.Join(lines, "\n") + "\n")), out: &out}
	h := &hub{ui: u, disk: s}
	if err := h.run(); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	return h, out.String()
}

func TestHistoryAfterRestart(t *testing.T) {
	s := sandbox(t, "codex", "claude")
	for _, dir := range []string{".codex", ".codex-second", ".claude"} {
		if err := os.Mkdir(filepath.Join(s.project, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	h, log := runInput(t, s, "1", "2", "2", "initial question", "/default", "2", "2", "1", "1", "/quit")
	if h.current.Active.Model != "two" || h.cfg.Default.Model != "sonnet" {
		t.Fatal(log)
	}
	h, log = runInput(t, s, "/history", "1", "follow-up", "/quit")
	if len(h.current.Turns) != 2 || h.cfg.Default.Model != "sonnet" || !strings.Contains(log, ".codex-second exec resume --json --skip-git-repo-check --model two codex-id - follow-up") {
		t.Fatal(log)
	}
	other := store{s.root, filepath.Join(s.project, "elsewhere")}
	if rows, err := other.history(); len(rows) > 0 || err != nil {
		t.Fatal("project privacy", err)
	}
}

func TestThreeClaudeProfiles(t *testing.T) {
	s := sandbox(t, "claude")
	if err := os.Mkdir(filepath.Join(s.project, ".claude"), 0700); err != nil {
		t.Fatal(err)
	}
	h, log := runInput(t, s, "1", "1", "1", "/add-account", "2", "1", "two@example.com", "/add-account", "2", "1", "user3", "/claude", "3", "2", "hello", "/quit")
	if len(h.cfg.Profiles) != 3 || !strings.Contains(log, "Claude (user3) · opus") {
		t.Fatal(log)
	}
	p := h.cfg.Profiles[2]
	if !strings.Contains(log, filepath.Base(p.Home)+" -p") || h.cfg.Profiles[1].Home == p.Home {
		t.Fatal(log)
	}
	h, log = runInput(t, s, "/history", "1", "/accounts", "3", "1", "new label", "more", "/quit")
	if h.current.Active.Profile != p.ID || !strings.Contains(log, "--resume claude-id more") || !strings.Contains(log, "Claude (new label) · opus") {
		t.Fatal(log)
	}
}

func TestApprovedContextHandoff(t *testing.T) {
	s := sandbox(t, "codex", "claude")
	for _, dir := range []string{".claude", ".codex"} {
		if err := os.Mkdir(filepath.Join(s.project, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	h, log := runInput(t, s, "1", "1", "1", "first", "/claude", "1", "2", "review", "4", "/codex", "1", "2", "continue", "4", "/quit")
	if len(h.current.Turns) != 3 {
		t.Fatal(log)
	}
	last := h.current.Turns[2].Answer
	if !strings.Contains(last, "User: review") || strings.Contains(last, "blocked") || !strings.Contains(last, "codex-id") {
		t.Fatal(last)
	}
}
func TestACP(t *testing.T) {
	s := sandbox(t, "agy", "cursor-agent", "opencode", "copilot")
	for _, a := range agents[2:] {
		p := profile{ID: a, Agent: a}
		list, _, err := p.catalogue(s.project)
		if err != nil || len(list) != 1 || list[0].ID != "new" {
			t.Fatal(a, list, err)
		}
		c := chat{Project: s.project, Active: target{Profile: a, Model: "new"}, Threads: map[string]thread{}}
		for i := 0; i < 2; i++ {
			var streamed string
			answer, th, err := p.send(context.Background(), c, "hi", func(s string) { streamed += s })
			if err != nil || answer != "reply new" || streamed != answer || th.ID != "acp-id" {
				t.Fatal(a, answer, th, err)
			}
			c.Threads[a] = th
		}
	}
}

func TestStorageAndMenu(t *testing.T) {
	s := sandbox(t)
	if err := os.MkdirAll(s.chatDir(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.chatDir(), "broken.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if rows, err := s.history(); len(rows) != 0 || err == nil {
		t.Fatal("invalid file accepted")
	}
	u := ui{in: bufio.NewReader(strings.NewReader("\x1b[B\nuser3\n\x1b")), out: io.Discard}
	for _, want := range []int{1, 2, -1} {
		if got := (&screen{h: &hub{ui: &u}, width: 80, height: 24}).selectRow("test", []string{"first", "second", "Claude (user3)"}); got != want {
			t.Fatalf("got %d want %d", got, want)
		}
	}
}

func TestHistoryKeysAndNoSilentFallback(t *testing.T) {
	s := sandbox(t, "claude")
	if err := os.Mkdir(filepath.Join(s.project, ".claude"), 0700); err != nil {
		t.Fatal(err)
	}
	h, log := runInput(t, s, "1", "1", "5", "my-exact-model-id", "test", "/quit")
	if h.current.Active.Model != "my-exact-model-id" {
		t.Fatal(log)
	}
	cfg := h.cfg
	cfg.Profiles = nil
	if err := s.save(cfg); err != nil {
		t.Fatal(err)
	}
	h, log = runInput(t, s, "/history", "1", "should not run", "/quit")
	if !strings.Contains(log, "Saved account is missing") || len(h.current.Turns) != 1 {
		t.Fatal(log)
	}
}
func TestDuplicateProfilesAndEnvironment(t *testing.T) {
	s := sandbox(t, "claude")
	cfg := settings{Profiles: []profile{{Agent: "claude", Label: "home", Home: s.root, ID: "a"}}}
	if cfg.validate(profile{Agent: "claude", Label: "HOME", Home: s.project, ID: "b"}) == nil {
		t.Fatal("duplicate label")
	}
	if cfg.validate(profile{Agent: "claude", Label: "other", Home: s.root, ID: "b"}) == nil {
		t.Fatal("duplicate directory")
	}
	t.Setenv("ANTHROPIC_API_KEY", "test-override")
	t.Setenv("CLAUDE_CONFIG_DIR", "wrong")
	cmd, err := cfg.Profiles[0].command(context.Background(), "auth", "status")
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(cmd.Env, "ANTHROPIC_API_KEY=test-override") || slices.Contains(cmd.Env, "CLAUDE_CONFIG_DIR=wrong") || !slices.Contains(cmd.Env, "CLAUDE_CONFIG_DIR="+s.root) {
		t.Fatal("login override leaked")
	}
}

func TestBadReplyDoesNotEnterHistory(t *testing.T) {
	s := sandbox(t, "codex")
	if err := os.Mkdir(filepath.Join(s.project, ".codex"), 0700); err != nil {
		t.Fatal(err)
	}
	runInput(t, s, "1", "1", "1", "/quit")
	for _, mode := range []string{"truncated", "failure"} {
		t.Setenv("AI_HUB_TEST_BEHAVIOR", mode)
		h, log := runInput(t, s, "hello", "/history", "/quit")
		if len(h.current.Turns) != 0 || !strings.Contains(log, "Draft kept") || !strings.Contains(log, "No saved chats") {
			t.Fatal(mode, log)
		}
	}
}

func TestBlockedAgentCancels(t *testing.T) {
	s := sandbox(t, "agy")
	t.Setenv("AI_HUB_TEST_BEHAVIOR", "hang")
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	p := profile{ID: "agy", Agent: "agy"}
	_, _, err := p.send(ctx, chat{Project: s.project}, "hello", func(string) {})
	if err == nil || ctx.Err() != context.DeadlineExceeded {
		t.Fatalf("did not cancel blocked request: %v", err)
	}
}

func TestStaleChatPreservesBothCopies(t *testing.T) {
	s := sandbox(t)
	c := chat{Project: s.project, Turns: []turn{{Question: "start"}}}
	if err := s.record(&c); err != nil {
		t.Fatal(err)
	}
	other, err := s.restore(c.ID)
	if err != nil {
		t.Fatal(err)
	}
	c.Turns = append(c.Turns, turn{Question: "newer"})
	if err := s.record(&c); err != nil {
		t.Fatal(err)
	}
	other.Turns = append(other.Turns, turn{Question: "separate"})
	if err := s.record(&other); err != nil {
		t.Fatal(err)
	}
	if other.ID == c.ID {
		t.Fatal("stale writer overwrote newer transcript")
	}
	for id, want := range map[string]string{c.ID: "newer", other.ID: "separate"} {
		got, err := s.restore(id)
		if err != nil || len(got.Turns) != 2 || got.Turns[1].Question != want {
			t.Fatal(id, got, err)
		}
	}
}
