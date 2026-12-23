package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
)

var version = "0.1.0-dev"

const help = `
  /model      Switch the agent, account or model in this chat
  /default    Choose what new chats start with
  /new        Start a clean chat using the default
  /history    Find a saved chat in this folder
  /accounts   Add, link, sign in to or rename a Codex or Claude account
  /refresh    Check installed agents and clear the model cache
  /help       Show this guide
  /quit       Exit AI Hub

  Jump straight to /codex, /claude, /agy, /cursor, /copilot or /opencode.
  Start a message with // to send a literal slash. Ctrl+C cancels a reply.
`

type hub struct {
	*ui
	disk    store
	cfg     settings
	current chat
	models  map[string][]string
}

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "--help", "-h":
			fmt.Print("Run ai-hub in a project folder.\n", help)
		case "--version":
			fmt.Println("ai-hub", version)
		default:
			fmt.Fprintln(os.Stderr, "Run ai-hub without arguments, or use --help.")
			os.Exit(2)
		}
		return
	}
	disk, err := location()
	if err == nil {
		err = (&hub{ui: terminal(), disk: disk}).run()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "AI Hub:", clean(err.Error()))
		os.Exit(1)
	}
}

func (h *hub) refresh() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	h.models = make(map[string][]string)
	if h.cfg.discover(home) {
		return h.disk.save(h.cfg)
	}
	return nil
}

func (h *hub) run() error {
	cfg, err := h.disk.load()
	if err != nil {
		return fmt.Errorf("cannot read settings: %w", err)
	}
	h.cfg = cfg
	if err := h.refresh(); err != nil {
		return err
	}
	h.print("\n  AI Hub   /   %s\n", clean(h.disk.project))
	if h.cfg.Default.Profile == "" {
		h.print("\n  Welcome! Choose a default for new chats. You can change it with /default.\n")
		if len(h.cfg.Profiles) == 0 {
			h.print("  Install and sign in to Codex, Claude, Antigravity, Cursor, Copilot or OpenCode, then restart ai-hub.\n")
			return nil
		}
		chosen, ok := h.selectModel("")
		if !ok {
			return nil
		}
		h.cfg.Default = chosen
		if err := h.disk.save(h.cfg); err != nil {
			return err
		}
	}
	h.fresh()
	h.print("  /model   /default   /history   /accounts   /help\n")
	for !h.done {
		message := h.ask("\n" + clean(h.cfg.describe(h.current.Active)) + "  › ")
		if message == "" {
			continue
		}
		if strings.HasPrefix(message, "/") && !strings.HasPrefix(message, "//") {
			if err := h.command(strings.ToLower(message)); err != nil {
				return err
			}
		} else {
			if strings.HasPrefix(message, "//") {
				message = message[1:]
			}
			if err := h.reply(message); err != nil {
				return err
			}
		}
	}
	return nil
}
func (h *hub) fresh() {
	h.current = chat{Project: h.disk.project, Active: h.cfg.Default, Threads: map[string]thread{}}
}

func (h *hub) command(command string) error {
	switch command {
	case "/quit", "/exit":
		h.done = true
	case "/help", "/":
		h.print("%s", help)
	case "/refresh":
		if err := h.refresh(); err != nil {
			return err
		}
		h.print("Agent list refreshed. Use /model to fetch models.\n")
	case "/new":
		h.fresh()
	case "/history", "/resume":
		h.history()
	case "/account", "/accounts":
		return h.accounts()
	case "/default":
		i := h.pick("Default for new chats", []string{"Use " + h.cfg.describe(h.current.Active), "Choose another model"})
		if i < 0 {
			return nil
		}
		t := h.current.Active
		if i == 1 {
			var ok bool
			if t, ok = h.selectModel(""); !ok {
				return nil
			}
		}
		h.cfg.Default = t
		if err := h.disk.save(h.cfg); err != nil {
			return err
		}
		if len(h.current.Turns) == 0 {
			h.fresh()
		}
		h.print("New chats will open with %s.\n", clean(h.cfg.describe(t)))
	default:
		key := strings.TrimPrefix(command, "/")
		if key == "model" {
			key = ""
		} else if names[key] == "" {
			h.print("Unknown command. Try /help.\n")
			return nil
		}
		t, ok := h.selectModel(key)
		if ok {
			h.current.Active = t
			return h.saveChat()
		}
	}
	return nil
}

func (h *hub) history() {
	chats, err := h.disk.history()
	if err != nil {
		h.print("History: %s\n", clean(err.Error()))
	}
	if len(chats) == 0 {
		h.print("No saved chats in this folder yet.\n")
		return
	}
	var rows []string
	for _, c := range chats {
		rows = append(rows, fmt.Sprintf("%s  %s  ·  %s", c.Updated.Local().Format("Jan 02 15:04"), short(c.Title, 24), h.cfg.describe(c.Active)))
	}
	i := h.pick("History · newest first", rows)
	if i < 0 {
		return
	}
	c, err := h.disk.restore(chats[i].ID)
	if err != nil {
		h.print("Could not open chat: %s\n", clean(err.Error()))
		return
	}
	h.current = c
	for _, t := range h.current.Turns {
		h.print("\nYou  › %s\n%s\n%s\n", clean(t.Question), clean(h.cfg.describe(t.Target)), clean(t.Answer))
	}
}

func (h *hub) reply(q string) error {
	c := &h.current
	p, ok := h.cfg.find(c.Active.Profile)
	if !ok {
		h.print("Saved account is missing. Choose another with /model.\n")
		return nil
	}
	if _, err := binary(p.Agent); err != nil {
		h.print("%s. Try /model.\n", err)
		return nil
	}
	if p.Home != "" {
		if st, err := os.Stat(p.Home); err != nil || !st.IsDir() {
			h.print("Account folder unavailable. Check /accounts or /model.\n")
			return nil
		}
	}
	if n := len(c.Turns); n > 0 && c.Turns[n-1].Target.Profile != p.ID {
		if !h.confirm("Share recent chat text with " + clean(p.name()) + "? Use /new to start separately.") {
			h.print("Nothing sent.\n")
			return nil
		}
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	h.print("\n%s  ·  waiting for reply…\n", clean(p.name()))
	text, t, err := p.send(ctx, *c, q, func(chunk string) { h.print("%s", clean(chunk)) })
	stopped := ctx.Err() != nil || err == context.Canceled
	cancel()
	h.print("\n")
	if stopped {
		h.print("Cancelled.\n")
		return nil
	}
	if err != nil {
		h.print("Unable to continue: %s\n", clean(err.Error()))
		return nil
	}
	c.Turns = append(c.Turns, turn{c.Active, q, text})
	c.Threads[p.ID] = t
	return h.saveChat()
}

func (h *hub) saveChat() error {
	prior := h.current.ID
	if err := h.disk.record(&h.current); err != nil {
		return err
	}
	if prior != "" && prior != h.current.ID {
		h.print("Another copy of this chat changed. Saved your version separately in /history.\n")
	}
	return nil
}

func (h *hub) selectModel(agent string) (target, bool) {
	for !h.done {
		selected := agent
		if selected == "" {
			selected = h.chooseAgent()
			if selected == "" {
				break
			}
		}
		if _, err := binary(selected); err != nil {
			h.print("%s\n", err)
			break
		}
		if len(h.cfg.profileList(selected)) == 0 {
			h.print("Run /refresh to discover this agent.\n")
			break
		}
		for !h.done {
			p, ok := h.chooseAccount(selected)
			if !ok {
				break
			}
			if t, ok := h.chooseModel(p); ok {
				return t, true
			}
			if homeVar[selected] == "" {
				break
			}
		}
		if agent != "" {
			break
		}
	}
	return target{}, false
}
func (h *hub) chooseAgent() string {
	var available, rows []string
	for _, key := range agents {
		if _, err := binary(key); err == nil && len(h.cfg.profileList(key)) > 0 {
			available = append(available, key)
			rows = append(rows, names[key])
		}
	}
	if len(rows) == 0 {
		h.print("No supported CLI found. Check PATH and use /refresh.\n")
		return ""
	}
	i := h.pick("Choose an agent", rows)
	if i < 0 {
		return ""
	}
	return available[i]
}
func (h *hub) chooseAccount(agent string) (profile, bool) {
	profiles := h.cfg.profileList(agent)
	p := profiles[0]
	if homeVar[agent] != "" {
		var rows []string
		for _, item := range profiles {
			rows = append(rows, item.name())
		}
		rows = append(rows, "+ Add account")
		i := h.pick("Choose an account", rows)
		if i < 0 {
			return profile{}, false
		}
		if i == len(profiles) {
			var ok bool
			if p, ok = h.addAccount(agent); !ok {
				return profile{}, false
			}
		} else {
			p = profiles[i]
		}
	}
	return p, true
}
func (h *hub) chooseModel(p profile) (target, bool) {
	agent := p.Agent
	list, cached := h.models[p.ID]
	if !cached {
		h.print("Looking up models for %s…\n", clean(p.name()))
		var email string
		var err error
		list, email, err = p.catalogue(h.disk.project)
		if err != nil {
			h.print("Model list unavailable. %s\n", clean(err.Error()))
		}
		if email != "" && p.AutoLabel && email != p.Label {
			updated := p
			updated.Label = email
			if h.replace(updated) == nil {
				p = updated
			}
		}
		if len(list) > 0 {
			h.models[p.ID] = list
		}
	}
	label := p.name()
	if agent == "claude" {
		label += " · aliases"
	}
	rows := append([]string{}, list...)
	rows = append(rows, "Enter a model ID…")
	i := h.pick(label, rows)
	if i < 0 {
		return target{}, false
	}
	model := rows[i]
	if i == len(list) {
		model = h.ask("Model ID > ")
	}
	if model == "" || strings.HasPrefix(model, "-") {
		return target{}, false
	}
	return target{p.ID, model}, true
}

func (h *hub) replace(p profile) error {
	if err := h.cfg.validate(p); err != nil {
		return err
	}
	cfg := h.cfg
	cfg.Profiles = append([]profile(nil), cfg.Profiles...)
	found := false
	for i, v := range cfg.Profiles {
		if p.ID == v.ID {
			cfg.Profiles[i] = p
			found = true
		}
	}
	if !found {
		cfg.Profiles = append(cfg.Profiles, p)
	}
	if err := h.disk.save(cfg); err != nil {
		return err
	}
	h.cfg = cfg
	delete(h.models, p.ID)
	return nil
}
func (h *hub) addAccount(agent string) (profile, bool) {
	i := h.pick("Add "+names[agent], []string{"Sign in to a new profile", "Link an existing configuration directory"})
	if i < 0 {
		return profile{}, false
	}
	p := profile{Agent: agent, ID: uniqueID(), Label: h.ask("Email or user ID > ")}
	if p.Label == "" {
		return profile{}, false
	}
	p.Home = filepath.Join(h.disk.root, "profiles", agent, p.ID)
	if i == 1 {
		dir := h.ask("Configuration folder > ")
		if dir == "" {
			return profile{}, false
		}
		if strings.HasPrefix(dir, "~/") {
			home, _ := os.UserHomeDir()
			dir = filepath.Join(home, dir[2:])
		}
		path, err := filepath.Abs(dir)
		if st, e := os.Stat(path); err != nil || e != nil || !st.IsDir() {
			h.print("Folder not found.\n")
			return profile{}, false
		}
		p.Home = path
	}
	if err := h.cfg.validate(p); err != nil {
		h.print("%s\n", clean(err.Error()))
		return profile{}, false
	}
	if i == 0 {
		if err := os.MkdirAll(p.Home, 0700); err != nil {
			h.print("%s\n", clean(err.Error()))
			return profile{}, false
		}
		if err := p.login(); err != nil {
			h.print("Login failed: %s\n", clean(err.Error()))
			return profile{}, false
		}
	}
	if err := h.replace(p); err != nil {
		h.print("Could not save account: %s\n", clean(err.Error()))
		return profile{}, false
	}
	h.print("Added %s. Choose it with /%s.\n", clean(p.name()), agent)
	return p, true
}
func (h *hub) accounts() error {
	var rows []string
	var ps []profile
	for _, p := range h.cfg.Profiles {
		if homeVar[p.Agent] != "" {
			rows = append(rows, p.name())
			ps = append(ps, p)
		}
	}
	rows = append(rows, "+ Add Codex", "+ Add Claude")
	i := h.pick("Accounts", rows)
	if i < 0 {
		return nil
	}
	if i >= len(ps) {
		agent := []string{"codex", "claude"}[i-len(ps)]
		if _, err := binary(agent); err != nil {
			h.print("%s\n", err)
			return nil
		}
		h.addAccount(agent)
		return nil
	}
	p := ps[i]
	h.print("%s\n", clean(p.Home))
	switch h.pick(p.name(), []string{"Change email or user ID", "Sign in to this profile"}) {
	case 0:
		p.AutoLabel = false
		p.Label = h.ask("New email or user ID > ")
		if p.Label != "" {
			if err := h.replace(p); err != nil {
				h.print("%s\n", clean(err.Error()))
			}
		}
	case 1:
		if h.confirm("This can replace the login used for existing chats. Continue?") {
			if err := os.MkdirAll(p.Home, 0700); err != nil {
				return err
			}
			if err := p.login(); err != nil {
				h.print("Login failed: %s\n", clean(err.Error()))
			}
			delete(h.models, p.ID)
		}
	}
	return nil
}
