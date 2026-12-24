package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLiveModelSelection(t *testing.T) {
	for _, tc := range []struct {
		keys string
		want target
	}{
		{"second\r\r", target{"b", "custom", "tiny"}},
		{"second\r\x1b[B\r", target{"b", "custom", "maximal"}},
	} {
		h := &hub{ui: &ui{in: bufio.NewReader(strings.NewReader(tc.keys)), out: io.Discard}, cfg: settings{Profiles: []profile{
			{ID: "a", Agent: "codex", Label: "first"}, {ID: "b", Agent: "codex", Label: "second"}, {ID: "c", Agent: "agy"},
		}}, connected: map[string]bool{"a": true, "b": true, "c": true}, models: map[string]catalogue{
			"a": {{ID: "custom"}}, "b": {{ID: "custom", Efforts: []string{"tiny", "maximal"}}}, "c": nil,
		}}
		h.screen = &screen{h: h, width: 80, height: 24}
		got, ok := h.pickChatModel("", "", false)
		if !ok || got != tc.want {
			t.Fatal(got, ok)
		}
	}
}

func TestDiscoveryDuringSelection(t *testing.T) {
	s := sandbox(t, "codex")
	if err := os.Mkdir(filepath.Join(s.project, ".codex"), 0700); err != nil {
		t.Fatal(err)
	}
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	h := &hub{ui: &ui{out: io.Discard, in: bufio.NewReader(reader)}, disk: s}
	h.screen = &screen{h: h, width: 80, height: 24}
	if err := h.refresh(); err != nil {
		t.Fatal(err)
	}
	defer h.cancelScan()
	go func() {
		defer writer.Close()
		for i := 0; i < 90; i++ {
			time.Sleep(160 * time.Millisecond)
			if _, err := io.WriteString(writer, "two\r\x15"); err != nil {
				return
			}
		}
	}()
	t1, ok := h.pickChatModel("", "", false)
	if !ok || t1.Model != "two" || !h.connected[t1.Profile] {
		t.Fatalf("no live update: %#v", t1)
	}
}

func TestChatSwitchesProvidersWithoutLeavingScreen(t *testing.T) {
	s := sandbox(t, "codex", "agy")
	t.Setenv("AI_HUB_TEST_BEHAVIOR", "efforts")
	p := profile{ID: "work", Agent: "codex", Label: "work", Home: s.project}
	initial := target{Profile: p.ID, Model: "one", Effort: "high"}
	h := &hub{
		ui:        &ui{in: bufio.NewReader(strings.NewReader("new\r\x1b[B\r\x1b[B\x1b[B\x1b[B\rwork\r\r\x1b[B\x1b[B\x1b[B\r")), out: io.Discard},
		disk:      s,
		cfg:       settings{Profiles: []profile{p, {ID: "agy", Agent: "agy"}}, Default: initial},
		connected: map[string]bool{"work": true, "agy": true},
		models: map[string]catalogue{
			"work": {{ID: "one", Default: "high", Efforts: []string{"high", "low"}}},
			"agy":  {{ID: "new"}},
		},
	}
	view := &screen{h: h, width: 90, height: 25}
	h.screen = view
	h.fresh()
	if err := h.reply("first message"); err != nil {
		t.Fatal(err)
	}
	id := h.current.ID
	if id == "" {
		t.Fatal("first message was not saved")
	}
	if err := h.command("/model"); err != nil {
		t.Fatal(err)
	}
	if err := h.reply("try the other provider"); err != nil {
		t.Fatal(err)
	}
	if err := h.command("/model"); err != nil {
		t.Fatal(err)
	}
	if err := h.reply("back to the first provider"); err != nil {
		t.Fatal(err)
	}
	c, err := s.restore(id)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Turns) != 3 || c.Turns[1].Target != (target{Profile: "agy", Model: "new", Effort: "deep"}) {
		t.Fatalf("unexpected turns: %#v", c.Turns)
	}
	if reply := c.Turns[2].Answer; !strings.Contains(reply, "resume") || !strings.Contains(reply, "try the other provider") || strings.Contains(reply, "first message") {
		t.Fatalf("expected to resume Codex with only missing context: %s", reply)
	}
	if h.screen != view || c.Active != initial || h.cfg.Default != initial {
		t.Fatal("switching changed the screen or default")
	}
	for _, line := range view.log {
		if strings.HasPrefix(line, "Model  ·") || strings.Contains(line, "waiting for reply") {
			t.Fatalf("unexpected status in chat transcript: %q", line)
		}
	}
	if view.status != "" {
		t.Fatalf("working status was not cleared: %q", view.status)
	}
	h.current.Active.Effort = "low"
	if err := h.saveChat(); err != nil {
		t.Fatal(err)
	}
	if err := s.save(h.cfg); err != nil {
		t.Fatal(err)
	}
	reopened := &hub{ui: &ui{in: bufio.NewReader(strings.NewReader("/quit\r")), out: io.Discard}, disk: s}
	reopened.screen = &screen{h: reopened, width: 90, height: 25, restore: func() {}}
	if err := reopened.run(); err != nil {
		t.Fatal(err)
	}
	if reopened.current.ID != "" || len(reopened.current.Turns) != 0 || len(reopened.current.Threads) != 0 || reopened.current.Active != initial {
		t.Fatalf("expected a fresh chat with the default model: %#v", reopened.current)
	}

	h.in = bufio.NewReader(strings.NewReader("\r"))
	h.history()
	if h.current.ID != id || h.current.Active.Effort != "low" || h.cfg.Default.Effort != "high" {
		t.Fatalf("history did not restore the saved chat and effort: %#v", h.current.Active)
	}
	restored := strings.Join(view.log, "\n")
	if strings.Contains(restored, p.name()) || !strings.Contains(restored, "› first message") {
		t.Fatalf("unexpected restored transcript: %q", restored)
	}
	if err := h.command("/new"); err != nil {
		t.Fatal(err)
	}
	if h.current.ID != "" || len(h.current.Turns) != 0 || len(h.current.Threads) != 0 || len(view.log) != 0 || h.current.Active != initial {
		t.Fatalf("/new did not clear the session: %#v", h.current)
	}
	if err := h.reply("a fresh question"); err != nil {
		t.Fatal(err)
	}
	if len(h.current.Turns) != 1 || h.current.ID == id {
		t.Fatal("expected a separate conversation")
	}
	if reply := h.current.Turns[0].Answer; strings.Contains(reply, "resume") || strings.Contains(reply, "Previous chat") {
		t.Fatalf("fresh chat used prior context: %s", reply)
	}
	if saved, err := s.restore(id); err != nil || len(saved.Turns) != 3 {
		t.Fatalf("earlier chat is unavailable in history: %v", err)
	}

}

func TestReplyActivityStaysOutsideTranscript(t *testing.T) {
	var output bytes.Buffer
	h := &hub{ui: &ui{out: &output}}
	h.screen = &screen{h: h, width: 90, height: 25, log: []string{"› prompt", ""}}
	text, _, err := h.waitReply(context.Background(), func(show func(string), _ func(permissionRequest) string, _ func(toolActivity)) (string, thread, error) {
		time.Sleep(250 * time.Millisecond)
		show("First ")
		show("second")
		return "First second", thread{}, nil
	})
	if err != nil || text != "First second" {
		t.Fatalf("unexpected reply %q: %v", text, err)
	}
	if rendered := output.String(); !strings.Contains(rendered, "⠋") || !strings.Contains(rendered, "⠙") || !strings.Contains(rendered, "Receiving response") {
		t.Fatal("expected animation and receiving status")
	}
	if h.screen.replyStatus != "" || strings.Join(h.screen.log, "\n") != "› prompt\nFirst second" {
		t.Fatal("reply status remained visible or entered the transcript")
	}
}

func TestUsageLimitSwitchesToMedium(t *testing.T) {
	for _, behavior := range []string{"quota", "quota-after-tool"} {
		t.Run(behavior, func(t *testing.T) {
			s := sandbox(t, "codex")
			t.Setenv("AI_HUB_TEST_BEHAVIOR", behavior)
			p := profile{ID: "work", Agent: "codex", Home: s.project}
			start := target{Profile: p.ID, Model: "limited", Effort: "low"}
			var log bytes.Buffer
			h := &hub{
				ui:        &ui{out: &log},
				disk:      s,
				cfg:       settings{Profiles: []profile{p}, Default: start},
				connected: map[string]bool{p.ID: true},
				models: map[string]catalogue{p.ID: {
					{ID: "limited", Efforts: []string{"low", "medium"}},
					{ID: "low-only", Efforts: []string{"low"}},
					{ID: "available", Efforts: []string{"medium"}},
				}},
			}
			h.fresh()
			if err := h.reply("Continue this chat"); err != nil {
				t.Fatal(err)
			}
			if behavior == "quota-after-tool" {
				if h.current.Active != start || len(h.current.Turns) != 0 || strings.Contains(log.String(), "Trying") {
					t.Fatalf("unexpected retry after tool work: %s", log.String())
				}
				return
			}
			if h.current.Active.Model != "available" || h.current.Active.Effort != "medium" || h.cfg.Default != start {
				t.Fatalf("unexpected fallback target: %#v", h.current.Active)
			}
			if len(h.current.Turns) != 1 || !strings.Contains(h.current.Turns[0].Answer, `model_reasoning_effort="medium"`) {
				t.Fatalf("expected one saved reply using medium effort: %s", log.String())
			}
		})
	}
}
