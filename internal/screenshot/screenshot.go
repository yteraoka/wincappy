// Package screenshot captures the recording target's window as a PNG.
package screenshot

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Dir is the directory of the screenshots in a session.
const Dir = "screenshots"

// Window is a top-level window, front-most first.
type Window struct {
	Handle uintptr
	PID    int32
	Title  string
}

// Result of a screenshot.
type Result struct {
	Window Window
	// Fallback is set when no window title matched a meeting pattern.
	Fallback bool
	// Screen is set when the whole screen was captured (--system).
	Screen bool
}

// ErrNoWindow means the target has no window that can be captured.
var ErrNoWindow = errors.New("the recording target has no window on screen (minimized windows cannot be captured)")

// ErrUnsupported is returned on platforms other than Windows.
var ErrUnsupported = errors.New("screenshots are only available on Windows")

// FileName is "001_00-12-34.png".
func FileName(seq int, atMs int64) string {
	s := atMs / 1000
	return fmt.Sprintf("%03d_%02d-%02d-%02d.png", seq, s/3600, s/60%60, s%60)
}

// Compile compiles the title patterns (case-insensitive).
func Compile(patterns []string) ([]*regexp.Regexp, error) {
	var out []*regexp.Regexp
	for _, p := range patterns {
		if strings.TrimSpace(p) == "" {
			continue
		}
		re, err := regexp.Compile("(?i)" + p)
		if err != nil {
			return nil, fmt.Errorf("invalid window title pattern %q: %w", p, err)
		}
		out = append(out, re)
	}
	return out, nil
}

// Choose picks the window: the one chosen before (while still open), the front-most whose title
// matches a pattern, otherwise the front-most one.
func Choose(windows []Window, pids map[int32]bool, patterns []*regexp.Regexp, previous uintptr) (Window, bool, error) {
	var cands []Window
	for _, w := range windows {
		if pids[w.PID] {
			cands = append(cands, w)
		}
	}
	if len(cands) == 0 {
		return Window{}, false, ErrNoWindow
	}
	for _, w := range cands {
		if previous != 0 && w.Handle == previous {
			return w, false, nil
		}
	}
	for _, w := range cands {
		for _, re := range patterns {
			if re.MatchString(w.Title) {
				return w, false, nil
			}
		}
	}
	return cands[0], len(patterns) > 0, nil
}
