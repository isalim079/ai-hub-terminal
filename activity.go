package main

type toolActivity struct {
	Provider, ID, Title, Status, Output string
}

func (r *rpc) report(event toolActivity) {
	if r.activity != nil && event.Status != "" {
		r.activity(event)
	}
}

func (h *hub) rememberTool(event toolActivity) toolActivity {
	switch event.Status {
	case "pending":
		event.Status = "Queued"
	case "in_progress", "inProgress":
		event.Status = "Running"
	case "completed":
		event.Status = "Completed"
	case "failed", "declined", "cancelled":
		event.Status = "Stopped"
	default:
		event.Status = short(event.Status, 20)
	}
	event.Title = short(event.Title, 160)
	event.Output = short(event.Output, 800)
	if event.ID != "" {
		for i := len(h.tools) - 1; i >= 0; i-- {
			old := h.tools[i]
			if event.ID == old.ID && event.Provider == old.Provider {
				if event.Title == "" {
					event.Title = old.Title
				}
				h.tools[i] = event
				return event
			}
		}
	}
	if event.Title == "" {
		event.Title = "Tool action"
	}
	if len(h.tools) == 80 {
		copy(h.tools, h.tools[1:])
		h.tools = h.tools[:79]
	}
	h.tools = append(h.tools, event)
	return event
}

func (h *hub) showTools() {
	if len(h.tools) == 0 {
		h.print("No tool activity for this chat.\n")
		return
	}
	var rows []string
	for _, event := range h.tools {
		rows = append(rows, event.Provider+" · "+event.Status+" · "+event.Title)
	}
	if i := h.pick("Tool activity", rows); i >= 0 {
		event := h.tools[i]
		h.print("%s\n", rows[i])
		if event.Output != "" {
			h.print("%s\n", event.Output)
		}
	}
}
