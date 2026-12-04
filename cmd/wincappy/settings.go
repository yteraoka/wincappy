// Command wincappy is the tray app: it records meetings from the notification area, then
// transcribes and summarizes them in the background. The CLI is cappy.
package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"

	"github.com/yteraoka/wincappy/internal/config"
	"github.com/yteraoka/wincappy/internal/core"
)

// Settings are the tray's own choices, kept in tray.json next to config.toml.
type Settings struct {
	Profile     string `json:"profile"`
	Mic         bool   `json:"mic"`
	StartMuted  bool   `json:"start_muted"`
	Transcribe  bool   `json:"transcribe"`
	Summarize   bool   `json:"summarize"`
	LastApp     string `json:"last_app,omitempty"`
	LastSession string `json:"last_session,omitempty"`
}

// DefaultSettings: record the mic, transcribe and summarize.
func DefaultSettings() Settings {
	return Settings{Profile: "default", Mic: true, Transcribe: true, Summarize: true}
}

func settingsPath() string { return filepath.Join(filepath.Dir(config.DefaultPath()), "tray.json") }

// LoadSettings reads tray.json (defaults when missing or broken).
func LoadSettings(path string) Settings {
	s := DefaultSettings()
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &s)
	}
	if s.Profile == "" {
		s.Profile = "default"
	}
	return s
}

// Save writes tray.json.
func (s Settings) Save(path string) error {
	data, _ := json.MarshalIndent(s, "", "  ")
	if err := core.CreatePrivateDir(filepath.Dir(path)); err != nil {
		return err
	}
	return core.WriteFileAtomic(path, data)
}

// profileNames lists the profiles of the config file ("default" first).
func profileNames(c *config.Config) []string {
	names := []string{"default"}
	var rest []string
	for n := range c.Profiles {
		if n != "default" {
			rest = append(rest, n)
		}
	}
	sort.Strings(rest)
	return append(names, rest...)
}

// starterConfig is written by "Edit config file" when there is none yet.
const starterConfig = `# wincappy / cappy config. Every setting is listed in config.example.toml.
# You can also create this file interactively with: cappy init

[profiles.default]
language = "ja-JP"
output_dir = "~/Recordings/wincappy"

[profiles.default.transcribe]
provider = "none"   # google / aws / azure / none (record only)

# [profiles.default.google]
# project_id = "my-project"
# bucket = "my-wincappy-bucket"
`
