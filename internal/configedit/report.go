package configedit

import (
	"sort"
	"strings"

	"github.com/yteraoka/wincappy/internal/cloud/google"
	"github.com/yteraoka/wincappy/internal/config"
	"github.com/yteraoka/wincappy/internal/core"
	"github.com/yteraoka/wincappy/internal/l10n"
)

// Entry is one line of `cappy config show` (key = value  # note).
type Entry struct {
	Key string
	// Value is written as TOML ("" when not set).
	Value string
	// Note says where the value came from ("" = the config file).
	Note string
}

// ReportHeader describes the config file and the environment.
func ReportHeader(c *config.Config, env *Environment, getenv func(string) string) []string {
	var lines []string
	state := ""
	if !c.Exists {
		state = l10n.T(" (not found)", "（ありません）")
	}
	from := ""
	if getenv("WINCAPPY_CONFIG") != "" {
		from = " (WINCAPPY_CONFIG)"
	}
	lines = append(lines, "# "+l10n.T("Config file: "+c.Path+state, "設定ファイル: "+c.Path+state)+from)
	g := "# gcloud: " + env.GcloudConfigDir
	if env.GcloudConfigFromEnvironment {
		g += " (CLOUDSDK_CONFIG)"
	}
	if a, ok := env.ActiveGcloudConfiguration(); ok {
		g += l10n.T(", configuration "+a.Name, "、構成 "+a.Name)
	}
	lines = append(lines, g)
	adc, adcFrom := google.ADCFile()
	adcState := ""
	if !core.Exists(adc) {
		adcState = l10n.T(" (not found)", "（ありません）")
	}
	if adcFrom != "" {
		adcState += " (" + adcFrom + ")"
	}
	lines = append(lines, "# "+l10n.T("Google ADC: "+adc+adcState, "Google の ADC: "+adc+adcState))
	aws := []string{"# AWS: " + env.AWSConfigPath}
	if env.AWSProfileFromEnvironment != "" {
		aws = append(aws, env.AWSProfileVariable+"="+env.AWSProfileFromEnvironment)
	}
	if env.AWSRegionFromEnvironment != "" {
		aws = append(aws, "AWS_REGION="+env.AWSRegionFromEnvironment)
	}
	lines = append(lines, strings.Join(aws, "  "))
	return lines
}

// Entries lists the settings of a profile. table is [profiles.<name>] of the file (nil when it is not there);
// it tells the values written in the file from the defaults.
func Entries(p config.Profile, table map[string]any, env *Environment) []Entry {
	d := NewDraft(p.Name, table)
	defaultNote := l10n.T("default", "既定値")
	var out []Entry
	covered := map[string]bool{}
	add := func(k Key, value, note string) {
		covered[k.Path()] = true
		e := Entry{Key: k.Path(), Value: value}
		if _, set := d.Values[k]; !set {
			switch {
			case note != "":
				e.Note = note
			case value == "":
				e.Note = l10n.T("not set", "未設定")
			default:
				e.Note = defaultNote
			}
		}
		out = append(out, e)
	}
	q := func(s string) string {
		if s == "" {
			return ""
		}
		return Quote(s)
	}

	add(Language, q(p.Language), "")
	add(OutputDir, q(p.OutputDir), "")
	add(TranscribeProvider, q(p.Transcribe.Provider), "")
	switch p.Service() {
	case config.ServiceGemini:
		add(TranscribeModel, q(p.TranscribeModel()), "")
		add(TranscribeLocation, q(p.GeminiLocation()), "")
	case config.ServiceSpeech:
		add(TranscribeModel, q(p.TranscribeModel()), "")
	case config.ServiceAzure:
		add(TranscribeModel, q(p.TranscribeModel()), "")
	}
	sum := p.SummaryProvider()
	if p.Transcribe.Provider == "none" {
		sum = "none"
	}
	if p.Transcribe.Provider != "none" {
		note := ""
		if _, ok := d.Values[SummaryProvider]; !ok {
			note = l10n.T("same as transcription", "文字起こしと同じ")
		}
		add(SummaryProvider, q(sum), note)
		if sum != "none" {
			add(SummaryModel, q(p.Summary.Model), "")
			if sum == "local" {
				add(SummaryBaseURL, q(p.Summary.BaseURL), "")
			} else {
				add(SummaryRegion, q(p.Summary.Region), "")
			}
			add(SummaryAuto, Render(p.Summary.Auto), "")
		}
	}
	if p.Transcribe.Provider == "google" || sum == "google" {
		add(GoogleProject, q(p.Google.ProjectID), "")
		if p.Transcribe.Provider == "google" {
			add(GoogleBucket, q(p.Google.Bucket), "")
		}
	}
	if p.Transcribe.Provider == "aws" || sum == "aws" {
		name, from := env.EffectiveAWSProfile(p.AWS.Profile)
		switch from {
		case "":
			add(AWSProfile, q(name), "")
		case "AWS_PROFILE":
			note := "AWS_PROFILE"
			if p.AWS.Profile != "" && p.AWS.Profile != name {
				note = l10n.T("AWS_PROFILE (overrides "+Quote(p.AWS.Profile)+" in the file)", "AWS_PROFILE（ファイルの "+Quote(p.AWS.Profile)+" より優先）")
			}
			covered[AWSProfile.Path()] = true
			out = append(out, Entry{Key: AWSProfile.Path(), Value: q(name), Note: note})
		case "default":
			add(AWSProfile, q(name), l10n.T("default profile", "default プロファイル"))
		default:
			add(AWSProfile, q(name), from)
		}
		switch {
		case p.AWS.Region != "":
			add(AWSRegion, q(p.AWS.Region), "")
		case env.AWSRegionFromEnvironment != "":
			add(AWSRegion, q(env.AWSRegionFromEnvironment), "AWS_REGION")
		case env.AWSRegionOfProfile(p.AWS.Profile) != "":
			add(AWSRegion, q(env.AWSRegionOfProfile(p.AWS.Profile)), l10n.T("region of the AWS profile", "AWS プロファイルの region"))
		default:
			add(AWSRegion, "", "")
		}
		if p.Transcribe.Provider == "aws" {
			add(AWSBucket, q(p.AWS.Bucket), "")
		}
	}
	if p.Transcribe.Provider == "azure" {
		add(AzureEndpoint, q(p.Azure.Endpoint), "")
	}
	// Other keys written in the file are shown as they are.
	for _, kv := range flatten(table, "") {
		if !covered[kv.key] {
			out = append(out, Entry{Key: kv.key, Value: Render(kv.value)})
		}
	}
	return out
}

type keyValue struct {
	key   string
	value any
}

func flatten(t map[string]any, prefix string) []keyValue {
	keys := make([]string, 0, len(t))
	for k := range t {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []keyValue
	for _, k := range keys {
		name := QuoteKey(k)
		if prefix != "" {
			name = prefix + "." + name
		}
		if sub, ok := t[k].(map[string]any); ok {
			out = append(out, flatten(sub, name)...)
		} else {
			out = append(out, keyValue{name, t[k]})
		}
	}
	return out
}

// RenderProfile shows one profile.
func RenderProfile(p config.Profile, table map[string]any, env *Environment) string {
	entries := Entries(p, table, env)
	width := 0
	for _, e := range entries {
		width = max(width, len(e.Key)+3+core.DisplayWidth(e.Value))
	}
	head := "[profiles." + QuoteKey(p.Name) + "]"
	if table == nil {
		head += l10n.T("  # not in the config file (defaults)", "  # 設定ファイルにない（既定値）")
	}
	lines := []string{head}
	for _, e := range entries {
		text := "# " + e.Key + " ="
		if e.Value != "" {
			text = e.Key + " = " + e.Value
		}
		if e.Note != "" {
			text += strings.Repeat(" ", max(1, width-core.DisplayWidth(text)+2)) + "# " + e.Note
		}
		lines = append(lines, text)
	}
	return strings.Join(lines, "\n")
}

// ProfileNames lists the profiles in the decoded file: default first, then by name.
func ProfileNames(doc map[string]any) []string {
	profiles, _ := doc["profiles"].(map[string]any)
	names := make([]string, 0, len(profiles))
	for n := range profiles {
		names = append(names, n)
	}
	SortProfileNames(names)
	return names
}

// SortProfileNames puts default first, then the others by name.
func SortProfileNames(names []string) {
	sort.Slice(names, func(i, j int) bool {
		if (names[i] == "default") != (names[j] == "default") {
			return names[i] == "default"
		}
		return names[i] < names[j]
	})
}

// ProfileTable is [profiles.<name>] of the decoded file (nil when missing).
func ProfileTable(doc map[string]any, name string) map[string]any {
	profiles, _ := doc["profiles"].(map[string]any)
	t, _ := profiles[name].(map[string]any)
	return t
}
