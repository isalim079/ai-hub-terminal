//go:build !windows

package main

import (
	"os"
	"os/exec"
	"strings"
	"syscall"
	"unsafe"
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
	if _, err = stty("-echo", "-icanon", "-isig", "-icrnl", "min", "1", "time", "0"); err != nil {
		stty(before)
		return nil
	}
	return func() { stty(before) }
}

func termSize() (int, int) {
	var size [4]uint16
	_, _, err := syscall.Syscall(syscall.SYS_IOCTL, os.Stdout.Fd(), syscall.TIOCGWINSZ, uintptr(unsafe.Pointer(&size)))
	if err != 0 || size[0] == 0 || size[1] == 0 {
		return 80, 24
	}
	return int(size[1]), int(size[0])
}
func replySignals() func() {
	set := func(arg string) { cmd := exec.Command("stty", arg); cmd.Stdin = os.Stdin; _ = cmd.Run() }
	set("isig")
	return func() { set("-isig") }
}
