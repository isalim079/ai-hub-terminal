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
	for _, tc := range []struct{ keys, want string }{
		{"/\x1b[B\r", "/effort"}, {"/ad\r", "/add-account"}, {"/m\t\r", "/model"},
		{"//model\r", "//model"}, {"Abd\x1b[Dc\r", "Abcd"},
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
func TestScreenSizes(t *testing.T) {
	ansi := regexp.MustCompile("\x1b\\[[0-9;]*m")
	h := &hub{ui: &ui{out: io.Discard}, cfg: settings{Profiles: []profile{{ID: "one", Agent: "codex", Label: "a-long-account-label"}}}, connected: map[string]bool{"one": true}, current: chat{Active: target{"one", "model", "medium"}}}
	s := screen{h: h, art: emblem(), text: "/m", cursor: 2, menu: panel{title: "Commands", rows: h.commands()}}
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
