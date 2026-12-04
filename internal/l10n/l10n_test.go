package l10n

import "testing"

func TestDetect(t *testing.T) {
	env := map[string]string{"LANG": "ja_JP.UTF-8"}
	if detect(func(k string) string { return env[k] }) != JA {
		t.Fatal("LANG=ja should be Japanese")
	}
	env = map[string]string{"WINCAPPY_LANG": "en", "LANG": "ja_JP.UTF-8"}
	if detect(func(k string) string { return env[k] }) != EN {
		t.Fatal("WINCAPPY_LANG wins")
	}
	if ForDocument("ja-JP") != JA || ForDocument("en-US") != EN {
		t.Fatal("ForDocument")
	}
}
