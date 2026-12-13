package configedit

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/yteraoka/wincappy/internal/l10n"
)

// Checks of the entered values: the problem, or "" when the value is fine.

var (
	profileNameRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	languageRe    = regexp.MustCompile(`^[a-z]{2,3}(-[A-Za-z0-9]{2,8})*$`)
	locationRe    = regexp.MustCompile(`^[a-z0-9-]+$`)
	awsRegionRe   = regexp.MustCompile(`^[a-z]{2}(-[a-z]+)+-[0-9]+$`)
	bucketRe      = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,61}[a-z0-9]$`)
)

// CheckProfileName checks a profile name.
func CheckProfileName(s string) string {
	if !profileNameRe.MatchString(s) {
		return l10n.T("Use letters, digits, - and _ only", "英数字と - _ だけを使ってください")
	}
	return ""
}

// CheckLanguage checks a language code.
func CheckLanguage(s string) string {
	if !languageRe.MatchString(s) {
		return l10n.T("Enter a language code such as ja-JP or en-US", "ja-JP や en-US のような言語コードを入力してください")
	}
	return ""
}

// CheckURL checks an http(s) URL.
func CheckURL(s string) string {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return l10n.T("Enter a URL such as http://localhost:11434/v1", "http://localhost:11434/v1 のような URL を入力してください")
	}
	return ""
}

// CheckLocation checks a location or region (lowercase letters, digits and -).
func CheckLocation(s string) string {
	if !locationRe.MatchString(s) {
		return l10n.T("Use lowercase letters, digits and - only", "小文字の英数字と - だけを使ってください")
	}
	return ""
}

// CheckAWSRegion checks a Region name.
func CheckAWSRegion(s string) string {
	if !awsRegionRe.MatchString(s) {
		return l10n.T("Enter a Region name such as ap-northeast-1", "ap-northeast-1 のようなリージョン名を入力してください")
	}
	return ""
}

// CheckAzureEndpoint checks the Azure Speech endpoint.
func CheckAzureEndpoint(s string) string {
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return l10n.T("Enter a URL such as https://<resource>.cognitiveservices.azure.com", "https://<リソース名>.cognitiveservices.azure.com のような URL を入力してください")
	}
	return ""
}

// CheckBucket checks a bucket name.
func CheckBucket(s string) string {
	if !bucketRe.MatchString(s) {
		return l10n.T("Enter a bucket name (3-63 lowercase letters, digits, ., - or _)", "バケット名を入力してください（小文字の英数字と . - _ で 3〜63 文字）")
	}
	return ""
}

// CheckProjectID checks a Google Cloud project ID.
func CheckProjectID(s string) string {
	if s == "" || strings.ContainsAny(s, " \t") {
		return l10n.T("Enter the project ID", "プロジェクト ID を入力してください")
	}
	return ""
}

// StripScheme removes gs:// or s3:// and trailing slashes.
func StripScheme(s, scheme string) string {
	if strings.HasPrefix(strings.ToLower(s), scheme) {
		s = s[len(scheme):]
	}
	return strings.TrimRight(s, "/")
}
