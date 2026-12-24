package main

import (
	"fmt"
	"slices"
	"strings"
)

func (h *hub) selectModel(agent string) (target, bool) {
	if h.screen != nil {
		return h.pickChatModel(agent, "", false)
	}
	h.collect(true)
	for !h.done {
		selected := agent
		if selected == "" {
			var available, rows []string
			for _, key := range agents {
				count := len(h.profiles(key))
				if count == 0 {
					continue
				}
				available = append(available, key)
				label := names[key]

				if count > 1 {
					label += fmt.Sprintf("  ·  %d accounts", count)
				}
				rows = append(rows, label)
			}
			if len(rows) == 0 {
				h.print("No connected providers. Use /add-account or /refresh.\n")
				return target{}, false
			}
			i := h.pick("Model  /  Connected providers", rows)
			if i < 0 {
				return target{}, false
			}
			selected = available[i]
		}
		profiles := h.profiles(selected)
		if len(profiles) == 0 {
			h.print("No verified %s account. Use /add-account.\n", names[selected])
			return target{}, false
		}
		for !h.done {
			p := profiles[0]
			choose := len(profiles) > 1 || homeVar[selected] != ""
			if choose {
				var rows []string
				for _, profile := range profiles {
					rows = append(rows, profile.name())
				}
				i := h.pick(names[selected]+"  /  Account", rows)
				if i < 0 {
					break
				}
				p = profiles[i]
			}
			if t, ok := h.chooseModel(p); ok {
				return t, true
			}
			if !choose {
				break
			}
		}
		if agent != "" {
			break
		}
	}
	return target{}, false
}
func (h *hub) lookup(p profile) catalogue {
	if pending := h.fetching[p.ID]; pending != nil {
		h.progress("Reading models from " + p.name() + "…")
		for h.fetching[p.ID] != nil {
			<-h.changed
			h.collect(false)
		}
		h.progress("")
		return h.models[p.ID]
	}
	if list, ok := h.models[p.ID]; ok {
		return list
	}
	h.progress("Reading models from " + p.name() + "…")
	list, email, err := p.catalogue(h.disk.project)
	h.progress("")
	if err != nil {
		h.print("Model list unavailable. Run /doctor to check the account and CLI.\n")
	}
	if email != "" && p.AutoLabel && email != p.Label {
		p.Label = email
		_ = h.replace(p)
	}
	if len(list) > 0 {
		h.models[p.ID] = list
	}
	return list
}
func (h *hub) chooseModel(p profile) (target, bool) {
	list := h.lookup(p)
	if current, ok := h.cfg.find(p.ID); ok {
		p = current
	}
	var rows []string
	for _, m := range list {
		label := m.ID
		if m.Name != "" && !strings.EqualFold(m.Name, m.ID) {
			label += "  ·  " + m.Name
		}
		if h.current.Active.Profile == p.ID && h.current.Active.Model == m.ID {
			label += "   ✓"
		}
		rows = append(rows, label)
	}
	rows = append(rows, "Enter a model ID…")
	for !h.done {
		title := p.name() + "  /  Model"
		if len(list) > 0 && list[0].Cached {
			title += "  (local cache)"
		}
		i := h.pick(title, rows)
		if i < 0 {
			break
		}
		var model modelInfo
		if i == len(list) {
			model.ID = h.ask("Model ID > ")
			if model.ID == "" || model.ID[0] == '-' {
				continue
			}
			model, _ = list.find(model.ID)
		} else {
			model = list[i]
		}
		if t, ok := h.chooseEffort(p, model, false); ok {
			return t, true
		}
	}
	return target{}, false
}

func (h *hub) chooseEffort(p profile, m modelInfo, explicit bool) (target, bool) {
	t := target{Profile: p.ID, Model: m.ID}
	if p.Agent == "copilot" && m.ID == "auto" && len(m.Efforts) == 0 {
		if explicit {
			h.print("Copilot controls reasoning for Auto.\n")
		}
		return t, !explicit
	}
	if homeVar[p.Agent] == "" && len(m.Efforts) == 0 {
		h.progress("Checking reasoning options for " + m.ID + "…")
		result, err := p.acpEfforts(h.disk.project, m.ID)
		h.progress("")
		if err != nil {
			h.print("Could not confirm model options: %s\n", err)
			return t, !explicit
		}
		m = result
	}
	if len(m.Efforts) == 0 {
		if explicit {
			h.print("%s exposes no reasoning selector for %s. The provider controls reasoning.\n", names[p.Agent], m.ID)
		}
		return t, !explicit
	}
	levels := slices.Clone(m.Efforts)
	preferred := m.Default
	if a := h.current.Active; a.Profile == p.ID && a.Model == m.ID && a.Effort != "" {
		preferred = a.Effort
	}
	if i := slices.Index(levels, preferred); i > 0 {
		copy(levels[1:i+1], levels[:i])
		levels[0] = preferred
	}
	var rows []string
	for _, level := range levels {
		label := level
		if level == m.Default {
			label += "  ·  provider default"
		}
		if level == h.current.Active.Effort && p.ID == h.current.Active.Profile && m.ID == h.current.Active.Model {
			label += "   ✓"
		}
		rows = append(rows, label)
	}
	if m.Default == "" && (h.screen != nil || homeVar[p.Agent] != "") {
		rows = append(rows, "Provider default")
		levels = append(levels, "")
	}
	i := h.pick(m.ID+"  /  Reasoning effort", rows)
	if i < 0 {
		return target{}, false
	}
	t.Effort = levels[i]
	return t, true
}

// Rebuild only on discovery events. Keep a one-to-one mapping from the
// displayed model and the account that reported it.
func (h *hub) pickChatModel(agent, profileID string, first bool) (target, bool) {
	for !h.done && h.screen != nil {
		var choices []target
		var currentRows []row
		live := func() (string, []row) {
			choices = nil
			var rows []row
			title := "Models  /  Connected accounts"
			if first {
				title = "Choose your default model"
			}
			if agent != "" {
				title = names[agent] + "  /  Models"
			}
			loading := h.remaining > 0
			unavailable := 0
			profiles := h.profiles(agent)
			for _, p := range profiles {
				if profileID != "" && p.ID != profileID {
					continue
				}
				list, ready := h.models[p.ID]
				if !ready {
					loading = true
					continue
				}
				account := providerMark(p.Agent) + "  " + p.name()
				if len(list) == 0 {
					unavailable++
					continue
				}
				for _, m := range list {
					label := m.ID
					if m.Name != "" && !strings.EqualFold(m.ID, m.Name) {
						label = m.Name + "  ·  " + m.ID
					}
					t := target{Profile: p.ID, Model: m.ID}
					if a := h.current.Active; a.Profile == p.ID && a.Model == m.ID {
						label += "  ✓"
						if slices.Contains(m.Efforts, a.Effort) {
							t.Effort = a.Effort
						}
					}
					if m.Cached {
						label += "  · cached"
					}
					rows = append(rows, row{label, account})
					choices = append(choices, t)
				}
			}
			for _, p := range h.cfg.Profiles {
				if (agent != "" && p.Agent != agent) || (profileID != "" && p.ID != profileID) ||
					(p.Agent != "copilot" && p.Agent != "opencode") || (len(h.models[p.ID]) > 0 && h.discoveryNotes[p.ID] == "") {
					continue
				}
				note := h.discoveryNotes[p.ID]
				if note == "" {
					_, checked := h.connected[p.ID]
					switch {
					case !checked:
						note = "Checking sign-in…"
					case h.fetching[p.ID] != nil:
						note = "Fetching models…"
					case h.connected[p.ID]:
						note = "CLI reported no models"
					default:
						note = "Login could not be verified"
					}
				}
				rows = append(rows, row{names[p.Agent], note})
				choices = append(choices, target{Profile: p.ID})
			}
			if loading {
				title += "  ·  scanning…"
			} else if len(profiles) == 0 {
				rows = append(rows, row{"＋ Add account", "No confirmed sign-ins"})
				choices = append(choices, target{})
			}
			if unavailable > 0 && !loading {
				title += fmt.Sprintf("  ·  %d model lists unavailable", unavailable)
			}
			currentRows = rows
			return title, rows
		}
		s := h.screen
		s.live = live
		title, rows := live()
		_, i := s.input(title, rows, false)
		s.live = nil
		if i < 0 {
			return target{}, false
		}
		t := choices[i]
		if t.Profile == "" {
			h.connect()
			return target{}, false
		}
		if t.Model == "" {
			h.print("%s · %s\n", clean(currentRows[i].label), clean(currentRows[i].detail))
			return target{}, false
		}
		p, _ := h.cfg.find(t.Profile)
		m, _ := h.models[t.Profile].find(t.Model)
		if chosen, ok := h.chooseEffort(p, m, false); ok {
			return chosen, true
		}
	}
	return target{}, false
}
