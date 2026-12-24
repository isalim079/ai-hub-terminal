package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"
	"unicode"
)

const (
	reset       = "\x1b[0m"
	ink         = "\x1b[38;2;230;235;248m"
	quiet       = "\x1b[38;2;149;159;185m"
	blue        = "\x1b[38;2;130;192;255m"
	mint        = "\x1b[38;2;117;218;192m"
	amber       = "\x1b[38;2;247;203;141m"
	iris        = "\x1b[38;2;179;165;249m"
	field       = "\x1b[48;2;46;52;72m"
	focus       = "\x1b[48;2;142;198;255m\x1b[38;2;16;28;48m"
	bold        = "\x1b[1m"
	enterScreen = "\x1b[?1049h\x1b[?2004h\x1b[2J"
	exitScreen  = "\x1b[0m\x1b[?7h\x1b[?25h\x1b[?2004l\x1b[?1049l"
)

type row struct{ label, detail string }
type panel struct {
	title, query string
	rows         []row
	pos          int
	picker       bool
}
type screen struct {
	h             *hub
	restore       func()
	width, height int
	previous      []string
	log           []string
	scroll        int
	status        string
	replyStatus   string
	menu          panel
	text          string
	draft         []rune
	pastes        map[rune][]rune
	draftTop      int
	multiline     bool
	cursor        int
	placeholder   string
	cellAspect    float64
	emblemStep    int
	emblemVisible bool
	live          func() (string, []row)
	keyRead       chan rune
	pendingKeys   []rune
}

func (h *hub) openScreen() bool {
	restore := beginMenu()
	if restore == nil {
		return false
	}
	s := &screen{h: h, restore: restore}
	s.resize()
	h.screen = s
	io.WriteString(h.out, enterScreen)
	return true
}
func (u *ui) closeScreen() {
	if u.screen != nil {
		io.WriteString(u.out, exitScreen)
		u.screen.restore()
		u.screen = nil
	}
}
func (h *hub) external(run func() error) error {
	// The terminal sends Ctrl+C to the entire foreground process group.
	// Keep the launcher alive while the child handles its own interrupts.
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	defer signal.Stop(interrupts)
	if h.screen == nil {
		return run()
	}
	old := h.screen
	h.closeScreen()
	defer func() {
		old.restore() // also restore the original mode after a child crashes
		if h.openScreen() {
			h.screen.log = old.log
		}
	}()
	return run()
}
func (h *hub) waitReply(ctx context.Context, run func(func(string), func(permissionRequest) string, func(toolActivity)) (string, thread, error)) (string, thread, error) {
	show := func(chunk string) { h.print("%s", clean(chunk)) }
	if h.screen == nil {
		return run(show, func(request permissionRequest) string {
			if request.local != nil {
				return request.local()
			}
			return ""
		}, func(event toolActivity) { h.rememberTool(event) })
	}

	restore := replySignals()
	defer restore()
	defer func() {
		h.screen.replyStatus = ""
		h.screen.draw()
	}()
	type result struct {
		text   string
		thread thread
		err    error
	}
	type approvalPrompt struct {
		request permissionRequest
		answer  chan string
	}
	permissions := make(chan approvalPrompt)
	ask := func(request permissionRequest) string {
		prompt := approvalPrompt{request: request, answer: make(chan string, 1)}
		select {
		case permissions <- prompt:
		case <-ctx.Done():
			return ""
		}
		select {
		case answer := <-prompt.answer:
			return answer
		case <-ctx.Done():
			return ""
		}
	}
	chunks := make(chan string, 32)
	activities := make(chan toolActivity, 32)
	var activeTool string
	handleTool := func(event toolActivity) {
		event = h.rememberTool(event)
		activeTool = event.Status + " · " + event.Title
	}
	done := make(chan result, 1)
	start := time.Now()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	frames := []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")
	receiving := false
	draw := func() {
		elapsed := time.Since(start)
		status := "Waiting for reply"
		if activeTool != "" {
			status = activeTool
		} else if receiving {
			status = "Receiving response"
		} else if elapsed < time.Second {
			status = "Sending message"
		}
		h.screen.replyStatus = fmt.Sprintf("%c  %s  ·  %s  ·  Ctrl+C to cancel", frames[int(elapsed/(100*time.Millisecond))%len(frames)], status, elapsed.Truncate(time.Second))
		h.screen.draw()
	}
	draw()
	go func() {
		text, thread, err := run(func(chunk string) { chunks <- chunk }, ask, func(event toolActivity) { activities <- event })
		done <- result{text, thread, err}
	}()
	for {
		var keys <-chan rune
		if h.interactive && len(h.screen.pendingKeys) == 0 {
			keys = h.screen.readKey()
		}
		select {
		case key := <-keys:
			s := h.screen
			s.keyRead = nil
			switch key {
			case kPageUp:
				s.scroll += max(1, s.height-10)
			case kPageDown:
				s.scroll = max(0, s.scroll-max(1, s.height-10))
			case kEnd:
				s.scroll = 0
			case '\r', '\n':
				// Enter during a running turn never submits the next draft.
			default:
				s.pendingKeys = append(s.pendingKeys, key)
			}
			draw()
		case chunk := <-chunks:
			activeTool = ""
			if !receiving {
				receiving = true
				draw()
			}
			show(chunk)
		case event := <-activities:
			handleTool(event)
			draw()
		case prompt := <-permissions:
			for len(chunks) > 0 {
				show(<-chunks)
			}
			h.screen.replyStatus = ""
			restore()
			answer := h.choosePermission(prompt.request)
			replySignals()
			prompt.answer <- answer
			draw()
		case reply := <-done:
			for len(activities) > 0 {
				handleTool(<-activities)
			}
			for len(chunks) > 0 {
				show(<-chunks)
			}
			return reply.text, reply.thread, reply.err
		case <-ticker.C:
			h.screen.resize()
			draw()
		}
	}
}
func (u *ui) clearLog() {
	if u.screen != nil {
		u.screen.log = nil
		u.screen.scroll = 0
	}
}
func (u *ui) progress(text string) {
	if u.screen != nil {
		u.screen.status = text
		u.screen.draw()
	} else if text != "" {
		u.print("%s\n", text)
	}
}

func (s *screen) append(text string) {
	if text == "" {
		return
	}
	parts := strings.Split(strings.ReplaceAll(text, "\t", "    "), "\n")
	if s.scroll > 0 {
		margin := 2
		if s.width < 50 {
			margin = 1
		}
		w := max(1, s.width-2*margin)
		wrapped := func(line string) int {
			rows, used := 1, 0
			for _, r := range line {
				if used > 0 && used+cells(r) > w {
					rows++
					used = 0
				}
				used += cells(r)
			}
			return rows
		}
		if len(s.log) > 0 {
			last := s.log[len(s.log)-1]
			if last != "" {
				s.scroll -= wrapped(last)
			}
			if last+parts[0] != "" || len(parts) > 1 {
				s.scroll += wrapped(last + parts[0])
			}
		}
		for i := 1; i < len(parts); i++ {
			if parts[i] != "" || i < len(parts)-1 {
				s.scroll += wrapped(parts[i])
			}
		}
	}
	if n := len(s.log); n != 0 {
		s.log[n-1] += parts[0]
		parts = parts[1:]
	}
	s.log = append(s.log, parts...)
	s.draw()
}

func cells(r rune) int {
	if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || r == 0x200d {
		return 0
	}
	if r >= 0x1100 && (r <= 0x115f || r >= 0x2e80 && r <= 0xa4cf || r >= 0xac00 && r <= 0xd7a3 || r >= 0xf900 && r <= 0xfaff || r >= 0xfe10 && r <= 0xfe6f || r >= 0xff01 && r <= 0xff60 || r >= 0x1f300 && r <= 0x1faff || r >= 0x20000) {
		return 2
	}
	return 1
}
func width(s string) int {
	n := 0
	for _, r := range s {
		n += cells(r)
	}
	return n
}
func clip(s string, w int) string {
	if w <= 0 {
		return ""
	}
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	if width(s) <= w {
		return s
	}
	used := 0
	for i, r := range s {
		used += cells(r)
		if used >= w {
			return s[:i] + "…"
		}
	}
	return s
}
func spaces(n int) string        { return strings.Repeat(" ", max(0, n)) }
func pad(s string, w int) string { s = clip(s, w); return s + spaces(w-width(s)) }

func (s *screen) resize() bool {
	width, height, aspect := termSize()
	if width == s.width && height == s.height && aspect == s.cellAspect {
		return false
	}
	s.width, s.height, s.cellAspect = width, height, aspect
	s.previous = nil
	return true
}

func (s *screen) transcript(limit, w int) []string {
	var lines []string
	for i := len(s.log) - 1; i >= 0 && len(lines) < limit+s.scroll; i-- {
		raw := s.log[i]
		if raw == "" && i == len(s.log)-1 {
			continue
		}
		var wrap []string
		start, used := 0, 0
		for at, r := range raw {
			if used+cells(r) > w && used > 0 {
				wrap = append(wrap, raw[start:at])
				start = at
				used = 0
			}
			used += cells(r)
		}
		wrap = append(wrap, raw[start:])
		for j := len(wrap) - 1; j >= 0; j-- {
			lines = append(lines, wrap[j])
		}
	}
	s.scroll = min(s.scroll, max(0, len(lines)-limit))
	lines = lines[s.scroll:min(len(lines), s.scroll+limit)]
	for i, j := 0, len(lines)-1; i < j; i, j = i+1, j-1 {
		lines[i], lines[j] = lines[j], lines[i]
	}
	return lines
}

func (s *screen) footer(w int) string {
	h := s.h
	active := h.current.Active
	p, ok := h.cfg.find(active.Profile)
	if !ok {
		return quiet + clip("  No account selected   /add-account   /model", w)
	}
	if !h.connected[p.ID] {
		if h.remaining > 0 {
			return quiet + clip("  Checking connected accounts…", w)
		}
		return amber + clip("  Sign-in unavailable   /refresh   /add-account", w)
	}
	level := active.Effort
	if level == "" {
		if t := h.current.Threads[active.Profile]; t.Seen > 0 && t.Seen <= len(h.current.Turns) &&
			h.current.Turns[t.Seen-1].Target == active && validLevel(t.ReportedEffort) {
			level = t.ReportedEffort
		} else if model, ok := h.models[p.ID].find(active.Model); ok && validLevel(model.Default) {
			level = model.Default + " (default)"
		} else {
			level = "provider default"
		}
	}
	if h.current.Modes[p.ID] == "plan" {
		level = "Plan · " + level
	}
	effort := "  " + clip(level+h.quota.indicator(active), max(5, w/2))
	provider := "  " + providerMark(p.Agent) + " " + p.name() + "   "
	if width(provider+active.Model+effort) > w {
		provider = "  " + names[p.Agent] + "  "
	}
	if w-width(provider+effort) < 4 {
		provider = "  " + providerMark(p.Agent) + " "
	}
	model := clip(active.Model, w-width(provider+effort))
	left := provider + model + effort
	path := clip(h.disk.project, w-width(left)-6)
	if path != "" {
		path = "   ·  " + path
	}
	return mint + clip(provider, w) + ink + bold + model + reset + amber + clip(effort, w-width(provider+model)) + quiet + path
}

func providerMark(agent string) string {
	return map[string]string{"codex": "⌘", "claude": "✳", "agy": "◈", "cursor": "◩", "opencode": "▣", "copilot": "◎"}[agent]
}
func (s *screen) frame() ([]string, int, int) {
	s.emblemVisible = false
	w, h := max(1, s.width), max(1, s.height)
	rows := make([]string, h)
	if w < 22 || h < 11 {
		rows[0] = amber + clip("Enlarge terminal", w)
		return rows, 1, 1
	}
	margin := 2
	if w < 50 {
		margin = 1
	}
	inner := w - 2*margin
	indent := spaces(margin)
	header := " AI Hub Terminal"
	if w < 45 {
		header = " AI Hub"
	}
	ver := "  v" + version
	right := fmt.Sprintf("%d connected", len(s.h.profiles("")))
	if s.h.remaining > 0 {
		right = fmt.Sprintf("%d connected  ·  scanning…", len(s.h.profiles("")))
	}
	if width(header+ver+right)+8 > inner {
		right = ""
	}
	if width(header+ver)+4 > inner {
		ver = ""
	}
	rows[0] = indent + blue + "⠿" + ink + bold + header + reset + quiet + ver + spaces(inner-width(header+ver+right)-1) + mint + right
	rows[1] = indent + quiet + clip(s.h.disk.project, inner)
	band := h - 5
	rows[h-2] = s.footer(w)
	hint := "Enter  send     Alt+Enter  newline     Shift+Tab  mode     /  commands"
	if s.scroll > 0 {
		hint = "PgDn  newer messages     End  latest"
	}
	if s.status != "" {
		hint = s.status
	}
	if s.menu.picker || len(s.menu.rows) > 0 {
		hint = "↑ ↓  move    Enter  select    Esc  back"
	}
	rows[h-1] = indent + quiet + clip(hint, inner)
	inputW := s.draftWidth()
	var attachments string
	if len(s.h.attachments) > 0 && !s.menu.picker && s.menu.title != "Commands" {
		var names []string
		for _, a := range s.h.attachments {
			names = append(names, fmt.Sprintf("[%s · %s]", a.name, a.size()))
		}
		attachments = strings.Join(names, " ") + "  ·  Ctrl+R remove"
		if s.status == "" && s.scroll == 0 {
			rows[h-1] = indent + quiet + clip("Enter  send     Ctrl+O  switch model     Ctrl+R  remove attachment", inner)
		}
	}
	cursorRow, cursorW := 0, 0
	var input []string
	if s.multiline && len(s.draft) > 0 {
		lines := s.draftLines(inputW)
		cursorRow, cursorW = s.draftPosition(lines, inputW)
		maxRows := max(1, h-9)
		if attachments != "" {
			maxRows = max(1, maxRows-1)
		}
		count := min(maxRows, len(lines))
		s.draftTop = min(s.draftTop, len(lines)-count)
		if cursorRow < s.draftTop {
			s.draftTop = cursorRow
		}
		if cursorRow >= s.draftTop+count {
			s.draftTop = cursorRow - count + 1
		}
		for _, line := range lines[s.draftTop : s.draftTop+count] {
			input = append(input, line.text)
		}
		cursorRow -= s.draftTop
	} else {
		value := []rune(s.text)
		loc := min(len(value), max(0, s.cursor))
		start := loc
		for start > 0 && cursorW+cells(value[start-1]) < inputW {
			start--
			cursorW += cells(value[start])
		}
		input = []string{clip(string(value[start:]), inputW)}
	}
	band -= len(input) - 1
	rows[band] = field + spaces(w)
	rows[band+len(input)+1] = field + spaces(w)
	for i, line := range input {
		tone, marker := ink, "  "
		if i == 0 {
			marker = "› "
			if s.draftTop > 0 {
				marker = "↑ "
			}
		}
		if s.text == "" {
			tone, line = quiet, clip(s.placeholder, inputW)
		}
		rows[band+1+i] = field + indent + blue + marker + tone + line + spaces(w-margin-2-width(line))
	}
	bottom := band - 1
	if attachments != "" {
		rows[bottom] = indent + iris + clip(attachments, inner)
		bottom--
	}
	m := s.menu
	if m.picker || m.title == "Commands" {
		count := min(8, len(m.rows), max(0, bottom-3))
		first := max(0, min(m.pos-count+1, len(m.rows)-count))
		for j := 0; j < count; j++ {
			index := first + j
			item := m.rows[index]
			line := pad(item.label, inner-2)
			if item.detail != "" && inner > 28 {
				col := min(19, inner/2)
				if m.picker {
					col = inner / 2
				}
				line = pad(item.label, col) + pad(item.detail, inner-2-col)
			}
			if index == m.pos {
				rows[bottom-count+1+j] = focus + indent + "› " + line + spaces(margin)
			} else {
				rows[bottom-count+1+j] = indent + "  " + quiet + line
			}
		}
		bottom -= count
		if len(m.rows) == 0 && bottom >= 3 {
			empty := "No matches"
			if s.live != nil && strings.Contains(m.title, "unavailable") {
				empty = "No reported models. Try /refresh from chat."
			}
			if s.live != nil && strings.Contains(m.title, "scanning") {
				empty = "Reading available models…"
			}
			rows[bottom] = indent + quiet + clip(empty, inner)
			bottom--
		}
		if bottom >= 2 {
			counter := fmt.Sprintf("  %d/%d", min(m.pos+1, len(m.rows)), len(m.rows))
			rows[bottom] = indent + blue + bold + clip(m.title, inner-width(counter)) + reset + quiet + counter
			bottom--
		}
	}
	space := max(0, bottom-3)
	if len(s.log) > 0 && space > 0 {
		limit := space
		if s.replyStatus != "" {
			limit--
			if space >= 3 {
				limit--
			}
		}
		lines := s.transcript(limit, inner)
		for i, line := range lines {
			tone := ink
			if strings.HasPrefix(line, "› ") {
				tone = blue + bold
			}
			rows[3+i] = indent + tone + clip(line, inner)
		}
		if s.replyStatus != "" {
			statusRow := 3 + len(lines)
			if len(lines) > 0 && space >= 3 {
				statusRow++
			}
			rows[statusRow] = indent + iris + clip(s.replyStatus, inner)
		}
	} else if space > 2 && !m.picker && len(m.rows) == 0 {
		art, columns := emblem(inner, space, s.cellAspect, s.emblemStep)
		if len(art) > 0 {
			s.emblemVisible = true
			top := 3 + (space-len(art))/2
			for i, line := range art {
				rows[top+i] = spaces((w-columns)/2) + line
			}
		} else {
			rows[3+space/2] = spaces((w-13)/2) + iris + "◌ ── ◈ ── ◌"
		}
	}
	return rows, band + 2 + cursorRow, margin + 3 + cursorW
}

func (s *screen) draw() {
	rows, y, x := s.frame()
	var b strings.Builder
	b.WriteString("\x1b[?25l\x1b[?7l")
	if len(s.previous) != len(rows) {
		b.WriteString("\x1b[2J")
	}
	for i, line := range rows {
		if len(rows) == len(s.previous) && s.previous[i] == line {
			continue
		}
		if os.Getenv("NO_COLOR") != "" {
			line = stripColor(line)
			fmt.Fprintf(&b, "\x1b[%d;1H\x1b[2K%s", i+1, line)
		} else {
			fmt.Fprintf(&b, "\x1b[%d;1H\x1b[2K%s%s", i+1, line, reset)
		}
	}
	s.previous = rows
	fmt.Fprintf(&b, "\x1b[?7h\x1b[%d;%dH\x1b[?25h", y, x)
	io.WriteString(s.h.out, b.String())
}

func stripColor(line string) string {
	var plain strings.Builder
	for {
		before, after, found := strings.Cut(line, "\x1b[")
		plain.WriteString(before)
		if !found {
			return plain.String()
		}
		_, line, found = strings.Cut(after, "m")
		if !found {
			return plain.String()
		}
	}
}
