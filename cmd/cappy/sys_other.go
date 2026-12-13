//go:build !windows

package main

func windowsBuild() (uint32, uint32, bool) { return 0, 0, false }

func enableVirtualTerminal() func() { return func() {} }
