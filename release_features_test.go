package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestNativePlanning(t *testing.T) {
	for _, tc := range []struct{ agent, behavior, plan, normal string }{
		{"codex", "codex-turn-plan", "Final plan", "Result ready"},
		{"agy", "agy-plan", "ACP plan", "ACP default"},
	} {
		t.Run(tc.agent, func(t *testing.T) {
			s := sandbox(t, tc.agent)
			t.Setenv("AI_HUB_TEST_BEHAVIOR", tc.behavior)
			p := profile{ID: "work", Agent: tc.agent, Home: s.project}
			c := chat{Project: s.project, Active: target{Profile: p.ID, Model: "new"}, Modes: map[string]string{p.ID: "plan"}, Threads: map[string]thread{}}
			var questions int
			opts := turnOptions{clarify: func(q codexQuestion) string {
				questions++
				if q.ID != "scope" || len(q.Options) != 1 {
					t.Fatalf("unexpected clarification: %+v", q)
				}
				return "Small"
			}}
			text, th, err := p.sendTurn(context.Background(), c, "make a plan", opts)
			if err != nil || text != tc.plan || th.Mode != "plan" || (tc.agent == "codex" && questions != 1) {
				t.Fatalf("native plan failed: %q, %+v, %v", text, th, err)
			}
			c.Threads[p.ID], c.Modes[p.ID] = th, "default"
			text, th, err = p.sendTurn(context.Background(), c, "implement it", opts)
			if err != nil || text != tc.normal || th.Mode != "default" {
				t.Fatalf("default mode did not resume: %q, %+v, %v", text, th, err)
			}
		})
	}
}

func TestUnavailablePlanKeepsDraft(t *testing.T) {
	s := sandbox(t, "agy")
	p := profile{ID: "work", Agent: "agy"}
	h := &hub{ui: &ui{out: io.Discard}, disk: s, cfg: settings{Profiles: []profile{p}, Default: target{Profile: p.ID, Model: "new"}}, connected: map[string]bool{p.ID: true}}
	h.fresh()
	h.current.Modes = map[string]string{p.ID: "plan"}
	if err := h.reply("keep this"); err != nil || len(h.current.Turns) != 0 || h.draftRetry != "keep this" {
		t.Fatalf("unsupported mode submitted a turn or lost the draft: %v", err)
	}
}

func TestHistorySharingCanBeDeclined(t *testing.T) {
	s := sandbox(t, "codex", "claude")
	for _, choice := range []struct {
		key, want string
		turn      bool
	}{{"1\n", "", false}, {"3\n", "follow-up", true}, {"4\n", "only in the source history", true}} {
		var output bytes.Buffer
		p := profile{ID: "destination", Agent: "claude", Home: s.project}
		h := &hub{ui: &ui{out: &output, in: bufio.NewReader(strings.NewReader(choice.key))}, disk: s, noHistory: true,
			cfg: settings{Profiles: []profile{p}, Default: target{Profile: p.ID, Model: "opus"}}, connected: map[string]bool{p.ID: true}}
		h.fresh()
		h.current.Turns = []turn{{Target: target{Profile: "source"}, Question: "only in the source history", Answer: "previous answer"}}
		if err := h.reply("follow-up"); err != nil {
			t.Fatal(err)
		}
		if !choice.turn {
			if len(h.current.Turns) != 1 || h.draftRetry != "follow-up" {
				t.Fatal("cancel sent a turn or discarded the draft")
			}
			continue
		}
		if len(h.current.Turns) != 2 || !strings.Contains(h.current.Turns[1].Answer, choice.want) {
			t.Fatalf("missing permitted input: %+v", h.current.Turns)
		}
		if choice.key == "3\n" && strings.Contains(h.current.Turns[1].Answer, "only in the source history") {
			t.Fatal("declined history was sent")
		}
	}
	rows, err := s.history()
	if err != nil || len(rows) != 0 {
		t.Fatal("history was written in --no-history mode")
	}
}

func TestQuotaReportsProviderWindowsAndKeepsUnknownDistinct(t *testing.T) {
	s := sandbox(t, "codex", "agy")
	for _, p := range []profile{{ID: "codex", Agent: "codex", Home: s.project}, {ID: "agy", Agent: "agy"}} {
		windows, err := p.readQuota(context.Background(), s.project)
		want := map[string]float64{"codex": 75, "agy": 42}[p.Agent]
		if err != nil || len(windows) != 1 || windows[0].remaining != want || !strings.Contains(windows[0].label, "shared") {
			t.Fatalf("unexpected %s windows: %+v (%v)", p.Agent, windows, err)
		}
		q := quotaSnapshot{profile: p.ID, checked: time.Now(), windows: windows}
		if q.indicator(target{Profile: p.ID, Model: "new"}) == "" || q.indicator(target{Profile: "other", Model: "new"}) != "" {
			t.Fatal("quota indicator did not respect the active account")
		}
		q.stale = true
		if q.indicator(target{Profile: p.ID, Model: "new"}) != "" {
			t.Fatal("stale quota was shown as current")
		}
	}
}

func TestProviderEnvironmentAndFailureOutput(t *testing.T) {
	t.Setenv("EXAMPLE_UNRELATED_TOKEN", "shell-secret")
	t.Setenv("EXAMPLE_ALLOWED_PROXY", "explicit")
	t.Setenv("OPENAI_API_KEY", "override")
	p := profile{Agent: "codex", PassEnv: []string{"EXAMPLE_ALLOWED_PROXY", "OPENAI_API_KEY"}}
	env := p.providerEnv()
	if !slices.Contains(env, "EXAMPLE_ALLOWED_PROXY=explicit") || slices.Contains(env, "EXAMPLE_UNRELATED_TOKEN=shell-secret") || slices.Contains(env, "OPENAI_API_KEY=override") {
		t.Fatal("provider environment allowed an unrelated credential or dropped an explicit setting")
	}
	if strings.Contains(turnFailure(errors.New("shell-secret")), "shell-secret") || !errors.Is(promptFailure(io.EOF, true), errDeliveryUncertain) {
		t.Fatal("provider details leaked or a lost connection was treated as a confirmed rejection")
	}
}

func TestScrolledTranscriptStaysOnTheSameText(t *testing.T) {
	h := &hub{ui: &ui{out: io.Discard}}
	s := &screen{h: h, width: 80, height: 24}
	h.screen = s
	s.append(strings.Repeat("Line one\nLine two\nLine three\n", 20))
	s.scroll = 10
	before := s.transcript(12, 76)
	s.append("first streamed line\nsecond")
	s.append(" streamed line\nthird streamed line\n")
	if after := s.transcript(12, 76); !slices.Equal(before, after) {
		t.Fatalf("streaming moved the transcript: before %q, after %q", before, after)
	}
}
