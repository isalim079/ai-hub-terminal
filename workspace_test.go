package main

import (
	"bufio"
	"bytes"
	"context"
	"image"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAttachmentDraftAndProviderDelivery(t *testing.T) {
	pngPath := filepath.Join(t.TempDir(), "Mixed Case.png")
	file, err := os.Create(pngPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		file.Close()
		t.Fatal(err)
	}
	file.Close()

	for _, behavior := range []string{"image-reply", "codex-turn-image", "claude-image", "no-image"} {
		t.Run(behavior, func(t *testing.T) {
			agent := "copilot"
			question := "What's in this?"
			switch behavior {
			case "codex-turn-image":
				agent = "codex"
			case "claude-image":
				agent, question = "claude", ""
			}
			s := sandbox(t, agent)
			t.Setenv("AI_HUB_TEST_BEHAVIOR", behavior)
			p := profile{ID: "work", Agent: agent, Home: s.project}
			h := &hub{
				ui:        &ui{out: io.Discard, in: bufio.NewReader(strings.NewReader("\x1b[200~" + pngPath + "\x1b[201~" + question + "\r"))},
				disk:      s,
				cfg:       settings{Profiles: []profile{p}, Default: target{Profile: "work", Model: "auto"}},
				connected: map[string]bool{"work": true},
			}
			h.screen = &screen{h: h, width: 100, height: 28}
			h.fresh()
			q := h.compose()
			if q != question || h.done || len(h.attachments) != 1 || h.attachments[0].name != "Mixed Case.png" {
				t.Fatal("the pasted image path should become an attachment")
			}
			if err := h.reply(q); err != nil {
				t.Fatal(err)
			}
			if behavior == "no-image" {
				if h.draftRetry != q || len(h.attachments) != 1 || len(h.current.Turns) != 0 {
					t.Fatal("unsupported image must leave the draft intact")
				}
				return
			}
			if len(h.attachments) != 0 || len(h.current.Turns) != 1 || h.current.Turns[0].Question != q {
				t.Fatal("attachment should be delivered without persisting its payload")
			}
			want := "Image received"
			if agent == "codex" {
				want = "Result ready"
			}
			if h.current.Turns[0].Answer != want {
				t.Fatalf("unexpected reply: %s", h.current.Turns[0].Answer)
			}
			saved, err := s.restore(h.current.ID)
			if err != nil || len(saved.Turns) != 1 || len(saved.Turns[0].Attachments) != 1 || saved.Turns[0].Attachments[0] != "Mixed Case.png" {
				t.Fatalf("attachment filename missing from saved turn: %v", err)
			}
			if !strings.Contains(strings.Join(h.screen.log, "\n"), "[Mixed Case.png]") {
				t.Fatal("attachment filename missing from transcript")
			}
		})
	}
}

func TestCodexAppServerApprovalAndActivity(t *testing.T) {
	s := sandbox(t, "codex")
	t.Setenv("AI_HUB_TEST_BEHAVIOR", "codex-turn-approval")
	p := profile{ID: "codex", Agent: "codex", Home: s.project}
	c := chat{Project: s.project, Active: target{Profile: p.ID, Model: "available"}}
	var output strings.Builder
	var events []toolActivity
	text, thread, started, err := p.sendCodex(context.Background(), c, "review tests", turnOptions{
		show: func(s string) { output.WriteString(s) },
		approve: func(p permissionRequest) string {
			if !strings.Contains(string(p.ToolCall.RawInput), "go test ./...") {
				t.Fatal("approval must include command")
			}
			return p.option("allow_once")
		},
		activity: func(event toolActivity) { events = append(events, event) },
	})
	if err != nil || !started || thread.ID != "codex-app-thread" || text != "Result ready" || output.String() != text {
		t.Fatalf("turn failed: %q %v", text, err)
	}
	if len(events) != 2 || events[1].Output != "tests passed" {
		t.Fatalf("unexpected tool events: %#v", events)
	}
}

func TestDiffReportsProjectChanges(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git unavailable")
	}
	project := t.TempDir()
	for _, args := range [][]string{
		{"init", "--quiet"},
		{"add", "sample.txt"},
	} {
		if args[0] == "add" {
			if err := os.WriteFile(filepath.Join(project, "sample.txt"), []byte("sample line\n"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.Command("git", args...)
		cmd.Dir = project
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	var out bytes.Buffer
	h := &hub{ui: &ui{out: &out}, disk: store{project: project}}
	h.diff()
	if !strings.Contains(out.String(), "Staged changes") || !strings.Contains(out.String(), "+sample line") {
		t.Fatalf("missing project diff: %s", out.String())
	}
}

func TestQuotaFallbackKeepsBackupThreadSeparate(t *testing.T) {
	s := sandbox(t, "codex")
	t.Setenv("AI_HUB_TEST_BEHAVIOR", "quota")
	main := profile{ID: "main", Agent: "codex", Home: s.project}
	backup := profile{ID: "backup", Agent: "codex", Home: s.project}
	h := &hub{
		ui:        &ui{out: io.Discard, in: bufio.NewReader(strings.NewReader("2\n"))},
		disk:      s,
		cfg:       settings{Profiles: []profile{main, backup}, Default: target{Profile: main.ID, Model: "limited"}},
		connected: map[string]bool{main.ID: true, backup.ID: true},
		models:    map[string]catalogue{backup.ID: {{ID: "available", Efforts: []string{"medium"}}}},
	}
	h.fresh()
	if err := h.reply("continue"); err != nil {
		t.Fatal(err)
	}
	if h.current.Active.Profile != backup.ID || h.current.Threads[backup.ID].ID == "" || h.current.Threads[main.ID].ID != "" {
		t.Fatalf("fallback thread associated with wrong account: %#v", h.current.Threads)
	}
}

func TestDraftControlsKeepAttachments(t *testing.T) {
	h := &hub{ui: &ui{in: bufio.NewReader(strings.NewReader("keep this draft\x0f")), out: io.Discard}}
	h.screen = &screen{h: h, width: 90, height: 20}
	h.attachments = []attachment{{name: "example.txt", mime: "text/plain", data: []byte("sample")}}
	if command := h.compose(); command != "/model" || h.draftRetry != "keep this draft" || len(h.attachments) != 1 {
		t.Fatalf("model switch lost the draft: %q %q", command, h.draftRetry)
	}
	h.in = bufio.NewReader(strings.NewReader("\r"))
	if after := h.compose(); after != "keep this draft" {
		t.Fatalf("restored draft %q", after)
	}
}
