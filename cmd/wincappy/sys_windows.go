package main

import (
	"golang.org/x/sys/windows"
)

func freeBytes(dir string) (uint64, bool) {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, false
	}
	var free, total, totalFree uint64
	if windows.GetDiskFreeSpaceEx(p, &free, &total, &totalFree) != nil {
		return 0, false
	}
	return free, true
}

// windowsBuild returns the Windows version (major, build).
func windowsBuild() (uint32, uint32, bool) {
	v := windows.RtlGetVersion()
	return v.MajorVersion, v.BuildNumber, true
}
