//go:build !windows

package main

import (
	"os"
	"os/exec"
	"runtime"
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
	return func() {
		_, _ = stty(before)
		if runtime.GOOS == "darwin" {
			if restored, err := stty("-g"); err == nil && restored != before {
				// Darwin marks unread input PENDIN when canonical mode is restored.
				// Discard that input so it cannot spill into the shell or child CLI.
				const darwinTIOCFLUSH = 0x80047410
				readDirection := int32(1)
				_, _, _ = syscall.Syscall(syscall.SYS_IOCTL, os.Stdin.Fd(), darwinTIOCFLUSH, uintptr(unsafe.Pointer(&readDirection)))
			}
		}
	}
}

func termSize() (int, int, float64) {
	var size [4]uint16
	_, _, err := syscall.Syscall(syscall.SYS_IOCTL, os.Stdout.Fd(), syscall.TIOCGWINSZ, uintptr(unsafe.Pointer(&size)))
	if err != 0 || size[0] == 0 || size[1] == 0 {
		return 80, 24, 0.5
	}
	aspect := 0.5
	if size[2] > 0 && size[3] > 0 {
		aspect = (float64(size[2]) / float64(size[1])) / (float64(size[3]) / float64(size[0]))
	}
	return int(size[1]), int(size[0]), aspect
}
func replySignals() func() {
	set := func(arg string) { cmd := exec.Command("stty", arg); cmd.Stdin = os.Stdin; _ = cmd.Run() }
	set("isig")
	return func() { set("-isig") }
}
