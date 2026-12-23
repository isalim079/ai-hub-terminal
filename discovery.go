package main

import "errors"

// Each worker owns a one-element mailbox. Replacing the map on refresh
// prevents a late response from an old account overwriting a new login.
func (h *hub) fetch(p profile) {
	ctx, slots, project := h.scanContext, h.slots, h.disk.project
	ch := make(chan connection, 1)
	h.fetching[p.ID] = ch
	changed := h.changed
	go func() {
		defer notifyDiscovery(changed)
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return
		}
		defer func() { <-slots }()
		var c connection
		c.id, c.ok = p.ID, true
		var err error
		c.list, c.email, err = p.fetchModels(ctx, project)
		if errors.Is(err, errCodexSignedOut) {
			c.ok = false
			c.note = "Account signed out"
		}
		if err != nil && c.ok {
			c.note = "Model list request failed · try /refresh"
		}
		ch <- c
	}()
}

func (h *hub) collectModels() {
	for id, ch := range h.fetching {
		select {
		case c := <-ch:
			delete(h.fetching, id)
			h.discoveryNotes[id] = c.note
			if !c.ok {
				h.connected[id] = false
				delete(h.models, id)
				continue
			}
			h.models[id] = c.list
			if p, ok := h.cfg.find(id); ok && p.AutoLabel && c.email != "" && c.email != p.Label {
				p.Label = c.email
				_ = h.replace(p)
			}
		default:
		}
	}
}
