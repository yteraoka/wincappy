package config

import (
	"os"
	"testing"
)

func TestExampleConfig(t *testing.T) {
	data, err := os.ReadFile("../../config.example.toml")
	if err != nil {
		t.Fatal(err)
	}
	c, err := Parse(string(data), "config.example.toml")
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Warnings) > 0 {
		t.Fatal(c.Warnings)
	}
	for name := range c.Profiles {
		if _, err := c.Profile(name); err != nil {
			t.Fatal(err)
		}
	}
	if len(c.Profiles) != 5 {
		t.Fatal(len(c.Profiles))
	}
}
