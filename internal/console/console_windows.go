//go:build windows

// Package console: the Windows exe is built as a GUI program (no console window pops up for the
// desktop app). When it is started from a terminal (serve, version, help), output goes back there.
package console

import (
	"log"
	"os"
	"syscall"
)

// Attach tells whether what is printed can be seen somewhere.
func Attach() bool {
	if _, err := os.Stdout.Stat(); err == nil {
		return true // output already goes somewhere (a pipe or a file)
	}
	const attachParentProcess = ^uintptr(0)
	r, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("AttachConsole").Call(attachParentProcess)
	if r == 0 {
		return false // started from Explorer: no console
	}
	if f, err := os.OpenFile("CONOUT$", os.O_RDWR, 0); err == nil {
		os.Stdout, os.Stderr = f, f
		log.SetOutput(f)
		return true
	}
	return false
}
