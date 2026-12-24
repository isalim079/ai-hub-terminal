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
	label := "\n" + clean(h.cfg.describe(h.current.Active))
	if h.current.Modes[h.current.Active.Profile] == "plan" {
		label += " · Plan"
	}
	if h.draftRetry != "" {
		label += " · Enter to retry draft or type a new message"
	}
	message := h.ask(label + "  › ")
	if message == "" && !h.done {
		return h.draftRetry
	}
	return message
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
		{"/attach", "Attach an image or text file"},
		{"/paste-image", "Attach an image from the clipboard"},
		{"/detach", "Remove an attachment"},
		{"/mode", "Choose Default or Plan mode"},
		{"/usage", "Check remaining provider quota"},
		{"/delete-chat", "Delete a saved local chat"},
		{"/restart-thread", "Start a new session for the active account"},
		{"/diff", "Review staged and unstaged changes"},
		{"/doctor", "Check provider versions and availability"},
		{"/tools", "Review recent tool activity"},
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
	var exact, prefix, other []row
	for _, item := range list {
		text := strings.ToLower(item.label)
		if text == q {
			exact = append(exact, item)
		} else if strings.HasPrefix(text, q) {
			prefix = append(prefix, item)
		} else if !slash && (strings.Contains(text, q) || strings.Contains(strings.ToLower(item.detail), q)) {
			other = append(other, item)
		}
	}
	return append(append(exact, prefix...), other...)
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
	kNewline
	kBackTab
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
	if err == nil && (p[0] == '\r' || p[0] == '\n') {
		rd.ReadByte()
		return kNewline
	}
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
	case "Z":
		return kBackTab
	case "13;2u", "13;2:1u", "27;2;13~":
		return kNewline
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
	if s.keyRead == nil && s.h.in.Buffered() > 0 {
		return s.key()
	}
	ch := s.readKey()
	ticker := time.NewTicker(125 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case key := <-ch:
			s.keyRead = nil
			return key
		case <-ticker.C:
			if s.emblemVisible {
				s.emblemStep = (s.emblemStep + 1) % emblemFrames
			}
		case <-s.h.changed:
		}
		resized := s.resize()
		before, loading := s.h.remaining, len(s.h.fetching)
		s.h.collect(false)
		if resized || before != s.h.remaining || loading != len(s.h.fetching) {
			if update != nil {
				update()
			}
			s.draw()
		} else if s.emblemVisible {
			s.draw()
		}
	}
}

func (s *screen) readKey() <-chan rune {
	if s.keyRead == nil {
		ch := make(chan rune, 1)
		s.keyRead = ch
		go func() { ch <- s.key() }()
	}
	return s.keyRead
}

// After the opening marker, read the payload as data until the closing
// marker, even if that marker crosses a buffered-read boundary.
func (s *screen) readPaste(multiline bool) ([]rune, error) {
	const end = "[201~"
	var text strings.Builder
	for {
		part, err := s.h.in.ReadString(27)
		if err != nil {
			return nil, err
		}
		text.WriteString(part[:len(part)-1])
		tail, err := s.h.in.Peek(len(end))
		if err != nil {
			return nil, err
		}
		if string(tail) == end {
			s.h.in.Discard(len(end))
			break
		}
	}
	normalized := strings.ReplaceAll(strings.ReplaceAll(text.String(), "\r\n", "\n"), "\r", "\n")
	var paste []rune
	for _, r := range normalized {
		if !multiline && (r == '\n' || r == '\t') {
			r = ' '
		}
		if unicode.IsPrint(r) || r == '\n' || r == '\t' {
			paste = append(paste, r)
		}
	}
	return paste, nil
}

func (s *screen) resetInput() {
	s.text = ""
	s.draft = nil
	s.pastes = nil
	s.draftTop = 0
	s.multiline = false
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
	pasted := false
	if main && s.h.draftRetry != "" {
		value = []rune(s.h.draftRetry)
		caret = len(value)
		s.h.draftRetry = ""
		pasted = true
	}
	nextPaste := kNewline - 1

	for {
		if len(value) == 0 {
			pasted = false
			s.pastes = nil
		}
		s.draft = value
		s.text = string(value)
		s.cursor = caret
		slash := main && !pasted && !strings.ContainsRune(s.text, '\n') && strings.HasPrefix(s.text, "/") && !strings.HasPrefix(s.text, "//")
		s.multiline = main && !slash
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
		var key rune
		if main && len(s.pendingKeys) > 0 {
			key = s.pendingKeys[0]
			s.pendingKeys = s.pendingKeys[1:]
		} else {
			key = s.next(refreshChoices)
		}
		if key == kEOF {
			s.h.done = true
			return "", -1
		}
		if key == kPaste {
			paste, err := s.readPaste(main)
			if err != nil {
				s.h.done = true
				return "", -1
			}
			if main && len(paste) > 0 {
				if s.h.pasteImage(string(paste)) {
					continue
				}
				pasted = true
				if len(paste) > largePasteSize {
					if s.pastes == nil {
						s.pastes = map[rune][]rune{}
					}
					s.pastes[nextPaste] = paste
					paste = []rune{nextPaste}
					nextPaste--
				}
			}
			value = append(value[:caret], append(paste, value[caret:]...)...)
			caret += len(paste)
			pos = 0
			continue
		}
		switch key {
		case 3:
			if main {
				continue
			}
			return "", -1
		case 4, 27:
			if main && len(value) > 0 {
				value = nil
				pasted = false
				s.pastes = nil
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
			direction := 1
			if key == kUp {
				direction = -1
			}
			if s.multiline {
				caret = s.moveDraft(direction)
			} else {
				pos += direction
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
			for _, r := range value[:caret] {
				delete(s.pastes, r)
			}
			value = value[caret:]
			caret = 0
			pos = 0
			continue
		case 11:
			for _, r := range value[caret:] {
				delete(s.pastes, r)
			}
			value = value[:caret]
			pos = 0
			continue
		case 8, 127:
			if caret > 0 {
				delete(s.pastes, value[caret-1])
				value = append(value[:caret-1], value[caret:]...)
				caret--
				pos = 0
			}
			continue
		case kDelete:
			if caret < len(value) {
				delete(s.pastes, value[caret])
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
		case 15, 18:
			if main && (key == 15 || len(s.h.attachments) > 0) {
				s.h.draftRetry = s.expandDraft(value)
				if key == 15 {
					return "/model", -1
				}
				return "/detach", -1
			}
			continue
		case kBackTab:
			if main {
				s.h.draftRetry = s.expandDraft(value)
				return "/mode", -1
			}
			continue
		case kNewline:
			if !main {
				continue
			}
			key = '\n'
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
			text := s.expandDraft(value)
			if pasted || strings.ContainsRune(text, '\n') {
				if strings.HasPrefix(text, "/") {
					text = "/" + text
				}
				return text, -1
			}
			return strings.TrimSpace(text), -1
		}
		if !unicode.IsPrint(key) && key != '\n' {
			continue
		}
		value = append(value, 0)
		copy(value[caret+1:], value[caret:])
		value[caret] = key
		caret++
		pos = 0
	}
}
