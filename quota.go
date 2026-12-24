package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"
)

var errUsageLimit = errors.New("provider usage limit")
var errDeliveryUncertain = errors.New("delivery could not be confirmed")
var errToolDeclined = errors.New("the tool action was declined")
var errSessionLost = errors.New("provider session could not be resumed")

type providerRPCError struct{ message string }

func (e providerRPCError) Error() string { return e.message }

func promptFailure(err error, canRetry bool) error {
	var rejected providerRPCError
	if errors.As(err, &rejected) {
		return usageError(err.Error(), canRetry)
	}
	return errDeliveryUncertain
}

func turnFailure(err error) string {
	switch {
	case errors.Is(err, errUsageLimit):
		return "The provider reported a usage limit. Use /usage to check the reported reset."
	case errors.Is(err, errModeUnavailable):
		return "The selected mode is unavailable. Choose Default with /mode or switch providers."
	case errors.Is(err, errDeliveryUncertain):
		return "Delivery could not be confirmed. Check the provider session or project before sending again."
	case errors.Is(err, errImageUnsupported):
		return "This session does not support image input. Switch models or use /detach."
	case errors.Is(err, errToolDeclined):
		return "The provider stopped because the tool action was declined."
	case errors.Is(err, errSessionLost):
		return "The provider session could not be resumed. Use /restart-thread to start a fresh session in this chat."
	default:
		return "The provider could not complete the turn. Check /doctor or choose another model."
	}
}

// Classify provider failures only. Response text never reaches this check.
func usageError(message string, canRetry bool) error {
	if canRetry {
		lower := strings.ToLower(message)
		for _, marker := range []string{
			"usage limit", "quota exceeded", "quota exhausted", "resource_exhausted",
			"insufficient_quota", "usage_limit_reached", "rate_limit_exceeded",
			"rate limit reached", "rate limit exceeded", "too many requests",
			"out of extra usage", "out of credits",
		} {
			if strings.Contains(lower, marker) {
				return fmt.Errorf("%w: %s", errUsageLimit, message)
			}
		}
	}
	return errors.New(message)
}

func (h *hub) mediumAlternatives(active target) []target {
	var sameAccount, otherAccounts []target
	for _, p := range h.profiles("") {
		for _, m := range h.models[p.ID] {
			if m.ID == "" || !slices.Contains(m.Efforts, "medium") {
				continue
			}
			if p.ID == active.Profile {
				if m.ID != active.Model {
					sameAccount = append(sameAccount, target{Profile: p.ID, Model: m.ID, Effort: "medium"})
				}
			} else {
				otherAccounts = append(otherAccounts, target{Profile: p.ID, Model: m.ID, Effort: "medium"})
			}
		}
	}
	return append(sameAccount, otherAccounts...)
}

type quotaWindow struct {
	label     string
	remaining float64
	reset     time.Time
	models    []string
}

type quotaSnapshot struct {
	profile string
	checked time.Time
	windows []quotaWindow
	stale   bool
}

func (h *hub) refreshUsage(p profile) {
	if h.quota.profile != p.ID {
		h.quota = quotaSnapshot{profile: p.ID}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	windows, err := p.readQuota(ctx, h.disk.project)
	if err != nil {
		h.quota.stale = true
		return
	}
	h.quota = quotaSnapshot{profile: p.ID, checked: time.Now(), windows: windows}
}

func (h *hub) showUsage() {
	p, ok := h.cfg.find(h.current.Active.Profile)
	if !ok {
		h.print("Choose a connected account with /model.\n")
		return
	}
	h.progress("Checking quota for " + p.name() + "…")
	h.refreshUsage(p)
	h.progress("")
	q := h.quota
	if len(q.windows) == 0 {
		h.print("Quota unavailable for %s.\n", clean(p.name()))
		return
	}
	status := "Checked"
	if q.stale {
		status = "Refresh failed · last checked"
	}
	h.print("\n%s · %s %s\n", clean(p.name()), status, q.checked.Format("2006-01-02 15:04 MST"))
	for _, window := range q.windows {
		reset := "reset unavailable"
		if !window.reset.IsZero() {
			reset = "resets " + window.reset.Local().Format("Jan 2 15:04 MST")
		}
		h.print("  %s · %.1f%% left · %s\n", clean(window.label), window.remaining, reset)
	}
}

func (q quotaSnapshot) indicator(active target) string {
	if q.profile != active.Profile || q.stale || time.Since(q.checked) > 5*time.Minute {
		return ""
	}
	remaining := math.Inf(1)
	for _, w := range q.windows {
		if slices.Contains(w.models, active.Model) || slices.Contains(w.models, "*") {
			if w.reset.IsZero() || time.Now().Before(w.reset) {
				remaining = min(remaining, w.remaining)
			}
		}
	}
	if math.IsInf(remaining, 1) {
		return ""
	}
	return fmt.Sprintf(" · quota %.0f%% left", remaining)
}

func (p profile) readQuota(ctx context.Context, project string) ([]quotaWindow, error) {
	switch p.Agent {
	case "codex":
		return p.codexQuota(ctx, project)
	case "agy":
		cmd, err := p.command(ctx, "usage", "--json")
		if err != nil {
			return nil, err
		}
		cmd.Dir = project
		out, err := cmd.Output()
		if err != nil {
			return nil, err
		}
		return agyQuota(out)
	default:
		return nil, nil
	}
}

type codexQuotaLimit struct {
	LimitName string
	Primary   *codexQuotaWindow
	Secondary *codexQuotaWindow
}

type codexQuotaWindow struct {
	UsedPercent        *float64
	WindowDurationMins int
	ResetsAt           int64
}

func (p profile) codexQuota(ctx context.Context, project string) ([]quotaWindow, error) {
	r, err := startAgentRPC(ctx, p, project, false, "app-server")
	if err != nil {
		return nil, err
	}
	defer r.close()
	if err = r.call("initialize", fields{"clientInfo": fields{"name": "ai_hub", "version": version}}, nil); err != nil {
		return nil, err
	}
	if err = r.enc.Encode(fields{"method": "initialized"}); err != nil {
		return nil, err
	}
	var result struct {
		RateLimits          codexQuotaLimit
		RateLimitsByLimitID map[string]codexQuotaLimit
	}
	if err = r.call("account/rateLimits/read", nil, &result); err != nil {
		return nil, err
	}
	limits := result.RateLimitsByLimitID
	var keys []string
	for key := range limits {
		keys = append(keys, key)
	}
	if len(keys) == 0 {
		keys, limits = []string{"codex"}, map[string]codexQuotaLimit{"codex": result.RateLimits}
	}
	sort.Strings(keys)
	var windows []quotaWindow
	for _, key := range keys {
		limit := limits[key]
		label := limit.LimitName
		if label == "" {
			label = key
		}
		var models []string
		if key == "codex" {
			label, models = "Codex shared", []string{"*"}
		}
		for _, w := range []*codexQuotaWindow{limit.Primary, limit.Secondary} {
			if w == nil || w.UsedPercent == nil || *w.UsedPercent < 0 || *w.UsedPercent > 100 {
				continue
			}
			row := quotaWindow{label: label, remaining: 100 - *w.UsedPercent, models: models}
			if w.WindowDurationMins > 0 {
				row.label += " · " + (time.Duration(w.WindowDurationMins) * time.Minute).String()
			}
			if w.ResetsAt > 0 {
				row.reset = time.Unix(w.ResetsAt, 0)
			}
			windows = append(windows, row)
		}
	}
	return windows, nil
}

func agyQuota(data []byte) ([]quotaWindow, error) {
	var result struct {
		Status  string
		Command struct {
			Name string
			Data struct {
				Groups []struct {
					ID, Name string
					ModelIDs []string `json:"model_ids"`
					Buckets  []struct {
						ID, Window string
						Remaining  *float64 `json:"remaining_fraction"`
						Reset      string   `json:"reset_time"`
					}
				}
			}
		}
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	if result.Status != "SUCCESS" || result.Command.Name != "usage" {
		return nil, errors.New("quota unavailable")
	}
	var windows []quotaWindow
	for _, group := range result.Command.Data.Groups {
		for _, b := range group.Buckets {
			if b.Remaining == nil || *b.Remaining < 0 || *b.Remaining > 1 {
				continue
			}
			label := group.Name
			if label == "" {
				label = b.ID
			}
			if b.Window != "" {
				label += " · " + b.Window
			}
			row := quotaWindow{label: label, remaining: *b.Remaining * 100, models: group.ModelIDs}
			if len(group.ModelIDs) != 1 {
				row.label += " (shared)"
			}
			if reset, err := time.Parse(time.RFC3339, b.Reset); err == nil && reset.Unix() > 0 {
				row.reset = reset
			}
			windows = append(windows, row)
		}
	}
	return windows, nil
}
