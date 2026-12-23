package main

import (
	"os"
	"syscall"
)

func beginMenu() func() {
	in, out := syscall.Handle(os.Stdin.Fd()), syscall.Handle(os.Stdout.Fd())
	var im, om uint32
	if syscall.GetConsoleMode(in, &im) != nil || syscall.GetConsoleMode(out, &om) != nil {
		return nil
	}
	proc := syscall.NewLazyDLL("kernel32.dll").NewProc("SetConsoleMode")
	set := func(h syscall.Handle, m uint32) bool {
		ok, _, _ := proc.Call(uintptr(h), uintptr(m))
		return ok != 0
	}
	const virtualInput = 0x200
	const virtualOutput = 0x4
	const processedLineEcho = 0x7
	if !set(out, om|virtualOutput) {
		return nil
	}
	if !set(in, (im&^processedLineEcho)|virtualInput) {
		set(out, om)
		return nil
	}
	return func() { set(in, im); set(out, om) }
}
