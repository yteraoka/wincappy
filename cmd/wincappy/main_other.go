//go:build !windows

package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "wincappy is the Windows tray app; use the cappy CLI on other systems")
	os.Exit(1)
}
