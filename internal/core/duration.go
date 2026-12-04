package core

import (
	"strconv"
	"strings"
	"time"

	"github.com/yteraoka/wincappy/internal/l10n"
)

// ParseDuration accepts 90m, 1h30m, 45s, 1:30:00, and a plain number of minutes.
func ParseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	bad := Usage(l10n.T("Invalid duration: "+s+" (e.g. 90m, 1h30m, 45s)", "時間の指定が不正です: "+s+"（例: 90m、1h30m、45s）"))
	if s == "" {
		return 0, bad
	}
	if n, err := strconv.Atoi(s); err == nil {
		if n <= 0 {
			return 0, bad
		}
		return time.Duration(n) * time.Minute, nil
	}
	if strings.Contains(s, ":") {
		parts := strings.Split(s, ":")
		if len(parts) > 3 {
			return 0, bad
		}
		var total int
		for _, p := range parts {
			n, err := strconv.Atoi(p)
			if err != nil || n < 0 {
				return 0, bad
			}
			total = total*60 + n
		}
		if len(parts) == 2 {
			total *= 60 // H:MM
		}
		if total <= 0 {
			return 0, bad
		}
		return time.Duration(total) * time.Second, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, bad
	}
	return d, nil
}
