package main

import (
	"encoding/json"
	"strings"
)

type permissionOption struct{ OptionID, Kind string }

type permissionRequest struct {
	local    func() string
	ToolCall struct {
		Kind, Title string
		RawInput    json.RawMessage
		Locations   []struct{ Path string }
	}
	Options []permissionOption
}

func (request *permissionRequest) addOption(id, kind string) {
	request.Options = append(request.Options, permissionOption{OptionID: id, Kind: kind})
}

func (request permissionRequest) option(kind string) string {
	for _, option := range request.Options {
		if option.Kind == kind && option.OptionID != "" {
			return option.OptionID
		}
	}
	return ""
}

func (h *hub) choosePermission(request permissionRequest) string {
	if request.local != nil {
		return request.local()
	}
	allow := request.option("allow_once")
	reject := request.option("reject_once")
	if allow == "" {
		return reject
	}

	s := h.screen
	// Show the action while the decision is pending without adding tool input
	// to the chat transcript or forwarding it to other providers.
	previous := append([]string(nil), s.log...)
	defer func() {
		s.log = previous
		s.scroll = 0
	}()
	title := short(request.ToolCall.Title, 160)
	if title == "" {
		title = "Tool action"
	}
	h.print("\nTool permission · %s\n", title)
	for _, item := range request.ToolCall.Locations {
		h.print("  %s\n", clean(item.Path))
	}
	if input := strings.TrimSpace(string(request.ToolCall.RawInput)); input != "" && input != "null" {
		h.print("  %s\n", clean(input))
	}
	switch h.pick("Tool permission · choose once", []string{"Decline", "Allow once"}) {
	case 0:
		return reject
	case 1:
		return allow
	default:
		return ""
	}
}
