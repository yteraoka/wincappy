// Package l10n chooses between English and Japanese messages.
//
// Strings are written side by side in the code as T("English", "日本語"), as in cappy.
// The UI language comes from WINCAPPY_LANG, then CAPPY_LANG, LC_ALL, LC_MESSAGES and LANG,
// and on Windows the user's UI language. English is the default.
package l10n

import (
	"os"
	"strings"
	"sync"
)

// Lang is a UI or document language.
type Lang int

const (
	EN Lang = iota
	JA
)

var (
	once    sync.Once
	current Lang
)

// systemLanguage is set by the Windows build to read the user's UI language.
var systemLanguage func() string

// Current returns the UI language.
func Current() Lang {
	once.Do(func() { current = detect(os.Getenv) })
	return current
}

// SetCurrent overrides the UI language (tests).
func SetCurrent(l Lang) {
	once.Do(func() {})
	current = l
}

func detect(getenv func(string) string) Lang {
	for _, k := range []string{"WINCAPPY_LANG", "CAPPY_LANG", "LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := getenv(k); v != "" {
			return parse(v)
		}
	}
	if systemLanguage != nil {
		if v := systemLanguage(); v != "" {
			return parse(v)
		}
	}
	return EN
}

func parse(v string) Lang {
	if strings.HasPrefix(strings.ToLower(v), "ja") {
		return JA
	}
	return EN
}

// ForDocument returns the language of output files (transcript.md, summary.md) for a meeting language code.
func ForDocument(code string) Lang { return parse(code) }

// T returns the message in the UI language.
func T(en, ja string) string { return Current().T(en, ja) }

// T returns the message in this language.
func (l Lang) T(en, ja string) string {
	if l == JA {
		return ja
	}
	return en
}
