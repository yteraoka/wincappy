package main

import (
	"os"

	"golang.org/x/sys/windows"
)

// windowsBuild returns the Windows version (major, build).
func windowsBuild() (uint32, uint32, bool) {
	v := windows.RtlGetVersion()
	return v.MajorVersion, v.BuildNumber, true
}

// enableVirtualTerminal turns on escape sequences in the console (older conhost has them off) and returns
// the function that restores the mode.
func enableVirtualTerminal() func() {
	h := windows.Handle(os.Stdout.Fd())
	var mode uint32
	if err := windows.GetConsoleMode(h, &mode); err != nil {
		return func() {}
	}
	if err := windows.SetConsoleMode(h, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING|windows.ENABLE_PROCESSED_OUTPUT); err != nil {
		return func() {}
	}
	return func() { _ = windows.SetConsoleMode(h, mode) }
}
