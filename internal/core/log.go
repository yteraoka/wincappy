package core

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Log writes events, times and errors (never meeting content) to the session's wincappy.log.
type logger struct {
	mu   sync.Mutex
	file *os.File
	// Verbose also prints info messages to the console.
	Verbose bool
}

// Log is the process-wide logger.
var Log = &logger{}

// LogFileName is the log file in a session directory.
const LogFileName = "wincappy.log"

// Attach starts appending to the log file of a session directory.
func (l *logger) Attach(dir string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		_ = l.file.Close()
		l.file = nil
	}
	f, err := os.OpenFile(filepath.Join(dir, LogFileName), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err == nil {
		l.file = f
	}
}

// Close stops writing to the log file.
func (l *logger) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		_ = l.file.Close()
		l.file = nil
	}
}

func (l *logger) write(level, msg string) {
	l.mu.Lock()
	f := l.file
	if f != nil {
		fmt.Fprintf(f, "%s %s %s\n", time.Now().Format("2006-01-02T15:04:05.000-07:00"), level, msg)
	}
	l.mu.Unlock()
}

// Info logs an event.
func (l *logger) Info(msg string) {
	l.write("INFO", msg)
	if l.Verbose {
		Console.Println(msg)
	}
}

// Warn logs a warning and shows it.
func (l *logger) Warn(msg string) {
	l.write("WARN", msg)
	Console.Println("⚠️  " + msg)
}

// Error logs an error.
func (l *logger) Error(msg string) { l.write("ERROR", msg) }
