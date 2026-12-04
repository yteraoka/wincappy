package core

import (
	"fmt"
	"time"
)

// ISO8601 formats a time like cappy (UTC with seconds).
func ISO8601(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }

// ParseISO8601 parses RFC 3339 times, with or without fractional seconds.
func ParseISO8601(s string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// HMS formats milliseconds as HH:MM:SS.
func HMS(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	s := ms / 1000
	return fmt.Sprintf("%02d:%02d:%02d", s/3600, s/60%60, s%60)
}

// SRT formats milliseconds as HH:MM:SS,mmm.
func SRT(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	return fmt.Sprintf("%s,%03d", HMS(ms), ms%1000)
}

// Elapsed formats a duration as M:SS or H:MM:SS.
func Elapsed(d time.Duration) string {
	s := int64(d / time.Second)
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// LocalTime formats a time as "2006-01-02 15:04" in the local time zone.
func LocalTime(t time.Time, loc *time.Location) string {
	if loc == nil {
		loc = time.Local
	}
	return t.In(loc).Format("2006-01-02 15:04")
}
