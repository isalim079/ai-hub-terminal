package main

import (
	"slices"
	"strings"
	"time"
	"unicode"
)

func (h *hub) compose() string {
	if h.screen != nil {
		return h.screen.edit("Message AI Hub   ·   / for commands", true)
	}
	return h.ask("\n" + clean(h.cfg.describe(h.current.Active)) + "  › ")
}

func (h *hub) commands() []row {
	current := "Search models and switch in this chat"
	if h.connected[h.current.Active.Profile] {
		current = h.current.Active.Model + " · switch in this chat"
	}
	list := []row{
		{"/model", current}, {"/effort", "Set reasoning for the current model"},
		{"/add-account", "Connect a provider or link a profile"},
		{"/accounts", "View connected accounts and labels"},
		{"/history", "Restore a chat in this folder"},
		{"/default", "Choose a default for new chats"}, {"/new", "Start a fresh conversation"},
		{"/refresh", "Check sign-ins and reload available models"},
	}
	for _, agent := range agents {
		if len(h.profiles(agent)) > 0 {
			list = append(list, row{"/" + agent, providerMark(agent) + "  " + names[agent]})
		}
	}
	return append(list, row{"/help", "Show the command guide"}, row{"/quit", "Exit AI Hub"})
}
func matches(list []row, q string, slash bool) []row {
	q = strings.ToLower(q)
	var exact, other []row
	for _, item := range list {
		text := strings.ToLower(item.label)
		if strings.HasPrefix(text, q) {
			exact = append(exact, item)
		} else if !slash && (strings.Contains(text, q) || strings.Contains(strings.ToLower(item.detail), q)) {
			other = append(other, item)
		}
	}
	return append(exact, other...)
}

const (
	kUp rune = -1 - iota
	kDown
	kLeft
	kRight
	kHome
	kEnd
	kPageUp
	kPageDown
	kDelete
	kPaste
	kPasteEnd
	kEOF
	kIgnore
)

func (s *screen) key() rune {
	rd := s.h.in
	r, _, err := rd.ReadRune()
	if err != nil {
		return kEOF
	}
	if r != 27 {
		return r
	}
	// Escape by itself backs out. CSI sequences are delivered as one key by
	// typical terminals. Never treat incomplete control bytes as a command.
	if rd.Buffered() == 0 {
		return 27
	}
	p, err := rd.Peek(1)
	if err != nil || p[0] != '[' && p[0] != 'O' {
		return 27
	}
	rd.ReadByte()
	var seq string
	for len(seq) < 16 {
		c, err := rd.ReadByte()
		if err != nil {
			return kEOF
		}
		seq += string(c)
		if c >= 64 && c <= 126 {
			break
		}
	}
	switch seq {
	case "A":
		return kUp
	case "B":
		return kDown
	case "C":
		return kRight
	case "D":
		return kLeft
	case "H", "1~":
		return kHome
	case "F", "4~":
		return kEnd
	case "3~":
		return kDelete
	case "5~":
		return kPageUp
	case "6~":
		return kPageDown
	case "200~":
		return kPaste
	case "201~":
		return kPasteEnd
	}
	return kIgnore
}

// Only one read is outstanding. Hand the terminal to native sign-in flows
// after the submitting key has been consumed, with no competing stdin reader.
func (s *screen) next(update func()) rune {
	if s.h.in.Buffered() > 0 {
		return s.key()
	}
	ch := make(chan rune, 1)
	go func() { ch <- s.key() }()
	ticker := time.NewTicker(125 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case key := <-ch:
			return key
		case <-ticker.C:
		case <-s.h.changed:
		}
		w, h := termSize()
		before, loading := s.h.remaining, len(s.h.fetching)
		s.h.collect(false)
		if w != s.width || h != s.height || before != s.h.remaining || loading != len(s.h.fetching) {
			if w != s.width || h != s.height {
				s.previous = nil
			}
			s.width, s.height = w, h
			if update != nil {
				update()
			}
			s.draw()
		}
	}
}
func (s *screen) resetInput() {
	s.text = ""
	s.cursor = 0
	s.menu = panel{}
	s.placeholder = "Message AI Hub   ·   / for commands"
}

func (s *screen) selectRow(title string, items []string) int {
	list := make([]row, len(items))
	for i, item := range items {
		list[i] = row{label: item}
	}
	_, index := s.input(title, list, false)
	return index
}
func (s *screen) edit(prompt string, main bool) string {
	text, _ := s.input(prompt, nil, main)
	return text
}

func (s *screen) input(prompt string, items []row, main bool) (string, int) {
	s.resetInput()
	defer s.resetInput()
	s.placeholder = prompt
	picker := items != nil || s.live != nil
	if picker {
		s.placeholder = "Type to filter"
	}
	var value []rune
	var pos, caret int

	for {
		s.text = string(value)
		s.cursor = caret
		slash := main && strings.HasPrefix(s.text, "/") && !strings.HasPrefix(s.text, "//")
		var options []row
		title := prompt
		if picker {
			options = matches(items, s.text, false)
		}
		if slash {
			options = matches(s.h.commands(), strings.ToLower(s.text), true)
			title = "Commands"
		}
		if pos < 0 {
			pos = len(options) - 1
		}
		if pos < 0 || pos >= len(options) {
			pos = 0
		}
		s.menu = panel{title: title, rows: options, pos: pos, picker: picker}
		s.draw()
		refreshChoices := func() {
			if s.live == nil && !slash {
				return
			}
			var selected row
			if pos < len(options) {
				selected = options[pos]
			}
			if s.live != nil {
				title, items = s.live()
				options = matches(items, s.text, false)
			} else {
				options = matches(s.h.commands(), s.text, true)
			}
			pos = max(0, slices.Index(options, selected))
			s.menu = panel{title: title, rows: options, pos: pos, picker: picker}
		}
		key := s.next(refreshChoices)
		if key == kEOF {
			s.h.done = true
			return "", -1
		}
		if key == kPaste {
			var paste []rune
			for {
				ch := s.next(refreshChoices)
				if ch == kEOF {
					s.h.done = true
					return "", -1
				}
				if ch == kPasteEnd {
					break
				}
				if ch == '\r' {
					ch = '\n'
				}
				if unicode.IsPrint(ch) || ch == '\n' || ch == '\t' {
					paste = append(paste, ch)
				}
			}
			value = append(value[:caret], append(paste, value[caret:]...)...)
			caret += len(paste)
			pos = 0
			continue
		}
		switch key {
		case 3, 4, 27:
			if main && len(value) > 0 {
				value = nil
				caret = 0
				pos = 0
				continue
			}
			if main && key != 27 {
				s.h.done = true
			}
			if main && key == 27 {
				continue
			}
			return "", -1
		case kUp, kDown:
			if key == kUp {
				pos--
			} else {
				pos++
			}
			continue
		case kPageUp:
			s.scroll += max(1, s.height-10)
			continue
		case kPageDown:
			s.scroll = max(0, s.scroll-max(1, s.height-10))
			continue
		case kLeft:
			caret = max(0, caret-1)
			continue
		case kRight:
			caret = min(len(value), caret+1)
			continue
		case kHome, 1:
			caret = 0
			continue
		case kEnd, 5:
			caret = len(value)
			s.scroll = 0
			continue
		case 21:
			value = value[caret:]
			caret = 0
			pos = 0
			continue
		case 11:
			value = value[:caret]
			pos = 0
			continue
		case 8, 127:
			if caret > 0 {
				value = append(value[:caret-1], value[caret:]...)
				caret--
				pos = 0
			}
			continue
		case kDelete:
			if caret < len(value) {
				value = append(value[:caret], value[caret+1:]...)
				pos = 0
			}
			continue
		case '\t':
			if slash && len(options) > 0 {
				value = []rune(options[pos].label)
				caret = len(value)
				pos = 0
			}
			continue
		case '\r', '\n':
			s.scroll = 0
			if picker {
				if len(options) > 0 {
					for i, item := range items {
						if item == options[pos] {
							return item.label, i
						}
					}
				}
				continue
			}
			if slash && len(options) > 0 {
				return options[pos].label, -1
			}
			return strings.TrimSpace(s.text), -1
		}
		if !unicode.IsPrint(key) {
			continue
		}
		value = append(value, 0)
		copy(value[caret+1:], value[caret:])
		value[caret] = key
		caret++
		pos = 0
	}
}
