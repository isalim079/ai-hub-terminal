package main

import (
	"os"
	"syscall"
	"unsafe"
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

func termSize() (int, int, float64) {
	var info struct {
		Size, Cursor [2]int16
		Attributes   uint16
		Window       [4]int16
		Maximum      [2]int16
	}
	ok, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetConsoleScreenBufferInfo").Call(os.Stdout.Fd(), uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return 80, 24, 0.5
	}
	return int(info.Window[2]-info.Window[0]) + 1, int(info.Window[3]-info.Window[1]) + 1, 0.5
}
func replySignals() func() {
	fd := syscall.Handle(os.Stdin.Fd())
	var mode uint32
	if syscall.GetConsoleMode(fd, &mode) != nil {
		return func() {}
	}
	set := syscall.NewLazyDLL("kernel32.dll").NewProc("SetConsoleMode")
	set.Call(uintptr(fd), uintptr(mode|1))
	return func() { set.Call(uintptr(fd), uintptr(mode)) }
}
