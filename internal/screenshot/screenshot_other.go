//go:build !windows

package screenshot

import "regexp"

// Init does nothing outside Windows.
func Init() {}

// Windows is only available on Windows.
func Windows() []Window { return nil }

// Take is only available on Windows.
func Take(path string, pids map[int32]bool, patterns []*regexp.Regexp, previous uintptr) (Result, error) {
	return Result{}, ErrUnsupported
}
