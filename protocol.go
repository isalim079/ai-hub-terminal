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
type rpc struct {
	cmd          *exec.Cmd
	input        io.WriteCloser
	stop         func() bool
	enc          interface{ Encode(any) error }
	dec          interface{ Decode(any) error }
	seq          int
	options      []configOption
	text         strings.Builder
	show         func(string)
	toolActivity bool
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
		var ev struct {
			ID     any
			Method string
			Error  *struct{ Message string }
			Result json.RawMessage
			Params struct {
				Update struct {
					SessionUpdate string
					ConfigOptions []configOption
					Content       struct{ Type, Text string }
				}
			}
		}
		if err := r.dec.Decode(&ev); err != nil {
			return fmt.Errorf("%s: %w (check CLI login and version)", method, err)
		}
		if ev.Method != "" {
			if ev.ID != nil {
				// No tool approvals are granted on behalf of the user.
				reply := fields{"jsonrpc": "2.0", "id": ev.ID}
				if ev.Method == "session/request_permission" {
					reply["result"] = fields{"outcome": fields{"outcome": "cancelled"}}
					if r.show != nil {
						r.show("\n[Tool permission declined by AI Hub]\n")
					}
				} else {
					reply["error"] = fields{"code": -32601, "message": "Unsupported client method"}
				}
				if err := r.enc.Encode(reply); err != nil {
					return err
				}
			}
			u := ev.Params.Update
			if ev.Method == "session/request_permission" || strings.HasPrefix(u.SessionUpdate, "tool_call") {
				r.toolActivity = true
			}
			if u.SessionUpdate == "config_option_update" {
				r.options = u.ConfigOptions
			}
			if ev.Method == "session/update" && u.SessionUpdate == "agent_message_chunk" && u.Content.Type == "text" {
				r.text.WriteString(u.Content.Text)
				if r.show != nil {
					r.show(u.Content.Text)
				}
			}
			continue
		}
		if ev.ID != float64(r.seq) {
			continue
		}
		if ev.Error != nil {
			return errors.New(ev.Error.Message)
		}
		if dst == nil {
			return nil
		}
		return json.Unmarshal(ev.Result, dst)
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
	var init struct{ AgentCapabilities struct{ LoadSession bool } }
	var session acpSession
	err := r.call("initialize", fields{"protocolVersion": 1, "clientCapabilities": fields{}}, &init)
	if err != nil {
		return session, false, err
	}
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

func (p profile) send(ctx context.Context, c chat, q string, show func(string)) (string, thread, error) {
	t := c.Threads[p.ID]
	if t.ID == "" {
		t.Seen = 0
	}
	model := c.Active.Model
	if p.Agent == "codex" || p.Agent == "claude" {
		text, id, err := p.native(ctx, model, c.Active.Effort, c.prompt(q, t.Seen), t.ID)
		if err == nil {
			show(text)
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
	r.show = show
	req := fields{"sessionId": a.SessionID, "prompt": []fields{{"type": "text", "text": c.prompt(q, t.Seen)}}}
	var result struct{ StopReason string }
	if err = r.call("session/prompt", req, &result); err != nil {
		return "", thread{}, usageError(err.Error(), !r.toolActivity && r.text.Len() == 0)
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
	return r.text.String(), thread{ID: a.SessionID, Seen: len(c.Turns) + 1, ReportedEffort: effort}, nil
}
