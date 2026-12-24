package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestSignedOutStaysHidden(t *testing.T) {
	s := sandbox(t, "claude", "cursor-agent")
	t.Setenv("AI_HUB_TEST_BEHAVIOR", "signed-out")
	if err := os.Mkdir(filepath.Join(s.project, ".claude"), 0700); err != nil {
		t.Fatal(err)
	}
	h, log := runInput(t, s, "", "/model", "/quit")
	if len(h.profiles("")) != 0 || !strings.Contains(log, "No connected providers") || !strings.Contains(log, "Add account  /  Provider") {
		t.Fatal(log)
	}
	for _, item := range h.commands() {
		if item.label == "/claude" || item.label == "/cursor" {
			t.Fatal(item)
		}
	}
	if _, ok := h.cfg.find("cursor"); !ok {
		t.Fatal("an unavailable account should retain its settings")
	}
}

func TestOpenCodeUsesItsNormalAuthService(t *testing.T) {
	s := sandbox(t, "opencode")
	t.Setenv("AI_HUB_TEST_BEHAVIOR", "opencode-login")
	p := profile{ID: "opencode", Agent: "opencode"}
	if state := p.probe(context.Background(), s.project); !state.ok {
		t.Fatal("the OpenCode profile should use the existing service's sign-ins")
	}
	list, _, err := p.catalogue(s.project)
	if err != nil || len(list) == 0 {
		t.Fatalf("expected models through OpenCode ACP: %v", err)
	}
}

func TestCopilotFindsModelsOutsideACP(t *testing.T) {
	s := sandbox(t, "copilot")
	t.Setenv("AI_HUB_TEST_BEHAVIOR", "copilot-sdk")
	p := profile{ID: "copilot", Agent: "copilot"}
	state := p.probe(context.Background(), s.project)
	model, ok := state.list.find("available-model")
	if !state.ok || !ok || model.Default != "medium" || !slices.Equal(model.Efforts, []string{"low", "medium"}) {
		t.Fatalf("expected the SDK catalog after an empty ACP response: %#v", state)
	}
	c := chat{Active: target{Profile: p.ID, Model: model.ID, Effort: "medium"}, Project: s.project}
	got, _, err := p.send(context.Background(), c, "hello", func(string) {})
	if err != nil || got != "--acp --model available-model --reasoning-effort medium" {
		t.Fatalf("selection did not reach Copilot: %q, %v", got, err)
	}
}

func TestCopilotSessionCatalogAndAuto(t *testing.T) {
	for _, tc := range []struct{ behavior, model string }{
		{"copilot-sdk-session", "available-model"},
		{"copilot-sdk-empty", "auto"},
	} {
		t.Run(tc.behavior, func(t *testing.T) {
			s := sandbox(t, "copilot")
			t.Setenv("AI_HUB_TEST_BEHAVIOR", tc.behavior)
			p := profile{ID: "copilot", Agent: "copilot"}
			state := p.probe(context.Background(), s.project)
			if _, ok := state.list.find(tc.model); !state.ok || !ok {
				t.Fatalf("expected %q in the fallback catalog: %#v", tc.model, state)
			}
		})
	}
}

func TestCopilotReplySurvivesMixedUpdates(t *testing.T) {
	s := sandbox(t, "copilot")
	t.Setenv("AI_HUB_TEST_BEHAVIOR", "mixed-acp-updates")
	p := profile{ID: "copilot", Agent: "copilot"}
	c := chat{Active: target{Profile: p.ID, Model: "auto"}, Project: s.project}
	var output strings.Builder
	got, session, err := p.send(context.Background(), c, "review this", func(chunk string) { output.WriteString(chunk) })
	if err != nil || got != "First second third" || output.String() != got || session.ReportedEffort != "medium" {
		t.Fatalf("unexpected response %q, session %#v, error %v", got, session, err)
	}
}

func TestCopilotPromptsForToolPermission(t *testing.T) {
	for _, tc := range []struct {
		keys    string
		allowed bool
	}{
		{"\x1b[B\r", true},
		{"\r", false},
	} {
		s := sandbox(t, "copilot")
		t.Setenv("AI_HUB_TEST_BEHAVIOR", "tool-permission")
		var output bytes.Buffer
		p := profile{ID: "copilot", Agent: "copilot"}
		h := &hub{
			ui:   &ui{in: bufio.NewReader(strings.NewReader(tc.keys)), out: &output},
			disk: s, cfg: settings{Profiles: []profile{p}, Default: target{Profile: p.ID, Model: "auto"}},
			connected: map[string]bool{p.ID: true},
		}
		h.screen = &screen{h: h, width: 90, height: 30}
		h.fresh()
		if err := h.reply("read an image"); err != nil {
			t.Fatal(err)
		}
		rendered := output.String()
		log := strings.Join(h.screen.log, "\n")
		if !strings.Contains(rendered, "Allow once") || !strings.Contains(rendered, "/example/input.png") ||
			strings.Contains(log, "/example/input.png") || strings.Contains(rendered, "Allow always") {
			t.Fatal("expected a one-time prompt with temporary tool details")
		}
		if tc.allowed {
			if len(h.current.Turns) != 1 || h.current.Turns[0].Answer != "I read the file." {
				t.Fatal("tool approval did not continue the reply")
			}
		} else if len(h.current.Turns) != 0 || !strings.Contains(log, "the tool action was declined") {
			t.Fatal("decline did not produce a specific explanation")
		}
	}
}

func TestAccessMethodsRespectCLI(t *testing.T) {
	s := sandbox(t, "codex")
	p := profile{Agent: "codex", ID: "test", Home: s.project}
	methods := p.methods()
	if len(methods) != 3 || methods[1].args[1] != "--device-auth" || !methods[2].secret || methods[2].args[1] != "--with-api-key" {
		t.Fatal(methods)
	}
}

func TestRememberAndForwardEffort(t *testing.T) {
	for _, agent := range []string{"claude", "codex"} {
		t.Run(agent, func(t *testing.T) {
			s := sandbox(t, agent)
			t.Setenv("AI_HUB_TEST_BEHAVIOR", "efforts")
			if err := os.Mkdir(filepath.Join(s.project, "."+agent), 0700); err != nil {
				t.Fatal(err)
			}
			h, log := runInput(t, s, "1", "1", "1", "2", "test", "/quit")
			if h.cfg.Default.Effort != "high" || len(h.current.Turns) != 1 {
				t.Fatal(log)
			}
			h, log = runInput(t, s, "/history", "1", "follow-up", "/effort", "2", "/quit")
			if h.current.Active.Effort != "low" || h.cfg.Default.Effort != "high" || len(h.current.Turns) != 2 {
				t.Fatal(log)
			}
			want := "--effort high"
			if agent == "codex" {
				want = `model_reasoning_effort="high"`
			}
			for _, turn := range h.current.Turns {
				if turn.Target.Effort != "high" || !strings.Contains(turn.Answer, want) {
					t.Fatal(log)
				}
			}
			c, err := s.restore(h.current.ID)
			if err != nil || c.Active.Effort != "low" {
				t.Fatal(c, err)
			}
		})
	}
}

func TestACPRechecksModelOptions(t *testing.T) {
	s := sandbox(t, "agy")
	t.Setenv("AI_HUB_TEST_BEHAVIOR", "efforts")
	p := profile{ID: "agy", Agent: "agy"}
	m, err := p.acpEfforts(s.project, "new")
	if err != nil || !slices.Equal(m.Efforts, []string{"light", "deep"}) {
		t.Fatal(err, m)
	}
	c := chat{Active: target{Profile: p.ID, Model: "new", Effort: "deep"}, Project: s.project}
	text, _, err := p.send(context.Background(), c, "hi", func(string) {})
	if err != nil || text != "reply newdeep" {
		t.Fatal(text, err)
	}
	c.Active.Effort = "unsupported"
	if _, _, err = p.send(context.Background(), c, "hi", func(string) { t.Fatal("unexpected inference") }); err == nil {
		t.Fatal("unsupported level accepted")
	}
}

func TestLocalModelCache(t *testing.T) {
	p := profile{Home: t.TempDir()}
	cache := `{"models":[{"slug":"local-one","visibility":"list","default_reasoning_level":"medium","supported_reasoning_levels":[{"effort":"medium"},{"effort":"high"}]},{"slug":"private","visibility":"hidden"}]}`
	if err := os.WriteFile(filepath.Join(p.Home, "models_cache.json"), []byte(cache), 0600); err != nil {
		t.Fatal(err)
	}
	list := p.cachedCodexModels()
	if len(list) != 1 || !list[0].Cached || list[0].Default != "medium" || len(list[0].Efforts) != 2 {
		t.Fatal(list)
	}
}

func TestComposer(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	for _, tc := range []struct{ keys, want string }{
		{"/\x1b[B\r", "/effort"}, {"/ad\r", "/add-account"}, {"/m\t\r", "/model"}, {"/mode\r", "/mode"},
		{"//model\r", "//model"}, {"Abd\x1b[Dc\r", "Abcd"},
		{"keep\x03 writing\r", "keep writing"},
		{"\x1b[200~first\nsecond\x1b[201~\r", "first\nsecond"},
	} {
		var out bytes.Buffer
		h := &hub{ui: &ui{in: bufio.NewReader(strings.NewReader(tc.keys)), out: &out}}
		h.screen = &screen{h: h, width: 90, height: 25}
		if got := h.compose(); got != tc.want {
			t.Fatalf("keys %q yielded %q", tc.keys, got)
		}
		if strings.HasPrefix(tc.keys, "/") && !strings.HasPrefix(tc.keys, "//") && !strings.Contains(out.String(), focus) {
			t.Fatal("missing live selection")
		}
	}
}
func TestComposerPasteAndNewline(t *testing.T) {
	long := strings.Repeat("log line\n", 160)
	for _, tc := range []struct{ keys, want, placeholder string }{
		{"before\x1b[200~" + long + "\x1b[201~after\r", "before" + long + "after", "[Pasted text"},
		{"before\x1b[200~" + long + "\x1b[201~\x7fafter\r", "beforeafter", "[Pasted text"},
		{"\x1b[200~/quit\x1b[201~\r", "//quit", ""},
		{"\x1b[200~a\r\nb\rc\t\x1b[201~\r", "a\nb\nc\t", ""},
		{"first\x1b[13;2usecond\x1b\rthird\r", "first\nsecond\nthird", ""},
		{"abc\x1b[13;2udef\x1b[A!\r", "abc!\ndef", ""},
	} {
		var out bytes.Buffer
		h := &hub{ui: &ui{in: bufio.NewReader(strings.NewReader(tc.keys)), out: &out}}
		h.screen = &screen{h: h, width: 60, height: 23}
		if got := h.compose(); got != tc.want || (tc.placeholder != "" && !strings.Contains(out.String(), tc.placeholder)) {
			t.Fatalf("unexpected draft, got %q, want %q", short(got, 45), short(tc.want, 45))
		}
	}
}

func TestComposerWrapsWithinTerminal(t *testing.T) {
	h := &hub{ui: &ui{out: io.Discard}}
	ansi := regexp.MustCompile("\x1b\\[[0-9;]*m")
	for _, text := range []string{
		"the first words are visible " + strings.Repeat("directory/", 10) + " final words",
		strings.Repeat("a long multiline draft 界\n", 40),
	} {
		s := &screen{h: h, width: 37, height: 16, text: text, draft: []rune(text), multiline: true}
		lines := s.draftLines(s.draftWidth())
		first, _, _ := s.frame()
		if !strings.Contains(strings.Join(first, "\n"), lines[0].text) || len(lines) < 2 {
			t.Fatal("the draft did not wrap from its first line")
		}
		s.cursor = len(s.draft)
		rows, y, x := s.frame()
		if x < 1 || x > s.width || y < 4 || y >= s.height-1 {
			t.Fatalf("caret out of bounds at %d,%d", x, y)
		}
		for _, row := range rows {
			if width(ansi.ReplaceAllString(row, "")) > s.width {
				t.Fatalf("row overflow: %q", row)
			}
		}
	}
}

func TestScreenSizes(t *testing.T) {
	ansi := regexp.MustCompile("\x1b\\[[0-9;]*m")
	h := &hub{ui: &ui{out: io.Discard}, cfg: settings{Profiles: []profile{{ID: "one", Agent: "codex", Label: "a-long-account-label"}}}, connected: map[string]bool{"one": true}, current: chat{Active: target{"one", "model", "medium"}}}
	s := screen{h: h, text: "/m", cursor: 2, menu: panel{title: "Commands", rows: h.commands()}}
	for _, w := range []int{1, 20, 22, 25, 30, 35, 40, 65, 81, 150} {
		for _, height := range []int{1, 8, 11, 20, 40} {
			s.width = w
			s.height = height
			rows, y, x := s.frame()
			if len(rows) != height || x < 1 || x > w || y < 1 || y > height {
				t.Fatalf("invalid cursor %d,%d on %dx%d", x, y, w, height)
			}
			for i, line := range rows {
				if width(ansi.ReplaceAllString(line, "")) > w {
					t.Errorf("overflow %d on %dx%d: %q", i, w, height, line)
				}
			}
		}
	}
}

func TestFooterShowsReasoningEffort(t *testing.T) {
	active := target{Profile: "agy", Model: "gemini-4-neon"}
	h := &hub{
		cfg:       settings{Profiles: []profile{{ID: "agy", Agent: "agy"}}},
		connected: map[string]bool{"agy": true},
		current:   chat{Active: active},
	}
	s := screen{h: h}
	assertEffort := func(w int, want string) {
		t.Helper()
		if got := s.footer(w); !strings.Contains(got, want) {
			t.Errorf("footer at width %d should show %q, got %q", w, want, got)
		}
	}
	assertEffort(80, "provider default")
	h.models = map[string]catalogue{"agy": {{ID: active.Model, Default: "medium"}}}
	assertEffort(80, "medium (default)")
	h.current.Turns = []turn{{Target: active}}
	h.current.Threads = map[string]thread{"agy": {Seen: 1, ReportedEffort: "high"}}
	assertEffort(80, "high")
	h.current.Active.Effort = "low"
	assertEffort(24, "low")
	h.current.Active = target{Profile: "agy", Model: "another-model"}
	assertEffort(80, "provider default")
}
