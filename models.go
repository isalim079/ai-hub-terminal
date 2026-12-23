package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Keep protocol values separate from display labels. Never infer an effort
// level from a model's name or forward one provider's setting to another.
type modelInfo struct {
	ID, Name, Default string
	Cached            bool
	Efforts           []string
}
type catalogue []modelInfo

func (c catalogue) find(id string) (modelInfo, bool) {
	for _, m := range c {
		if m.ID == id {
			return m, true
		}
	}
	return modelInfo{ID: id}, false
}

var errCodexSignedOut = errors.New("Codex is signed out. Use /add-account")

func (p profile) codexModels(ctx context.Context) (catalogue, string, error) {
	r, err := startRPC(ctx, p)
	if err != nil {
		return nil, "", err
	}
	defer r.close()
	if err = r.call("initialize", fields{"clientInfo": fields{"name": "ai_hub", "version": version}}, nil); err != nil {
		return nil, "", err
	}
	if err = r.enc.Encode(fields{"method": "initialized"}); err != nil {
		return nil, "", err
	}
	var acct struct{ Account *struct{ Email string } }
	if err = r.call("account/read", fields{"refreshToken": false}, &acct); err != nil {
		return nil, "", err
	}
	if acct.Account == nil {
		return nil, "", errCodexSignedOut
	}
	var list catalogue
	var cursor string
	for {
		var page struct {
			Data []struct {
				Model, ID, DisplayName, DefaultReasoningEffort string
				SupportedReasoningEfforts                      []struct{ ReasoningEffort string }
			}
			NextCursor string
		}
		args := fields{"limit": 100}
		if cursor != "" {
			args["cursor"] = cursor
		}
		if err = r.call("model/list", args, &page); err != nil {
			return nil, "", err
		}
		for _, m := range page.Data {
			id := m.Model
			if id == "" {
				id = m.ID
			}
			if id == "" {
				continue
			}
			info := modelInfo{ID: id, Name: m.DisplayName, Default: m.DefaultReasoningEffort}
			for _, level := range m.SupportedReasoningEfforts {
				if validLevel(level.ReasoningEffort) {
					info.Efforts = append(info.Efforts, level.ReasoningEffort)
				}
			}
			list = append(list, info)
		}
		if page.NextCursor == "" || page.NextCursor == cursor {
			break
		}
		cursor = page.NextCursor
	}
	return list, acct.Account.Email, nil
}

func validLevel(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for _, ch := range s {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '_' || ch == '-') {
			return false
		}
	}
	return s[0] != '-'
}

// CLI control handshake only. No user message, tools or persisted conversation.
func (p profile) claudeModels(ctx context.Context) (catalogue, string, error) {
	cmd, err := p.command(ctx, "-p", "--verbose", "--input-format", "stream-json", "--output-format", "stream-json", "--no-session-persistence", "--disable-slash-commands", "--tools", "")
	if err != nil {
		return nil, "", err
	}
	cmd.Stdin = strings.NewReader(`{"type":"control_request","request_id":"models","request":{"subtype":"initialize"}}` + "\n")
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, "", err
	}
	if err = cmd.Start(); err != nil {
		return nil, "", err
	}
	stop := context.AfterFunc(ctx, func() { out.Close() })
	defer func() { stop(); cmd.Process.Kill(); cmd.Wait() }()
	dec := json.NewDecoder(out)
	for {
		var msg struct {
			Type     string
			Response struct {
				Response struct {
					Models []struct {
						Value, DisplayName, ResolvedModel string
						SupportsEffort                    bool
						SupportedEffortLevels             []string
					}
				}
			}
		}
		if err = dec.Decode(&msg); err != nil {
			return nil, "", errors.New("this Claude CLI did not report model capabilities")
		}
		if msg.Type != "control_response" {
			continue
		}
		var list catalogue
		for _, m := range msg.Response.Response.Models {
			id := m.Value
			if id == "" || id == "default" {
				id = m.ResolvedModel
			}
			if id == "" {
				continue
			}
			if _, ok := list.find(id); ok {
				continue
			}
			entry := modelInfo{ID: id, Name: m.DisplayName}
			if m.SupportsEffort {
				for _, level := range m.SupportedEffortLevels {
					if validLevel(level) {
						entry.Efforts = append(entry.Efforts, level)
					}
				}
			}
			list = append(list, entry)
		}
		if len(list) == 0 {
			return nil, "", errors.New("Claude provided no model choices")
		}
		return list, "", nil
	}
}

func (p profile) catalogue(project string) (catalogue, string, error) {
	return p.fetchModels(context.Background(), project)
}
func (p profile) fetchModels(parent context.Context, project string) (catalogue, string, error) {
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	defer cancel()
	switch p.Agent {
	case "codex":
		list, email, err := p.codexModels(ctx)
		if err != nil && !errors.Is(err, errCodexSignedOut) {
			if fallback := p.cachedCodexModels(); len(fallback) > 0 {
				return fallback, "", nil
			}
		}
		return list, email, err
	case "claude":
		return p.claudeModels(ctx)
	case "copilot":
		list, err := p.copilotModels(ctx, project)
		if err == nil && len(list) > 0 {
			return list, "", nil
		}
	}
	r, err := startRPC(ctx, p)
	if err != nil {
		return nil, "", err
	}
	defer r.close()
	a, _, err := r.openSession(project, "")
	if err != nil {
		return nil, "", err
	}
	list := a.catalogue()
	if p.Agent == "copilot" && len(list) == 0 {
		list = copilotAutoCatalog()
	}
	return list, "", nil
}
func (a acpSession) catalogue() catalogue {
	ids, _, current := a.models()
	if len(ids) == 0 && current != "" {
		ids = []string{current}
	}
	var list catalogue
	for _, id := range ids {
		m := modelInfo{ID: id, Name: a.modelName(id)}
		if id == current {
			m.Efforts, _, m.Default = a.effort()
		}
		list = append(list, m)
	}
	return list
}

type configOption struct {
	ID, Category, CurrentValue string
	Options                    []option
}

// ACP also permits boolean options. They can accompany model and effort
// selectors, which use string IDs. Ignore the current value of other types.
func (c *configOption) UnmarshalJSON(data []byte) error {
	var wire struct {
		ID, Category string
		CurrentValue json.RawMessage
		Options      []option
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	c.ID, c.Category, c.Options = wire.ID, wire.Category, wire.Options
	c.CurrentValue = ""
	_ = json.Unmarshal(wire.CurrentValue, &c.CurrentValue)
	return nil
}

func (a acpSession) effort() ([]string, string, string) {
	for _, setting := range a.ConfigOptions {
		if setting.Category != "thought_level" && !slices.Contains([]string{"effort", "reasoning_effort", "reasoningEffort", "thought_level", "reasoning-effort", "thinking_level"}, setting.ID) {
			continue
		}
		var levels []string
		var flatten func([]option)
		flatten = func(options []option) {
			for _, op := range options {
				if validLevel(op.Value) {
					levels = append(levels, op.Value)
				}
				flatten(op.Options)
			}
		}
		flatten(setting.Options)
		if len(levels) > 0 {
			return levels, setting.ID, setting.CurrentValue
		}
	}
	return nil, "", ""
}

// Setting the model can replace the entire option list, including the
// reasoning selector. Only use options returned for the selected model.
func (r *rpc) selectACP(a *acpSession, model string) error {
	_, key, current := a.models()
	if current == model {
		return nil
	}
	params := fields{"sessionId": a.SessionID}
	method := "session/set_model"
	if key != "" {
		method = "session/set_config_option"
		params["configId"] = key
		params["value"] = model
	} else {
		params["modelId"] = model
	}
	var result struct{ ConfigOptions []configOption }
	r.options = nil
	if err := r.call(method, params, &result); err != nil {
		return fmt.Errorf("could not select %q: %w", model, err)
	}
	a.ConfigOptions = result.ConfigOptions
	if a.ConfigOptions == nil {
		a.ConfigOptions = r.options
	}
	a.Models.CurrentModelID = model
	if _, _, got := a.models(); got != "" && got != model {
		return fmt.Errorf("agent kept %s instead of selecting %s", got, model)
	}
	return nil
}
func (p profile) acpEfforts(project, model string) (modelInfo, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	m := modelInfo{ID: model}
	r, err := startRPC(ctx, p)
	if err != nil {
		return m, err
	}
	defer r.close()
	a, _, err := r.openSession(project, "")
	if err != nil {
		return m, err
	}
	if err = r.selectACP(&a, model); err != nil {
		return m, err
	}
	m.Efforts, _, m.Default = a.effort()
	return m, nil
}
func (r *rpc) setEffort(a acpSession, level string) error {
	if level == "" {
		return nil
	}
	levels, key, current := a.effort()
	if !slices.Contains(levels, level) {
		return fmt.Errorf("effort %q is unavailable for this model. Use /model to select again", level)
	}
	if level == current {
		return nil
	}
	var result struct{ ConfigOptions []configOption }
	if err := r.call("session/set_config_option", fields{"sessionId": a.SessionID, "configId": key, "value": level}, &result); err != nil {
		return err
	}
	for _, o := range result.ConfigOptions {
		if o.ID == key && o.CurrentValue != "" && o.CurrentValue != level {
			return fmt.Errorf("agent declined effort %q", level)
		}
	}
	return nil
}

// Codex can still report a valid sign-in in a read-only environment where
// app-server cannot open its own database. Read only the selected profile's
// public picker fields. Ignore hidden entries and never inspect credentials.
func (p profile) cachedCodexModels() catalogue {
	f, err := os.Open(filepath.Join(p.Home, "models_cache.json"))
	if err != nil {
		return nil
	}
	defer f.Close()
	var cache struct {
		Models []struct {
			Slug, Visibility string
			Name             string                    `json:"display_name"`
			Default          string                    `json:"default_reasoning_level"`
			Levels           []struct{ Effort string } `json:"supported_reasoning_levels"`
		}
	}
	if json.NewDecoder(io.LimitReader(f, 32<<20)).Decode(&cache) != nil {
		return nil
	}
	var list catalogue
	for _, m := range cache.Models {
		if m.Visibility != "list" || m.Slug == "" {
			continue
		}
		entry := modelInfo{ID: m.Slug, Name: m.Name, Default: m.Default, Cached: true}
		for _, l := range m.Levels {
			if validLevel(l.Effort) {
				entry.Efforts = append(entry.Efforts, l.Effort)
			}
		}
		list = append(list, entry)
	}
	return list
}
