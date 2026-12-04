package main

import (
	"golang.org/x/sys/windows"
)

// windowsBuild returns the Windows version (major, build).
func windowsBuild() (uint32, uint32, bool) {
	v := windows.RtlGetVersion()
	return v.MajorVersion, v.BuildNumber, true
}
