package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

var errUsageLimit = errors.New("provider usage limit")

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
