package main

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"
)

// Only product and capability information enters this report. Do not include
// account labels, executable paths, provider error bodies, or project data.
func (h *hub) doctor() {
	h.collect(false)
	h.providerVersions = map[string]string{}
	ctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
	defer cancel()
	type versionInfo struct{ agent, value string }
	versions := make(chan versionInfo, len(agents))
	for _, agent := range agents {
		p := profile{Agent: agent}
		if profiles := h.cfg.profileList(agent); len(profiles) > 0 {
			p = profiles[0]
		}
		go func() { versions <- versionInfo{p.Agent, providerVersion(ctx, p, h.disk.project)} }()
	}
	for range agents {
		v := <-versions
		h.providerVersions[v.agent] = v.value
	}
	h.print("AI Hub %s · provider diagnostics\n", version)
	for _, agent := range agents {
		if _, err := binary(agent); err != nil {
			h.print("  %s · CLI missing from PATH\n", names[agent])
			continue
		}
		profiles := h.cfg.profileList(agent)
		for index, p := range profiles {
			label := names[agent]
			if v := h.providerVersions[agent]; v != "" {
				label += " " + v
			}
			if len(profiles) > 1 {
				label += fmt.Sprintf(" #%d", index+1)
			}
			state := h.discoveryNotes[p.ID]
			switch connected, checked := h.connected[p.ID]; {
			case !checked:
				state = "Checking sign-in"
			case !connected && state == "":
				state = "Sign-in could not be verified · /add-account"
			case connected && h.fetching[p.ID] != nil:
				state = "Fetching models"
			case connected && state == "" && len(h.models[p.ID]) > 0:
				state = fmt.Sprintf("%d models · reasoning where reported", len(h.models[p.ID]))
			case connected && state == "":
				state = "Signed in · model catalog unavailable"
			}
			h.print("  %s · %s\n", label, state)
		}
	}
	h.print("Use /refresh to rerun discovery. Provider versions are shown when available.\n")
}

func providerVersion(ctx context.Context, p profile, project string) string {
	cmd, err := p.command(ctx, "--version")
	if err != nil {
		return ""
	}
	cmd.Dir = project
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	// Extract a semver-looking token rather than echoing arbitrary CLI output.
	for _, token := range strings.Fields(string(out)) {
		token = strings.TrimPrefix(token, "v")
		parts := strings.SplitN(token, "-", 2)
		if len(parts[0]) > 25 || strings.Count(parts[0], ".") != 2 {
			continue
		}
		if strings.IndexFunc(parts[0], func(r rune) bool { return r != '.' && (r < '0' || r > '9') }) == -1 {
			return parts[0]
		}
	}
	return ""
}

func (h *hub) diff() {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for _, check := range []struct {
		label string
		args  []string
	}{
		{"Staged", []string{"diff", "--cached", "--no-ext-diff", "--no-textconv", "--"}},
		{"Unstaged", []string{"diff", "--no-ext-diff", "--no-textconv", "--"}},
	} {
		cmd := exec.CommandContext(ctx, "git", check.args...)
		cmd.Dir = h.disk.project
		out, err := cmd.StdoutPipe()
		if err != nil || cmd.Start() != nil {
			h.print("Git diff could not start. Check whether Git is installed.\n")
			return
		}
		const maxDiff = 48 << 10
		data, err := io.ReadAll(io.LimitReader(out, maxDiff+1))
		if len(data) > maxDiff {
			h.print("\n%s changes\n%s\n[Diff truncated]\n", check.label, clean(string(data[:maxDiff])))
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		} else if waitErr := cmd.Wait(); err != nil || waitErr != nil {
			h.print("Git diff is unavailable. Open AI Hub in a Git working tree.\n")
			return
		} else if len(data) == 0 {
			h.print("%s changes · none\n", check.label)
		} else {
			h.print("\n%s changes\n%s\n", check.label, clean(string(data)))
		}
	}
}
