// Package core holds the pieces shared by every command: errors with exit codes, time formats,
// file helpers, the console and the log.
package core

import (
	"errors"
	"fmt"
)

// Exit codes (same as cappy).
const (
	ExitOK            = 0
	ExitUsage         = 1
	ExitPermission    = 2
	ExitTargetMissing = 3
	ExitIO            = 4
	ExitService       = 5
)

// Error is an error shown to the user, with an exit code and an optional hint.
type Error struct {
	Code    int
	Message string
	Hint    string
	Err     error
}

func (e *Error) Error() string {
	if e.Err != nil && e.Message == "" {
		return e.Err.Error()
	}
	return e.Message
}

func (e *Error) Unwrap() error { return e.Err }

// Usage is an invalid argument or config.
func Usage(msg string, hint ...string) *Error { return newErr(ExitUsage, msg, hint) }

// Permission is a missing permission.
func Permission(msg string, hint ...string) *Error { return newErr(ExitPermission, msg, hint) }

// TargetMissing means the process to record was not found.
func TargetMissing(msg string, hint ...string) *Error { return newErr(ExitTargetMissing, msg, hint) }

// IO is an I/O error while recording.
func IO(msg string, hint ...string) *Error { return newErr(ExitIO, msg, hint) }

// Service is an error of a transcription or summary service.
func Service(msg string, hint ...string) *Error { return newErr(ExitService, msg, hint) }

func newErr(code int, msg string, hint []string) *Error {
	e := &Error{Code: code, Message: msg}
	if len(hint) > 0 {
		e.Hint = hint[0]
	}
	return e
}

// WithHint returns a copy with the hint set.
func (e *Error) WithHint(h string) *Error {
	c := *e
	c.Hint = h
	return &c
}

// ExitCode returns the exit code for any error.
func ExitCode(err error) int {
	if err == nil {
		return ExitOK
	}
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ExitService
}

// Errorf is fmt.Errorf.
func Errorf(format string, a ...any) error { return fmt.Errorf(format, a...) }
