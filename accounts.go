package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Configuration identifies a profile. Only a successful live probe can make
// it selectable. Probe results are transient and never written as credentials.
type connection struct {
	id    string
	ok    bool
	email string
	list  catalogue
	note  string
}

func (p profile) probe(ctx context.Context, project string) (state connection) {
	state.id = p.ID
	defer func() {
		if ctx.Err() == context.DeadlineExceeded {
			state.note = "Check timed out · try /refresh"
		}
	}()
	if p.Home != "" {
		if info, err := os.Stat(p.Home); err != nil || !info.IsDir() {
			return state
		}
	}
	args := map[string][]string{
		"codex":    {"login", "status"},
		"claude":   {"auth", "status", "--json"},
		"agy":      {"login", "--status"},
		"cursor":   {"status", "--format", "json"},
		"opencode": {"auth", "list", "--format", "json"},
	}
	if p.Agent == "copilot" {
		// Copilot refuses session/new when neither GitHub auth nor BYOK is available.
		r, err := startRPC(ctx, p)
		if err != nil {
			state.note = "Could not start Copilot CLI"
			return state
		}
		defer r.close()
		a, _, err := r.openSession(project, "")
		state.list = a.catalogue()
		state.ok = err == nil
		if state.ok && len(state.list) == 0 {
			// This version can open ACP sessions without publishing the model
			// picker. Ask the SDK server for the same account's catalog.
			state.list, err = p.copilotModels(ctx, project)
			if len(state.list) == 0 {
				state.list = copilotAutoCatalog()
				state.note = "Copilot's full catalog is unavailable"
				if err != nil {
					state.note = "Copilot catalog request failed"
				}
			}
			return state
		}
		if err != nil {
			state.note = "Copilot session check failed"
			if strings.Contains(strings.ToLower(err.Error()), "authentication required") {
				state.note = "Standalone CLI needs sign-in · /add-account"
			}
		}
		return state
	}
	if args[p.Agent] == nil {
		return state
	}
	cmd, err := p.command(ctx, args[p.Agent]...)
	if err != nil {
		return state
	}
	cmd.Dir = project
	out, err := cmd.Output()
	if err != nil {
		if p.Agent == "opencode" {
			state.note = "OpenCode auth check failed"
			if failure, ok := err.(*exec.ExitError); ok {
				stderr := strings.ToLower(string(failure.Stderr))
				if strings.Contains(stderr, "eperm") || strings.Contains(stderr, "operation not permitted") {
					state.note = "OpenCode auth check blocked by permissions"
				}
			}
		}
		return state
	}
	switch p.Agent {
	case "codex", "agy":
		state.ok = true // documented status exit codes
	case "claude", "cursor":
		var status struct {
			LoggedIn, IsAuthenticated bool
			Email                     string
		}
		if json.Unmarshal(out, &status) != nil {
			return state
		}
		state.ok = (p.Agent == "claude" && status.LoggedIn) || (p.Agent == "cursor" && status.IsAuthenticated)
		if state.ok {
			state.email = status.Email
		}
	case "opencode":
		var v any
		if json.Unmarshal(out, &v) != nil {
			state.note = "OpenCode auth output unreadable"
		} else {
			state.ok = hasLogin(v)
			if !state.ok {
				state.note = "No OpenCode provider sign-in · /add-account"
			}
		}
	}
	return state
}
func hasLogin(v any) bool {
	switch data := v.(type) {
	case []any:
		for _, row := range data {
			if hasLogin(row) {
				return true
			}
		}
	case map[string]any:
		for _, field := range []string{"connected", "authenticated", "loggedIn", "active", "configured"} {
			if yes, ok := data[field].(bool); ok {
				return yes
			}
		}
		if data["type"] == "oauth" || data["type"] == "api" || data["type"] == "wellknown" {
			return true
		}
		// OpenCode v2 lists integrations with their saved or environment connections.
		if id, ok := data["id"].(string); ok && id != "" {
			if connections, ok := data["connections"].([]any); ok && len(connections) > 0 {
				return true
			}
		}
		for _, field := range []string{"credentials", "accounts", "integrations", "providers", "connected", "env"} {
			if items, ok := data[field].([]any); ok && hasLogin(items) {
				return true
			}
		}
		for _, value := range data {
			if sub, ok := value.(map[string]any); ok && hasLogin(sub) {
				return true
			}
		}
	}
	return false
}
func (h *hub) refresh() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if h.cancelScan != nil {
		h.cancelScan()
	}
	h.models = map[string]catalogue{}
	if h.cfg.discover(home) {
		if err := h.disk.save(h.cfg); err != nil {
			return err
		}
	}
	h.connected = map[string]bool{}
	h.discoveryNotes = map[string]string{}
	h.providerVersions = map[string]string{}
	ctx, cancel := context.WithCancel(context.Background())
	h.cancelScan = cancel
	h.scanContext = ctx
	h.fetching = map[string]chan connection{}
	h.slots = make(chan struct{}, 4)
	h.pending = make(chan connection, len(h.cfg.Profiles))
	h.changed = make(chan struct{}, 1)
	changed := h.changed
	h.remaining = len(h.cfg.Profiles)
	project := h.disk.project
	slots := make(chan struct{}, 6)
	for _, p := range h.cfg.Profiles {
		go func(p profile, ch chan<- connection) {
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-slots }()
			limit := 5 * time.Second
			if p.Agent == "opencode" || p.Agent == "copilot" {
				limit = 12 * time.Second
			}
			timeout, stop := context.WithTimeout(ctx, limit)
			defer stop()
			state := p.probe(timeout, project)
			ch <- state
			notifyDiscovery(changed)
		}(p, h.pending)
	}
	return nil
}
func notifyDiscovery(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}
func (h *hub) collect(wait bool) {
	defer h.collectModels()
	for h.remaining > 0 {
		var c connection
		if wait {
			c = <-h.pending
		} else {
			select {
			case c = <-h.pending:
			default:
				return
			}
		}
		h.accept(c)
	}
}
func (h *hub) waitAccount(id string) {
	if id == "" {
		return
	}
	if _, known := h.connected[id]; known {
		return
	}
	h.progress("Checking account…")
	defer h.progress("")
	for h.remaining > 0 {
		c := <-h.pending
		h.accept(c)
		if c.id == id {
			break
		}
	}
	h.collectModels()
}
func (h *hub) accept(c connection) {
	h.remaining--
	h.connected[c.id] = c.ok
	h.discoveryNotes[c.id] = c.note
	if c.ok && h.screen != nil {
		if p, ok := h.cfg.find(c.id); ok {
			if p.Agent == "copilot" {
				h.models[p.ID] = c.list
			} else {
				h.fetch(p)
			}
		}
	}
	if c.ok && c.email != "" {
		if p, ok := h.cfg.find(c.id); ok && p.AutoLabel && p.Label != c.email {
			p.Label = c.email
			_ = h.replace(p)
		}
	}
}
func (h *hub) profiles(agent string) []profile {
	var list []profile
	for _, p := range h.cfg.Profiles {
		if (agent == "" || agent == p.Agent) && h.connected[p.ID] {
			list = append(list, p)
		}
	}
	return list
}
func (h *hub) check(p profile) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	c := p.probe(ctx, h.disk.project)
	h.connected[p.ID] = c.ok
	h.discoveryNotes[p.ID] = c.note
	if !c.ok {
		delete(h.models, p.ID)
	}
	return c.ok
}

type loginMethod struct {
	title  string
	args   []string
	secret bool
}

func (p profile) methods() []loginMethod {
	root := map[string][]string{"codex": {"login"}, "claude": {"auth", "login"}, "cursor": {"login"}, "agy": {"login"}, "opencode": {"auth", "login"}, "copilot": {"login"}}[p.Agent]
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var help string
	if cmd, err := p.command(ctx, append(root, "--help")...); err == nil {
		if out, err := cmd.CombinedOutput(); err == nil {
			help = string(out)
		}
	}
	var result []loginMethod
	add := func(title, flag string, secret bool) {
		args := append([]string(nil), root...)
		if flag != "" {
			if !strings.Contains(help, flag) {
				return
			}
			args = append(args, flag)
		}
		result = append(result, loginMethod{title, args, secret})
	}
	switch p.Agent {
	case "codex":
		add("ChatGPT · sign in with your browser", "", false)
		add("Device code · sign in on another device", "--device-auth", false)
		add("OpenAI API key · hidden input", "--with-api-key", true)
		add("Access token · hidden input", "--with-access-token", true)
	case "claude":
		add("Claude subscription · browser", "", false)
		add("Anthropic Console · API billing", "--console", false)
		add("Organization single sign-on", "--sso", false)
	case "agy":
		add("Google · browser", "", false)
		add("Sign-in link · paste an authorization code", "--no-browser", false)
	case "cursor":
		add("Cursor · browser", "", false)
	case "opencode":
		add("Choose provider and sign-in method in OpenCode", "", false)
	case "copilot":
		add("GitHub · browser or device", "", false)
		add("GitHub device code", "--device-code", false)
		add("GitHub token · hidden input", "--with-token", true)
	}
	return result
}

// Secrets go through the provider's stdin, never argv, history or settings.
func (p profile) login(method loginMethod) error {
	cmd, err := p.command(context.Background(), method.args...)
	if err != nil {
		return err
	}
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if method.secret {
		restore := beginMenu()
		if restore == nil {
			return errors.New("secret input requires an interactive terminal")
		}
		defer restore()
		fmt.Print("Paste credential (hidden), then Enter · Esc cancels > ")
		defer fmt.Println()
		input := make([]byte, 0, 16386)
		defer func() { clear(input[:cap(input)]) }()
		rd := bufio.NewReader(os.Stdin)
		for {
			b, err := rd.ReadByte()
			if err != nil {
				return err
			}
			if b == '\r' || b == '\n' {
				break
			}
			if b == 27 || b == 3 || b == 4 {
				return context.Canceled
			}
			if b == 8 || b == 127 {
				if len(input) > 0 {
					input = input[:len(input)-1]
				}
				continue
			}
			if b > 32 && b < 127 {
				input = append(input, b)
			}
			if len(input) > 16384 {
				return errors.New("credential is too long")
			}
		}
		if len(input) == 0 {
			return context.Canceled
		}
		input = append(input, '\n')
		cmd.Stdin = bytes.NewReader(input)
	}
	return cmd.Run()
}

func (h *hub) connect() {
	h.collect(false)
	var rows []string
	for _, key := range agents {
		label := names[key]
		if h.screen != nil {
			label = providerMark(key) + "  " + label
		}
		if _, err := binary(key); err != nil {
			label += "  ·  CLI missing"
		}
		rows = append(rows, label)
	}
	if i := h.pick("Add account  /  Provider", rows); i >= 0 {
		if p, ok := h.addAccount(agents[i]); ok && (h.current.Active.Profile == "" || h.current.Active.Model == "") {
			var t target
			if h.screen != nil {
				t, ok = h.pickChatModel(p.Agent, p.ID, true)
			} else {
				t, ok = h.chooseModel(p)
			}
			if ok {
				h.cfg.Default = t
				h.fresh()
				if err := h.disk.save(h.cfg); err != nil {
					h.print("Could not save default: %s\n", err)
				}
			}
		}
	}
}

func (h *hub) addAccount(agent string) (profile, bool) {
	h.collect(true)
	p := profile{Agent: agent, ID: agent}
	if _, err := binary(agent); err != nil {
		h.print("Install the %s CLI first, then run /refresh.\n", names[agent])
		return profile{}, false
	}
	if list := h.cfg.profileList(agent); len(list) > 0 {
		p = list[0]
	}
	methods := p.methods()
	var rows []string
	for _, method := range methods {
		rows = append(rows, method.title)
	}
	multi := homeVar[agent] != ""
	if multi {
		rows = append(rows, "Link an existing configuration folder")
	}
	i := h.pick("Add account  /  "+names[agent], rows)
	if i < 0 {
		return profile{}, false
	}
	link := i == len(methods)
	if multi {
		p = profile{Agent: agent, ID: uniqueID(), Label: h.ask("Account label · email or user ID > ")}
		if p.Label == "" {
			return profile{}, false
		}
		p.Home = filepath.Join(h.disk.root, "profiles", agent, p.ID)
		if link {
			path := h.ask("Configuration folder > ")
			if path == "" {
				return profile{}, false
			}
			if strings.HasPrefix(path, "~/") {
				home, _ := os.UserHomeDir()
				path = filepath.Join(home, path[2:])
			}
			var err error
			p.Home, err = filepath.Abs(path)
			if st, e := os.Stat(p.Home); err != nil || e != nil || !st.IsDir() {
				h.print("Folder not found.\n")
				return profile{}, false
			}
			for _, known := range h.cfg.profileList(agent) {
				if known.Home == p.Home && !h.connected[known.ID] {
					p.ID = known.ID
				}
			}
		}
		if err := h.cfg.validate(p); err != nil {
			h.print("%s\n", err)
			return profile{}, false
		}
	} else if h.connected[p.ID] && !h.confirm("This CLI uses one shared login. Change it for existing chats?") {
		return profile{}, false
	}
	if !link {
		if p.Home != "" {
			if err := os.MkdirAll(p.Home, 0700); err != nil {
				h.print("Unable to create profile: %s\n", err)
				return profile{}, false
			}
		}
		if err := h.external(func() error { return p.login(methods[i]) }); err != nil {
			h.print("Sign-in did not finish: %s\n", err)
			return profile{}, false
		}
	}
	if !h.check(p) {
		h.print("Could not confirm %s sign-in. Check the CLI and use /refresh.\n", names[agent])
		return profile{}, false
	}
	if multi {
		if err := h.replace(p); err != nil {
			h.print("Could not save profile: %s\n", err)
			return profile{}, false
		}
	} else if _, ok := h.cfg.find(p.ID); !ok {
		h.cfg.Profiles = append(h.cfg.Profiles, p)
		if err := h.disk.save(h.cfg); err != nil {
			h.print("Could not save profile: %s\n", err)
			return profile{}, false
		}
	}
	delete(h.models, p.ID)
	if h.screen != nil {
		h.fetch(p)
	}
	h.print("Connected %s. Choose it with /%s.\n", p.name(), agent)
	return p, true
}
func (h *hub) accounts() error {
	h.collect(true)
	ps := h.profiles("")
	var rows []string
	for _, p := range ps {
		rows = append(rows, p.name())
	}
	rows = append(rows, "＋ Add account")
	i := h.pick("Connected accounts", rows)
	if i < 0 {
		return nil
	}
	if i == len(ps) {
		h.connect()
		return nil
	}
	p := ps[i]
	if homeVar[p.Agent] == "" {
		h.print("%s uses its CLI login. Use /add-account to sign in again.\n", p.name())
		return nil
	}
	if h.pick(p.name(), []string{"Change email or user ID"}) == 0 {
		p.AutoLabel = false
		p.Label = h.ask("New email or user ID > ")
		if p.Label != "" {
			if err := h.replace(p); err != nil {
				h.print("%s\n", err)
			}
		}
	}
	return nil
}
