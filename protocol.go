package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
)

type fields = map[string]any
type rpcEvent struct {
	ID     any
	Method string
	Error  *struct{ Message string }
	Result json.RawMessage
	Params json.RawMessage
}

type rpc struct {
	cmd              *exec.Cmd
	input            io.WriteCloser
	stop             func() bool
	enc              interface{ Encode(any) error }
	dec              interface{ Decode(any) error }
	seq              int
	options          []configOption
	text             strings.Builder
	show             func(string)
	toolActivity     bool
	permissionDenied bool
	images           bool
	onEvent          func(rpcEvent) (bool, error)
	activity         func(toolActivity)
	approve          func(permissionRequest) string
}

func startRPC(ctx context.Context, p profile, args ...string) (*rpc, error) {
	arg := "acp"
	switch p.Agent {
	case "codex":
		arg = "app-server"
	case "copilot":
		arg = "--acp"
	}
	return startAgentRPC(ctx, p, "", false, append([]string{arg}, args...)...)
}

func startAgentRPC(ctx context.Context, p profile, project string, framed bool, args ...string) (*rpc, error) {
	cmd, err := p.command(ctx, args...)
	if err != nil {
		return nil, err
	}
	cmd.Dir = project
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		in.Close()
		out.Close()
		return nil, err
	}
	r := &rpc{cmd: cmd, input: in, enc: json.NewEncoder(in), dec: json.NewDecoder(out)}
	if framed {
		wire := &copilotFrames{in: bufio.NewReader(out), out: in}
		r.enc, r.dec = wire, wire
	}
	// A grandchild may inherit stdout, keeping Decode blocked after the CLI exits.
	r.stop = context.AfterFunc(ctx, func() { out.Close(); in.Close() })
	return r, nil
}
func (r *rpc) close() {
	r.stop()
	r.input.Close()
	r.cmd.Process.Kill()
	r.cmd.Wait()
}
func (r *rpc) call(method string, params fields, dst any) error {
	r.seq++
	req := fields{"jsonrpc": "2.0", "id": r.seq, "method": method, "params": params}
	if err := r.enc.Encode(req); err != nil {
		return err
	}
	for {
		var ev rpcEvent
		if err := r.dec.Decode(&ev); err != nil {
			var syntax *json.SyntaxError
			var value *json.UnmarshalTypeError
			if errors.As(err, &syntax) || errors.As(err, &value) {
				return fmt.Errorf("%s: CLI returned an invalid protocol message", method)
			}
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return fmt.Errorf("%s: CLI closed before replying", method)
			}
			return fmt.Errorf("%s: %w", method, err)
		}
		if ev.Method != "" {
			if r.onEvent != nil {
				handled, err := r.onEvent(ev)
				if err != nil {
					return err
				}
				if handled {
					continue
				}
			}
			if ev.ID != nil {
				reply := fields{"jsonrpc": "2.0", "id": ev.ID}
				if ev.Method == "session/request_permission" {
					reply["result"] = r.permissionOutcome(ev.Params)
					if err := r.enc.Encode(reply); err != nil {
						return err
					}
				} else if err := r.unsupported(ev.ID); err != nil {
					return err
				}
			}
			if ev.Method == "session/request_permission" {
				r.toolActivity = true
			} else if ev.Method == "session/update" {
				r.sessionUpdate(ev.Params)
			}
			continue
		}
		if ev.ID != float64(r.seq) {
			continue
		}
		if ev.Error != nil {
			return providerRPCError{message: ev.Error.Message}
		}
		if dst == nil {
			return nil
		}
		return json.Unmarshal(ev.Result, dst)
	}
}

func (r *rpc) unsupported(id any) error {
	return r.enc.Encode(fields{"jsonrpc": "2.0", "id": id, "error": fields{"code": -32601, "message": "Unsupported client method"}})
}

func (r *rpc) emit(text string) {
	r.text.WriteString(text)
	if r.show != nil && text != "" {
		r.show(text)
	}
}

func (r *rpc) permissionOutcome(params json.RawMessage) fields {
	outcome := fields{"outcome": "cancelled"}
	var request permissionRequest
	if r.approve != nil && json.Unmarshal(params, &request) == nil {
		id := r.approve(request)
		if id != "" && id == request.option("allow_once") {
			return fields{"outcome": fields{"outcome": "selected", "optionId": id}}
		} else if id != "" && id == request.option("reject_once") {
			outcome = fields{"outcome": "selected", "optionId": id}
		}
	}
	r.permissionDenied = true
	return fields{"outcome": outcome}
}

// Decode a notification's content only after identifying its variant.
// Tool records, model settings and assistant messages have different payloads.
func (r *rpc) sessionUpdate(params json.RawMessage) {
	var event struct {
		Update struct {
			SessionUpdate             string
			ToolCallID, Title, Status string
			RawOutput                 json.RawMessage
			Entries                   []struct{ Content, Status string }
			ConfigOptions             json.RawMessage
			Content                   json.RawMessage
		}
	}
	if json.Unmarshal(params, &event) != nil {
		return
	}
	update := event.Update
	switch update.SessionUpdate {
	case "config_option_update":
		var options []configOption
		if json.Unmarshal(update.ConfigOptions, &options) == nil {
			r.options = options
		}
	case "agent_message_chunk":
		r.appendMessage(update.Content)
	case "plan":
		for _, entry := range update.Entries {
			if entry.Status == "in_progress" {
				r.report(toolActivity{Title: entry.Content, Status: entry.Status})
				break
			}
		}
	default:
		if strings.HasPrefix(update.SessionUpdate, "tool_call") {
			r.toolActivity = true
			status := update.Status
			if status == "" && update.SessionUpdate == "tool_call" {
				status = "pending"
			}
			r.report(toolActivity{ID: update.ToolCallID, Title: update.Title, Status: status, Output: string(update.RawOutput)})
		}
	}
}

func (r *rpc) appendMessage(payload json.RawMessage) {
	var blocks []json.RawMessage
	if len(payload) > 0 && payload[0] == '[' {
		if json.Unmarshal(payload, &blocks) != nil {
			return
		}
	} else {
		blocks = []json.RawMessage{payload}
	}
	for _, raw := range blocks {
		var block struct{ Type, Text string }
		if json.Unmarshal(raw, &block) != nil || block.Type != "text" || block.Text == "" {
			continue
		}
		r.emit(block.Text)
	}
}

type option struct {
	Name, Value string
	Options     []option
}
type acpSession struct {
	SessionID string
	Models    struct {
		AvailableModels []struct{ ModelID, Name string }
		CurrentModelID  string
	}
	ConfigOptions []configOption
}

func (a acpSession) modelName(id string) string {
	var find func([]option) string
	find = func(list []option) string {
		for _, op := range list {
			if op.Value == id {
				return op.Name
			}
			if name := find(op.Options); name != "" {
				return name
			}
		}
		return ""
	}
	for _, o := range a.ConfigOptions {
		if o.Category == "model" || o.ID == "model" {
			if name := find(o.Options); name != "" {
				return name
			}
		}
	}
	for _, model := range a.Models.AvailableModels {
		if model.ModelID == id {
			return model.Name
		}
	}
	return ""
}

func (a acpSession) models() (ids []string, key, current string) {
	var add func([]option)
	add = func(opts []option) {
		for _, opt := range opts {
			if opt.Value != "" {
				ids = append(ids, opt.Value)
			}
			add(opt.Options)
		}
	}
	for _, opt := range a.ConfigOptions {
		if opt.Category == "model" || opt.ID == "model" {
			add(opt.Options)
			if len(ids) > 0 {
				return ids, opt.ID, opt.CurrentValue
			}
		}
	}
	for _, model := range a.Models.AvailableModels {
		ids = append(ids, model.ModelID)
	}
	return ids, "", a.Models.CurrentModelID
}
func (r *rpc) openSession(dir, id string) (acpSession, bool, error) {
	var init struct {
		AgentCapabilities struct {
			LoadSession        bool
			PromptCapabilities struct{ Image bool }
		}
	}
	var session acpSession
	err := r.call("initialize", fields{"protocolVersion": 1, "clientCapabilities": fields{}}, &init)
	if err != nil {
		return session, false, err
	}
	r.images = init.AgentCapabilities.PromptCapabilities.Image
	params := fields{"cwd": dir, "mcpServers": []any{}}
	restoring := id != "" && init.AgentCapabilities.LoadSession
	method := "session/new"
	if restoring {
		method = "session/load"
		params["sessionId"] = id
		session.SessionID = id
	}
	err = r.call(method, params, &session)
	if len(session.ConfigOptions) == 0 {
		session.ConfigOptions = r.options
	}
	if err == nil && session.SessionID == "" {
		err = errors.New("agent returned an empty session ID")
	}
	return session, restoring, err
}

type turnOptions struct {
	show        func(string)
	approve     func(permissionRequest) string
	attachments []attachment
	interactive bool
	activity    func(toolActivity)
	history     func(string) string
	clarify     func(codexQuestion) string
}

func (opts turnOptions) prompt(c chat, q string, seen int) (string, error) {
	prefix := c.prompt("", seen)
	if prefix == "" || opts.history == nil {
		return prefix + q, nil
	}
	switch opts.history(prefix) {
	case "share":
		return prefix + q, nil
	case "skip":
		return q, nil
	default:
		return "", context.Canceled
	}
}

func (p profile) send(ctx context.Context, c chat, q string, show func(string), approval ...func(permissionRequest) string) (string, thread, error) {
	opts := turnOptions{show: show}
	if len(approval) > 0 {
		opts.approve = approval[0]
	}
	return p.sendTurn(ctx, c, q, opts)
}

func (p profile) sendTurn(ctx context.Context, c chat, q string, opts turnOptions) (string, thread, error) {
	if q == "" && len(opts.attachments) > 0 {
		q = "Please review the attached files."
	}
	t := c.Threads[p.ID]
	if t.ID == "" {
		t.Seen = 0
	}
	model := c.Active.Model
	mode := c.requestedMode(p.ID)
	if mode == "plan" && !p.supportsPlan() {
		return "", thread{}, errors.New("Plan mode is unavailable. Use /mode or select a supported provider")
	}
	if p.Agent == "codex" && (opts.interactive || len(opts.attachments) > 0 || mode != "") {
		text, th, started, err := p.sendCodex(ctx, c, q, opts)
		if err == nil || started || len(opts.attachments) > 0 || mode != "" || ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, errSessionLost) {
			return text, th, err
		}
	}
	if p.Agent == "codex" || p.Agent == "claude" {
		prompt, err := opts.prompt(c, q, t.Seen)
		if err != nil {
			return "", thread{}, err
		}
		blocks, err := turnContent(prompt, opts.attachments, p.Agent == "claude")
		if err != nil {
			return "", thread{}, err
		}
		text, id, err := p.native(ctx, model, c.Active.Effort, blocks, t.ID)
		if err == nil && opts.show != nil {
			opts.show(text)
		}
		return text, thread{ID: id, Seen: len(c.Turns) + 1}, err
	}
	var args []string
	if p.Agent == "copilot" {
		if model == "" || strings.HasPrefix(model, "-") {
			return "", thread{}, errors.New("invalid Copilot model")
		}
		args = []string{"--model", model}
		if c.Active.Effort != "" {
			if !validLevel(c.Active.Effort) {
				return "", thread{}, errors.New("invalid reasoning level")
			}
			args = append(args, "--reasoning-effort", c.Active.Effort)
		}
	}
	r, err := startRPC(ctx, p, args...)
	if err != nil {
		return "", thread{}, err
	}
	defer r.close()
	a, resumed, err := r.openSession(c.Project, t.ID)
	if err != nil {
		if resumed {
			return "", thread{}, errSessionLost
		}
		return "", thread{}, err
	}
	if !resumed {
		t.Seen = 0
	}
	if p.Agent != "copilot" {
		if err = r.selectACP(&a, model); err != nil {
			return "", thread{}, err
		}
		if err = r.setEffort(a, c.Active.Effort); err != nil {
			return "", thread{}, err
		}
	}
	// Ignore transcript replay from session/load.
	r.text.Reset()
	r.toolActivity = false
	r.show = opts.show
	r.activity = opts.activity
	r.approve = opts.approve
	prompt, err := opts.prompt(c, q, t.Seen)
	if err != nil {
		return "", thread{}, err
	}
	blocks, err := turnContent(prompt, opts.attachments, r.images)
	if err != nil {
		return "", thread{}, err
	}
	if p.Agent == "agy" {
		if err = r.setMode(&a, mode); err != nil {
			return "", thread{}, err
		}
	}
	req := fields{"sessionId": a.SessionID, "prompt": blocks}
	var result struct{ StopReason string }
	if err = r.call("session/prompt", req, &result); err != nil {
		return "", thread{}, promptFailure(err, !r.toolActivity && r.text.Len() == 0)
	}
	if r.permissionDenied && r.text.Len() == 0 {
		return "", thread{}, errToolDeclined
	}
	if result.StopReason == "cancelled" {
		return "", thread{}, context.Canceled
	}
	if r.text.Len() == 0 {
		return "", thread{}, errors.New("no reply received")
	}
	if r.options != nil {
		a.ConfigOptions = r.options
	}
	_, _, effort := a.effort()
	return r.text.String(), thread{ID: a.SessionID, Seen: len(c.Turns) + 1, ReportedEffort: effort, Mode: mode}, nil
}
