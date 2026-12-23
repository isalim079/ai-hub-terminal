package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"
)

type fields = map[string]any
type rpc struct {
	cmd   *exec.Cmd
	input io.WriteCloser
	stop  func() bool
	enc   *json.Encoder
	dec   *json.Decoder
	seq   int
	text  strings.Builder
	show  func(string)
}

func startRPC(ctx context.Context, p profile) (*rpc, error) {
	arg := "acp"
	switch p.Agent {
	case "codex":
		arg = "app-server"
	case "copilot":
		arg = "--acp"
	}
	cmd, err := p.command(ctx, arg)
	if err != nil {
		return nil, err
	}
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

func (p profile) codexInfo(ctx context.Context) ([]string, string, error) {
	r, err := startRPC(ctx, p)
	if err != nil {
		return nil, "", err
	}
	defer r.close()
	if err = r.call("initialize", fields{"clientInfo": fields{"name": "ai_hub", "version": "0.1.0"}}, nil); err != nil {
		return nil, "", err
	}
	if err = r.enc.Encode(fields{"method": "initialized"}); err != nil {
		return nil, "", err
	}
	var acct struct{ Account struct{ Email string } }
	_ = r.call("account/read", fields{"refreshToken": false}, &acct)
	var list []string
	var cursor string
	for {
		var page struct {
			Data       []struct{ Model, ID string }
			NextCursor string
		}
		args := fields{"limit": 100}
		if cursor != "" {
			args["cursor"] = cursor
		}
		if err = r.call("model/list", args, &page); err != nil {
			return list, acct.Account.Email, err
		}
		for _, m := range page.Data {
			id := m.Model
			if id == "" {
				id = m.ID
			}
			if id != "" {
				list = append(list, id)
			}
		}
		if page.NextCursor == "" || page.NextCursor == cursor {
			break
		}
		cursor = page.NextCursor
	}
	return list, acct.Account.Email, nil
}

type option struct {
	Value   string
	Options []option
}
type acpSession struct {
	SessionID string
	Models    struct {
		AvailableModels []struct{ ModelID string }
		CurrentModelID  string
	}
	ConfigOptions []struct {
		ID, Category, CurrentValue string
		Options                    []option
	}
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
	if err == nil && session.SessionID == "" {
		err = errors.New("agent returned an empty session ID")
	}
	return session, restoring, err
}

func (p profile) catalogue(project string) ([]string, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	switch p.Agent {
	case "codex":
		return p.codexInfo(ctx)
	case "claude":
		cmd, err := p.command(ctx, "auth", "status", "--json")
		if err != nil {
			return nil, "", err
		}
		var status struct{ Email string }
		if b, err := cmd.Output(); err == nil {
			_ = json.Unmarshal(b, &status)
		}
		return []string{"sonnet", "opus", "haiku", "fable"}, status.Email, nil
	}
	r, err := startRPC(ctx, p)
	if err != nil {
		return nil, "", err
	}
	defer r.close()
	session, _, err := r.openSession(project, "")
	ids, _, current := session.models()
	if len(ids) == 0 && current != "" {
		ids = []string{current}
	}
	return ids, "", err
}

func (p profile) send(ctx context.Context, c chat, q string, show func(string)) (string, thread, error) {
	t := c.Threads[p.ID]
	if t.ID == "" {
		t.Seen = 0
	}
	model := c.Active.Model
	if p.Agent == "codex" || p.Agent == "claude" {
		text, id, err := p.native(ctx, model, c.prompt(q, t.Seen), t.ID)
		if err == nil {
			show(text)
		}
		return text, thread{id, len(c.Turns) + 1}, err
	}
	r, err := startRPC(ctx, p)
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
	_, key, current := a.models()
	if current != model {
		params := fields{"sessionId": a.SessionID}
		method := "session/set_model"
		if key != "" {
			method = "session/set_config_option"
			params["configId"] = key
			params["value"] = model
		} else {
			params["modelId"] = model
		}
		if err = r.call(method, params, nil); err != nil {
			return "", thread{}, fmt.Errorf("could not select %q: %w", model, err)
		}
	}
	// Ignore transcript replay from session/load.
	r.text.Reset()
	r.show = show
	req := fields{"sessionId": a.SessionID, "prompt": []fields{{"type": "text", "text": c.prompt(q, t.Seen)}}}
	var result struct{ StopReason string }
	if err = r.call("session/prompt", req, &result); err != nil {
		return "", thread{}, err
	}
	if result.StopReason == "cancelled" {
		return "", thread{}, context.Canceled
	}
	if r.text.Len() == 0 {
		return "", thread{}, errors.New("no reply received")
	}
	return r.text.String(), thread{a.SessionID, len(c.Turns) + 1}, nil
}
