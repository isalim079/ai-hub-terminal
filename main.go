package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
)

var version = "0.2.0"

const help = `
  Enter       Send a message in the current chat
  /model      Switch models within the current chat
  /default    Choose what new chats start with
  /new        Start a clean chat using the default
  /history    Restore an AI Hub chat in this folder
  /add-account   Sign in through a provider or link a profile
  /accounts   View connected accounts and change labels
  /effort     Change reasoning effort for the current model
  /refresh    Check installed agents and clear the model cache
  /attach    Add an image or text file to the next message
  /detach    Remove an attachment
  /diff      Show staged and unstaged changes
  /doctor    Show provider diagnostics
  /tools     Review tool activity from this chat
  /help       Show this guide
  /quit       Exit AI Hub

  Jump straight to /codex, /claude, /agy, /cursor, /copilot or /opencode.
  Switch between providers while keeping your AI Hub conversation.
`

type hub struct {
	*ui
	disk             store
	cfg              settings
	current          chat
	models           map[string]catalogue
	connected        map[string]bool
	discoveryNotes   map[string]string
	providerVersions map[string]string
	attachments      []attachment
	draftRetry       string
	tools            []toolActivity
	pending          chan connection
	remaining        int
	cancelScan       context.CancelFunc
	scanContext      context.Context
	slots            chan struct{}
	fetching         map[string]chan connection
	changed          chan struct{}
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

func (h *hub) run() error {
	cfg, err := h.disk.load()
	if err != nil {
		return fmt.Errorf("cannot read settings: %w", err)
	}
	h.cfg = cfg
	if err := h.refresh(); err != nil {
		return err
	}
	defer func() { h.cancelScan() }()
	h.fresh()
	if h.interactive {
		h.openScreen()
	}
	if h.screen != nil {
		defer h.closeScreen()
		if h.current.Active.Profile == "" || h.current.Active.Model == "" {
			if t, ok := h.pickChatModel("", "", true); ok {
				h.cfg.Default = t
				if err := h.disk.save(h.cfg); err != nil {
					return err
				}
				h.fresh()
			}
		}
	} else {
		h.print("\n  AI Hub   /   %s\n", clean(h.disk.project))
	}
	if h.screen == nil && h.cfg.Default.Profile == "" {
		h.print("Checking sign-ins…\n")
		h.collect(true)
		h.clearLog()
		if len(h.profiles("")) == 0 {
			h.print("No confirmed sign-ins. Use /add-account to connect, or /refresh to check again.\n")
			if !h.done {
				h.connect()
			}
		} else {
			h.print("Choose the default for new chats. Change it with /default.\n")
			if chosen, ok := h.selectModel(""); ok {
				h.cfg.Default = chosen
				if err := h.disk.save(h.cfg); err != nil {
					return err
				}
				h.fresh()
				h.clearLog()
			}
		}
	}
	if h.screen == nil {
		h.print("  /model   /default   /history   /add-account   /help\n")
	}
	for !h.done {
		h.collect(false)
		message := h.compose()
		if message == "" {
			continue
		}
		if strings.HasPrefix(message, "/") && !strings.HasPrefix(message, "//") {
			if err := h.command(message); err != nil {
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
	h.attachments = nil
	h.tools = nil
	h.draftRetry = ""
}

func (h *hub) command(command string) error {
	if path, ok := strings.CutPrefix(command, "/attach "); ok {
		h.addAttachment(path)
		return nil
	}
	switch strings.ToLower(command) {
	case "/attach":
		if path := h.ask("Path to an image or text file"); path != "" {
			h.addAttachment(path)
		}
	case "/detach":
		h.detach()
	case "/doctor":
		h.doctor()
	case "/tools":
		h.showTools()
	case "/diff":
		h.diff()
	case "/quit", "/exit":
		h.done = true
	case "/help", "/":
		h.print("%s", help)
	case "/refresh":
		if err := h.refresh(); err != nil {
			return err
		}
		h.print("Checking accounts and models. Use /model to see results as they arrive.\n")
	case "/new":
		h.fresh()
		h.clearLog()
	case "/add-account":
		h.connect()
	case "/effort":
		t := h.current.Active
		h.waitAccount(t.Profile)
		p, ok := h.cfg.find(t.Profile)
		if !ok || !h.connected[p.ID] {
			h.print("Choose a connected account with /model.\n")
			return nil
		}
		model, _ := h.lookup(p).find(t.Model)
		chosen, ok := h.chooseEffort(p, model, true)
		if ok {
			h.current.Active = chosen
			return h.saveChat()
		}
	case "/history", "/resume":
		h.history()
	case "/account", "/accounts":
		return h.accounts()
	case "/default":
		h.waitAccount(h.current.Active.Profile)
		rows := []string{"Choose another model"}
		if h.connected[h.current.Active.Profile] {
			rows = append([]string{"Use " + h.cfg.describe(h.current.Active)}, rows...)
		}
		i := h.pick("Default for new chats", rows)
		if i < 0 {
			return nil
		}
		t := h.current.Active
		if i == len(rows)-1 {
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
		if h.screen != nil {
			h.print("Default model saved.\n")
		} else {
			h.print("New chats will open with %s.\n", clean(h.cfg.describe(t)))
		}
	default:
		key := strings.TrimPrefix(strings.ToLower(command), "/")
		if key == "model" {
			key = ""
		} else if names[key] == "" {
			h.print("Unknown command. Try /help.\n")
			return nil
		}
		t, ok := h.selectModel(key)
		if ok {
			h.current.Active = t
			if h.cfg.Default.Profile == "" {
				h.cfg.Default = t
				if err := h.disk.save(h.cfg); err != nil {
					return err
				}
			}
			if h.screen == nil {
				h.print("Model  ·  %s\n", clean(h.cfg.describe(t)))
			}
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
	h.showChat(c)
}

func (h *hub) showChat(c chat) {
	h.clearLog()
	h.attachments = nil
	h.tools = nil
	h.draftRetry = ""
	h.current = c
	if h.screen != nil {
		var transcript strings.Builder
		for _, t := range c.Turns {
			fmt.Fprintf(&transcript, "\n› %s\n\n%s\n", t.Question, t.Answer)
		}
		h.print("%s", transcript.String())
		return
	}
	for _, t := range c.Turns {
		h.print("\nYou  › %s\n%s\n%s\n", clean(t.Question), clean(h.cfg.describe(t.Target)), clean(t.Answer))
	}
}

func (h *hub) reply(q string) error {
	c := &h.current
	if len(h.attachments) > 0 {
		h.draftRetry = q
	}
	if c.Active.Profile == "" || c.Active.Model == "" {
		h.print("Use /add-account to connect, then /model to choose a model.\n")
		return nil
	}
	h.waitAccount(c.Active.Profile)
	p, ok := h.cfg.find(c.Active.Profile)
	if !ok {
		h.print("Saved account is missing. Choose another with /model.\n")
		return nil
	}
	if !h.connected[p.ID] {
		h.print("Sign-in unconfirmed for %s. Use /refresh or /add-account. Nothing sent.\n", p.name())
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
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	if h.screen != nil {
		h.print("\n› %s\n\n", q)
	} else {
		h.print("\n%s  ·  waiting for reply…\n", clean(h.cfg.describe(c.Active)))
	}
	send := func(account profile, selected target) (string, thread, error) {
		request := *c
		request.Active = selected
		return h.waitReply(ctx, func(show func(string), approve func(permissionRequest) string, activity func(toolActivity)) (string, thread, error) {
			return account.sendTurn(ctx, request, q, turnOptions{
				show: show, approve: approve, attachments: h.attachments, interactive: h.screen != nil,
				activity: func(event toolActivity) {
					event.Provider = names[account.Agent]
					activity(event)
				},
			})
		})
	}
	active := c.Active
	text, t, err := send(p, active)
	if errors.Is(err, errUsageLimit) && len(h.attachments) == 0 && ctx.Err() == nil {
		h.collect(false)
		for _, next := range h.mediumAlternatives(active) {
			if ctx.Err() != nil {
				break
			}
			account, _ := h.cfg.find(next.Profile)
			h.print("Usage limit reached. Trying %s · %s · medium.\n\n", clean(names[account.Agent]), clean(next.Model))
			text, t, err = send(account, next)
			if !errors.Is(err, errUsageLimit) {
				if err == nil {
					c.Active = next
				}
				break
			}
		}
	}
	stopped := ctx.Err() != nil || err == context.Canceled
	cancel()
	h.print("\n")
	if stopped {
		h.print("Cancelled.\n")
		return nil
	}
	if err != nil {
		if len(h.attachments) > 0 {
			h.draftRetry = q
			h.print("Attachments kept in your draft.\n")
		}
		h.print("Unable to continue: %s\n", clean(err.Error()))
		if errors.Is(err, errUsageLimit) {
			h.print("No available fallback with confirmed medium effort. Use /model to choose another model.\n")
		}
		return nil
	}
	c.Turns = append(c.Turns, turn{c.Active, q, text})
	t.Seen = len(c.Turns)
	c.Threads[c.Active.Profile] = t
	h.attachments = nil
	h.draftRetry = ""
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
	return nil
}
