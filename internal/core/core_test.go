package core

import (
	"testing"
	"time"
)

func TestHMS(t *testing.T) {
	if HMS(3723000) != "01:02:03" || SRT(1500) != "00:00:01,500" {
		t.Fatal(HMS(3723000), SRT(1500))
	}
}

func TestParseDuration(t *testing.T) {
	cases := map[string]time.Duration{"90m": 90 * time.Minute, "1h30m": 90 * time.Minute, "45s": 45 * time.Second, "30": 30 * time.Minute, "1:30": 90 * time.Minute}
	for in, want := range cases {
		got, err := ParseDuration(in)
		if err != nil || got != want {
			t.Errorf("%s: %v %v", in, got, err)
		}
	}
	if _, err := ParseDuration("abc"); err == nil {
		t.Error("abc should fail")
	}
}

func TestDisplayWidth(t *testing.T) {
	if displayWidth("aあ") != 3 {
		t.Fatal(displayWidth("aあ"))
	}
}
