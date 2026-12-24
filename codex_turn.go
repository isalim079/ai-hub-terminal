package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type codexTurn struct {
	rpc       *rpc
	threadID  string
	turnID    string
	completed bool
	status    string
	failure   string
	plan      string
	clarify   func(codexQuestion) string
	items     map[string]json.RawMessage
}

func (p profile) sendCodex(ctx context.Context, c chat, q string, opts turnOptions) (string, thread, bool, error) {
	r, err := startAgentRPC(ctx, p, c.Project, false, "app-server")
	if err != nil {
		return "", thread{}, false, err
	}
	defer r.close()
	mode := c.requestedMode(p.ID)
	init := fields{"clientInfo": fields{"name": "ai_hub", "title": "AI Hub Terminal", "version": version}}
	if mode != "" {
		init["capabilities"] = fields{"experimentalApi": true}
	}
	if err = r.call("initialize", init, nil); err != nil {
		return "", thread{}, false, err
	}
	if err = r.enc.Encode(fields{"method": "initialized"}); err != nil {
		return "", thread{}, false, err
	}
	if mode != "" {
		var presets struct{ Data []struct{ Mode string } }
		if err = r.call("collaborationMode/list", nil, &presets); err != nil {
			return "", thread{}, false, errModeUnavailable
		}
		found := false
		for _, preset := range presets.Data {
			found = found || preset.Mode == mode
		}
		if !found {
			return "", thread{}, false, errModeUnavailable
		}
	}
	last := c.Threads[p.ID]
	if last.ID == "" {
		last.Seen = 0
	}
	method := "thread/start"
	params := fields{"cwd": c.Project, "model": c.Active.Model}
	if last.ID != "" {
		method = "thread/resume"
		params["threadId"] = last.ID
	}
	var result struct{ Thread struct{ ID string } }
	if err = r.call(method, params, &result); err != nil {
		if method == "thread/resume" {
			var rejected providerRPCError
			if errors.As(err, &rejected) {
				return "", thread{}, false, errSessionLost
			}
		}
		return "", thread{}, false, err
	}
	if result.Thread.ID == "" {
		return "", thread{}, false, errors.New("Codex returned no thread ID")
	}

	prompt, err := opts.prompt(c, q, last.Seen)
	if err != nil {
		return "", thread{}, false, err
	}
	textBlocks, err := codexInput(prompt, opts.attachments)
	if err != nil {
		return "", thread{}, false, err
	}
	defer textBlocks.cleanup()
	progress := codexTurn{rpc: r, threadID: result.Thread.ID, items: map[string]json.RawMessage{}, clarify: opts.clarify}
	r.show, r.approve, r.onEvent, r.activity = opts.show, opts.approve, progress.event, opts.activity
	params = fields{"threadId": progress.threadID, "input": textBlocks.blocks, "model": c.Active.Model, "cwd": c.Project}
	if c.Active.Effort != "" {
		params["effort"] = c.Active.Effort
	}
	if mode != "" {
		settings := fields{"model": c.Active.Model, "developer_instructions": nil}
		if c.Active.Effort != "" {
			settings["reasoning_effort"] = c.Active.Effort
		}
		params["collaborationMode"] = fields{"mode": mode, "settings": settings}
	}
	var started struct{ Turn struct{ ID string } }
	// Once turn/start is sent, a transport error cannot prove the turn never ran.
	if err := r.call("turn/start", params, &started); err != nil {
		return "", thread{}, true, promptFailure(err, !r.toolActivity && r.text.Len() == 0)
	}
	progress.turnID = started.Turn.ID
	for !progress.completed {
		var event rpcEvent
		if err := r.dec.Decode(&event); err != nil {
			if ctx.Err() != nil {
				return "", thread{}, true, ctx.Err()
			}
			return "", thread{}, true, errDeliveryUncertain
		}
		handled, err := progress.event(event)
		if err != nil {
			return "", thread{}, true, errDeliveryUncertain
		}
		if !handled && event.Method != "" && event.ID != nil {
			if err = r.unsupported(event.ID); err != nil {
				return "", thread{}, true, errDeliveryUncertain
			}
		}
	}
	switch progress.status {
	case "interrupted", "cancelled":
		return "", thread{}, true, context.Canceled
	case "completed":
		if progress.plan != "" {
			if r.text.Len() > 0 {
				r.emit("\n\n")
			}
			r.emit(progress.plan)
		}
		if r.text.Len() > 0 {
			return r.text.String(), thread{ID: progress.threadID, ReportedEffort: c.Active.Effort, Mode: mode}, true, nil
		}
	}
	if progress.failure == "" {
		progress.failure = "Codex completed without an assistant reply"
	}
	return "", thread{}, true, usageError(progress.failure, !r.toolActivity && r.text.Len() == 0)
}

type codexBlocks struct {
	blocks  []fields
	cleanup func()
}

func codexInput(prompt string, attachments []attachment) (codexBlocks, error) {
	result := codexBlocks{blocks: []fields{{"type": "text", "text": prompt}}, cleanup: func() {}}
	var dir string
	for i, a := range attachments {
		if !a.image() {
			result.blocks = append(result.blocks, fields{"type": "text", "text": fmt.Sprintf("Attachment %q:\n%s", a.name, a.data)})
			continue
		}
		if dir == "" {
			var err error
			dir, err = os.MkdirTemp("", "ai-hub-attachments-")
			if err != nil {
				return result, errors.New("could not prepare Codex image attachment")
			}
			result.cleanup = func() { _ = os.RemoveAll(dir) }
		}
		ext := map[string]string{"image/png": "png", "image/jpeg": "jpg", "image/gif": "gif", "image/webp": "webp"}[a.mime]
		path := filepath.Join(dir, fmt.Sprintf("%d.%s", i+1, ext))
		if err := os.WriteFile(path, a.data, 0600); err != nil {
			result.cleanup()
			return result, errors.New("could not prepare Codex image attachment")
		}
		result.blocks = append(result.blocks, fields{"type": "localImage", "path": path})
	}
	return result, nil
}

func (c *codexTurn) event(ev rpcEvent) (bool, error) {
	if ev.Method == "" {
		return false, nil
	}
	var data struct {
		ThreadID, TurnID, ItemID, Delta string
		Command, Cwd, Reason            string
		AvailableDecisions              []json.RawMessage
		Item                            json.RawMessage
		NetworkApprovalContext          json.RawMessage
		Turn                            struct {
			ID, Status string
			Error      *struct {
				Message        string
				CodexErrorInfo json.RawMessage
			}
		}
	}
	if json.Unmarshal(ev.Params, &data) != nil {
		return false, nil
	}
	if data.ThreadID != "" && data.ThreadID != c.threadID ||
		data.TurnID != "" && c.turnID != "" && data.TurnID != c.turnID {
		return false, nil
	}
	r := c.rpc
	switch ev.Method {
	case "item/started", "item/completed":
		var item struct{ ID, Type, Text, Command, Status, AggregatedOutput string }
		if json.Unmarshal(data.Item, &item) != nil {
			break
		}
		switch item.Type {
		case "plan":
			if ev.Method == "item/completed" {
				c.plan = item.Text
			}
		case "agentMessage":
			if ev.Method == "item/completed" && r.text.Len() == 0 {
				r.emit(item.Text)
			}
		case "reasoning", "":
		default:
			r.toolActivity = true
			status := item.Status
			if status == "" && ev.Method == "item/started" {
				status = "in_progress"
			} else if status == "" {
				status = "completed"
			}
			title := item.Command
			if title == "" {
				switch item.Type {
				case "fileChange":
					title = "File changes"
				case "mcpToolCall":
					title = "MCP tool"
				default:
					title = item.Type
				}
			}
			r.report(toolActivity{ID: item.ID, Title: title, Status: status, Output: item.AggregatedOutput})
			if ev.Method == "item/started" {
				c.items[item.ID] = data.Item
			} else {
				delete(c.items, item.ID)
			}
		}
	case "item/agentMessage/delta":
		r.emit(data.Delta)
	case "item/plan/delta":
		r.report(toolActivity{ID: data.ItemID, Title: "Preparing plan", Status: "in_progress"})
	case "item/tool/requestUserInput":
		if ev.ID == nil {
			break
		}
		r.toolActivity = true
		var request struct{ Questions []codexQuestion }
		answers := map[string]fields{}
		if c.clarify != nil && json.Unmarshal(ev.Params, &request) == nil {
			for _, question := range request.Questions {
				if answer := c.clarify(question); answer != "" {
					answers[question.ID] = fields{"answers": []string{answer}}
				}
			}
		}
		return true, r.enc.Encode(fields{"id": ev.ID, "result": fields{"answers": answers}})
	case "turn/completed":
		if c.turnID != "" && data.Turn.ID != c.turnID {
			break
		}
		c.completed, c.status = true, data.Turn.Status
		if data.Turn.Error != nil {
			c.failure = data.Turn.Error.Message
			if strings.Contains(string(data.Turn.Error.CodexErrorInfo), "usageLimitExceeded") {
				c.failure = "Usage limit exceeded. " + c.failure
			}
		}
	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval":
		r.toolActivity = true
		request := permissionRequest{}
		request.ToolCall.Title = "Codex · " + data.Reason
		details := fields{"command": data.Command, "cwd": data.Cwd}
		if item := c.items[data.ItemID]; len(item) > 0 {
			details["item"] = item
		}
		if len(data.NetworkApprovalContext) > 0 && string(data.NetworkApprovalContext) != "null" {
			details["network"] = data.NetworkApprovalContext
		}
		request.ToolCall.RawInput, _ = json.Marshal(details)
		request.addOption("decline", "reject_once")
		if len(data.AvailableDecisions) == 0 || hasDecision(data.AvailableDecisions, "accept") {
			request.addOption("accept", "allow_once")
		}
		decision := "cancel"
		if r.approve != nil {
			switch r.approve(request) {
			case "accept":
				if request.option("allow_once") == "accept" {
					decision = "accept"
				}
			case "decline":
				decision = "decline"
			}
		}
		r.permissionDenied = r.permissionDenied || decision != "accept"
		return true, r.enc.Encode(fields{"id": ev.ID, "result": fields{"decision": decision}})
	default:
		return false, nil
	}
	return true, nil
}

func hasDecision(choices []json.RawMessage, want string) bool {
	for _, raw := range choices {
		var value string
		if json.Unmarshal(raw, &value) == nil && value == want {
			return true
		}
	}
	return false
}
