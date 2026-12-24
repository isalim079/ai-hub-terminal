package main

import (
	"errors"
	"strings"
)

func (p profile) supportsPlan() bool { return p.Agent == "codex" || p.Agent == "agy" }

func (c chat) requestedMode(id string) string {
	if c.Modes[id] == "plan" {
		return "plan"
	}
	if c.Threads[id].Mode == "plan" {
		return "default"
	}
	return ""
}

func (h *hub) chooseMode() error {
	id := h.current.Active.Profile
	p, ok := h.cfg.find(id)
	if !ok || !p.supportsPlan() {
		h.print("Native Plan mode is available for compatible Codex and Antigravity sessions.\n")
		return nil
	}
	choice := h.pick("Mode · "+p.name(), []string{"Default", "Plan"})
	if choice < 0 {
		return nil
	}
	if h.current.Modes == nil {
		h.current.Modes = map[string]string{}
	}
	h.current.Modes[id] = []string{"default", "plan"}[choice]
	h.print("Mode for the next message: %s\n", []string{"Default", "Plan"}[choice])
	return h.saveChat()
}

func (r *rpc) setMode(a *acpSession, mode string) error {
	if mode == "" {
		return nil
	}
	for _, opt := range a.ConfigOptions {
		if opt.ID != "mode" && opt.Category != "mode" {
			continue
		}
		for _, choice := range opt.Options {
			if !strings.EqualFold(choice.Name, mode) && !strings.EqualFold(choice.Value, mode) {
				continue
			}
			if opt.CurrentValue == choice.Value {
				return nil
			}
			var result struct{ ConfigOptions []configOption }
			r.options = nil
			err := r.call("session/set_config_option", fields{"sessionId": a.SessionID, "configId": opt.ID, "value": choice.Value}, &result)
			if err != nil {
				return errModeUnavailable
			}
			if len(result.ConfigOptions) == 0 {
				result.ConfigOptions = r.options
			}
			for _, updated := range result.ConfigOptions {
				if updated.ID == opt.ID && updated.CurrentValue == choice.Value {
					a.ConfigOptions = result.ConfigOptions
					return nil
				}
			}
			return errModeUnavailable
		}
	}
	return errModeUnavailable
}

var errModeUnavailable = errors.New("selected mode unavailable")

type codexQuestion struct {
	ID, Header, Question string
	IsOther, IsSecret    bool
	Options              []struct{ Label, Description string }
}

func (h *hub) answerQuestion(q codexQuestion) string {
	if q.IsSecret {
		h.print("The provider asked for a secret. Use its native interface to answer.\n")
		return ""
	}
	if len(q.Options) == 0 {
		return h.ask(clean(q.Question) + " > ")
	}
	var rows []string
	for _, opt := range q.Options {
		rows = append(rows, clean(opt.Label+" · "+opt.Description))
	}
	if q.IsOther {
		rows = append(rows, "Write an answer")
	}
	i := h.pick(clean(q.Question), rows)
	if i < 0 {
		return ""
	}
	if i == len(q.Options) {
		return h.ask("Answer > ")
	}
	return q.Options[i].Label
}

func (h *hub) approveHistory(p profile, prefix string) string {
	for !h.done {
		switch h.pick("Allow chat history for "+p.name()+"?", []string{"Cancel", "Preview the history", "Send without history", "Share history"}) {
		case 1:
			h.preview("History to send to "+p.name(), prefix)
		case 2:
			return "skip"
		case 3:
			return "share"
		default:
			return ""
		}
	}
	return ""
}

func (h *hub) preview(title, content string) {
	if s := h.screen; s != nil {
		log, scroll := s.log, s.scroll
		s.log, s.scroll = nil, 0
		defer func() { s.log, s.scroll = log, scroll }()
	}
	h.print("\n%s\n\n%s\n", clean(title), clean(content))
	h.pick("Preview · PgUp and PgDn to read", []string{"Back"})
}
