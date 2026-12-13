package aws

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadProfilePrecedence(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config")
	creds := filepath.Join(dir, "credentials")
	if err := os.WriteFile(cfg, []byte("[profile file]\nregion = ap-northeast-1\n[profile env]\nregion = eu-west-1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(creds, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AWS_CONFIG_FILE", cfg)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", creds)
	t.Setenv("AWS_REGION", "")
	t.Setenv("AWS_DEFAULT_REGION", "")
	t.Setenv("AWS_DEFAULT_PROFILE", "")
	t.Setenv("AWS_PROFILE", "env")

	// The profile in the config file comes before AWS_PROFILE.
	s, err := Load(context.Background(), "file", "")
	if err != nil {
		t.Fatal(err)
	}
	if s.Profile != "file" || s.Region() != "ap-northeast-1" {
		t.Fatalf("profile %s, region %s", s.Profile, s.Region())
	}
	// Without it, AWS_PROFILE is used.
	s, err = Load(context.Background(), "", "")
	if err != nil {
		t.Fatal(err)
	}
	if s.Profile != "env" || s.Region() != "eu-west-1" {
		t.Fatalf("profile %s, region %s", s.Profile, s.Region())
	}
}
