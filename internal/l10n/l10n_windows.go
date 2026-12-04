package l10n

import "golang.org/x/sys/windows"

func init() {
	systemLanguage = func() string {
		langs, err := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME)
		if err != nil || len(langs) == 0 {
			return ""
		}
		return langs[0]
	}
}
