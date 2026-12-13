package core

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	"golang.org/x/term"
)

// Console prints messages and a status line that is overwritten in place.
type console struct {
	mu        sync.Mutex
	out       io.Writer
	statusLen int
	tty       bool
	// Raw is true while the terminal is in raw mode (lines need \r\n).
	raw bool
}

var Console = &console{out: os.Stderr, tty: term.IsTerminal(int(os.Stderr.Fd()))}

// SetRaw tells the console that the terminal is in raw mode.
func (c *console) SetRaw(raw bool) {
	c.mu.Lock()
	c.raw = raw
	c.mu.Unlock()
}

func (c *console) clearLocked() {
	if c.statusLen > 0 && c.tty {
		fmt.Fprint(c.out, "\r"+strings.Repeat(" ", c.statusLen)+"\r")
	}
	c.statusLen = 0
}

// Println prints a line, above the status line.
func (c *console) Println(a ...any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.clearLocked()
	s := fmt.Sprintln(a...)
	if c.raw {
		s = strings.ReplaceAll(strings.TrimSuffix(s, "\n"), "\n", "\r\n") + "\r\n"
	}
	fmt.Fprint(c.out, s)
}

// Printf prints a formatted line.
func (c *console) Printf(format string, a ...any) {
	c.Println(strings.TrimSuffix(fmt.Sprintf(format, a...), "\n"))
}

// Status replaces the status line (only on a terminal).
func (c *console) Status(s string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.tty {
		return
	}
	c.clearLocked()
	w := displayWidth(s)
	fmt.Fprint(c.out, "\r"+s)
	c.statusLen = w
}

// ClearStatus removes the status line.
func (c *console) ClearStatus() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.clearLocked()
}

// displayWidth counts East Asian wide characters as 2 columns.
func displayWidth(s string) int {
	n := 0
	for _, r := range s {
		switch {
		case r < 0x1100:
			n++
		case r >= 0x1100 && r <= 0x115F, r >= 0x2E80 && r <= 0xA4CF, r >= 0xAC00 && r <= 0xD7A3,
			r >= 0xF900 && r <= 0xFAFF, r >= 0xFE30 && r <= 0xFE4F, r >= 0xFF00 && r <= 0xFF60,
			r >= 0xFFE0 && r <= 0xFFE6, r >= 0x1F300 && r <= 0x1FAFF, r >= 0x20000:
			n += 2
		default:
			n++
		}
	}
	return n
}

// DisplayWidth is the number of terminal columns of s (East Asian wide characters count 2).
func DisplayWidth(s string) int { return displayWidth(s) }
