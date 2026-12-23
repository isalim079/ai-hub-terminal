//go:build !windows

package main

import (
	"os"
	"os/exec"
	"strings"
)

func beginMenu() func() {
	stty := func(args ...string) (string, error) {
		cmd := exec.Command("stty", args...)
		cmd.Stdin = os.Stdin
		out, err := cmd.Output()
		return strings.TrimSpace(string(out)), err
	}
	before, err := stty("-g")
	if err != nil {
		return nil
	}
	if _, err = stty("-echo", "-icanon", "-isig", "min", "1", "time", "0"); err != nil {
		stty(before)
		return nil
	}
	return func() { stty(before) }
}
