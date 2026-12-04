package main

import (
	"path/filepath"
	"testing"

	"github.com/yteraoka/wincappy/internal/config"
)

func TestSettings(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x", "tray.json")
	s := LoadSettings(p)
	if !s.Mic || !s.Transcribe || s.Profile != "default" {
		t.Fatalf("%+v", s)
	}
	s.LastApp = "Zoom.exe"
	s.Mic = false
	if err := s.Save(p); err != nil {
		t.Fatal(err)
	}
	if got := LoadSettings(p); got.LastApp != "Zoom.exe" || got.Mic {
		t.Fatalf("%+v", got)
	}
	c, err := config.Parse(starterConfig, "x")
	if err != nil || len(c.Warnings) > 0 {
		t.Fatal(err, c.Warnings)
	}
	c.Profiles["b"], c.Profiles["a"] = config.Profile{}, config.Profile{}
	if n := profileNames(c); len(n) != 3 || n[0] != "default" || n[1] != "a" {
		t.Fatal(n)
	}
}
