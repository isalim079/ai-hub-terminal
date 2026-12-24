package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type profile struct {
	ID, Agent, Label, Home string
	AutoLabel              bool
	PassEnv                []string `json:",omitempty"`
}
type target struct{ Profile, Model, Effort string }
type settings struct {
	Profiles []profile
	Default  target
}
type turn struct {
	Target           target
	Question, Answer string
	Attachments      []string `json:",omitempty"`
}

func (t turn) message() string {
	if len(t.Attachments) == 0 {
		return t.Question
	}
	files := "[" + strings.Join(t.Attachments, "] [") + "]"
	if t.Question == "" {
		return files
	}
	return t.Question + "\n  " + files
}

type thread struct {
	ID             string
	Seen           int
	ReportedEffort string `json:",omitempty"`
	Mode           string `json:",omitempty"`
}
type chat struct {
	ID      string
	Project string
	Updated time.Time
	Active  target
	Turns   []turn
	Threads map[string]thread
	Modes   map[string]string `json:",omitempty"`
}

// Summary stays first on disk so opening the picker never reads whole transcripts.
type summary struct {
	ID, Title string
	Updated   time.Time
	Active    target
}
type savedChat struct {
	Summary summary
	Chat    chat
}
type store struct{ root, project string }

func uniqueID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}

func location() (store, error) {
	dir, err := os.Getwd()
	if err != nil {
		return store{}, err
	}
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return store{}, err
	}
	root := os.Getenv("AI_HUB_HOME")
	if root == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return store{}, err
		}
		root = filepath.Join(base, "ai-hub")
	}
	root, err = filepath.Abs(root)
	return store{root, dir}, err
}

func (s store) chatDir() string {
	key := sha256.Sum256([]byte(s.project))
	return filepath.Join(s.root, "history", hex.EncodeToString(key[:16]))
}

func writeJSON(path string, data any) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".save-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	err = json.NewEncoder(file).Encode(data)
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func (s store) save(cfg settings) error {
	return writeJSON(filepath.Join(s.root, "settings.json"), cfg)
}
func (s store) load() (settings, error) {
	var cfg settings
	b, err := os.ReadFile(filepath.Join(s.root, "settings.json"))
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	err = json.Unmarshal(b, &cfg)
	return cfg, err
}

func (s store) record(c *chat) error {
	if len(c.Turns) == 0 {
		return nil
	}
	// Keep a separate transcript if another terminal saved this chat since it was opened.
	if c.ID != "" {
		header, err := readSummary(filepath.Join(s.chatDir(), c.ID+".json"))
		if err != nil || header.ID != c.ID || !header.Updated.Equal(c.Updated) {
			c.ID = ""
		}
	}
	if c.ID == "" {
		c.ID = uniqueID()
	}
	c.Updated = time.Now()
	title := c.Turns[0].Question
	if title == "" {
		title = c.Turns[0].message()
	}
	head := summary{c.ID, short(title, 100), c.Updated, c.Active}
	return writeJSON(filepath.Join(s.chatDir(), c.ID+".json"), savedChat{head, *c})
}
func (s store) restore(id string) (chat, error) {
	if _, err := hex.DecodeString(id); err != nil || len(id) != 32 {
		return chat{}, errors.New("invalid chat ID")
	}
	b, err := os.ReadFile(filepath.Join(s.chatDir(), id+".json"))
	if err != nil {
		return chat{}, err
	}
	var saved savedChat
	if err = json.Unmarshal(b, &saved); err != nil {
		return chat{}, err
	}
	c := saved.Chat
	if c.Project != s.project || len(c.Turns) == 0 || c.ID != id {
		return chat{}, errors.New("invalid chat or wrong project")
	}
	if c.Threads == nil {
		c.Threads = map[string]thread{}
	}
	return c, nil
}

func (s store) deleteChat(c chat) error {
	current, err := s.restore(c.ID)
	if err != nil {
		return err
	}
	if !current.Updated.Equal(c.Updated) {
		return errors.New("chat changed")
	}
	return os.Remove(filepath.Join(s.chatDir(), c.ID+".json"))
}

func readSummary(path string) (summary, error) {
	f, err := os.Open(path)
	if err != nil {
		return summary{}, err
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return summary{}, errors.New("invalid chat")
	}
	if tok, err := dec.Token(); err != nil || tok != "Summary" {
		return summary{}, errors.New("missing summary")
	}
	var header summary
	err = dec.Decode(&header)
	return header, err
}
func (s store) history() ([]summary, error) {
	entries, err := os.ReadDir(s.chatDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var result []summary
	var skipped int
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		c, err := readSummary(filepath.Join(s.chatDir(), entry.Name()))
		if err != nil || c.ID+".json" != entry.Name() || len(c.ID) != 32 {
			skipped++
			continue
		}
		result = append(result, c)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Updated.After(result[j].Updated) })
	if skipped > 0 {
		return result, fmt.Errorf("skipped %d unreadable or invalid chats", skipped)
	}
	return result, nil
}

func (cfg settings) find(id string) (profile, bool) {
	for _, p := range cfg.Profiles {
		if p.ID == id {
			return p, true
		}
	}
	return profile{}, false
}
func (cfg settings) describe(t target) string {
	if t.Profile == "" {
		return "Choose /model or /add-account"
	}
	p, ok := cfg.find(t.Profile)
	if !ok {
		return "Missing account · " + t.Model
	}
	label := p.name() + " · " + t.Model
	if t.Effort != "" {
		label += "  " + t.Effort
	}
	return label
}
func (p profile) name() string {
	name := names[p.Agent]
	if p.Label != "" {
		name += " (" + p.Label + ")"
	}
	return name
}
func (cfg settings) profileList(agent string) []profile {
	var out []profile
	for _, p := range cfg.Profiles {
		if p.Agent == agent {
			out = append(out, p)
		}
	}
	return out
}
func (cfg settings) validate(p profile) error {
	if strings.TrimSpace(p.Label) == "" {
		return errors.New("enter an email or user ID")
	}
	for _, v := range cfg.profileList(p.Agent) {
		if p.ID == v.ID {
			continue
		}
		if strings.EqualFold(p.Label, v.Label) {
			return errors.New("that label is already in use")
		}
		if p.Home == v.Home {
			return fmt.Errorf("already linked as %s", v.name())
		}
		a, e1 := os.Stat(p.Home)
		b, e2 := os.Stat(v.Home)
		if e1 == nil && e2 == nil && os.SameFile(a, b) {
			return fmt.Errorf("already linked as %s", v.name())
		}
	}
	return nil
}
