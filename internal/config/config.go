// Package config reads config.toml. The layout is the same as cappy's
// ([profiles.<name>] with .google / .aws / .azure / .transcribe / .summary / .speakers / .screenshot).
package config

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/yteraoka/wincappy/internal/core"
	"github.com/yteraoka/wincappy/internal/l10n"
)

// Defaults.
const (
	DefaultLanguage       = "ja-JP"
	DefaultOutputDir      = "~/Recordings/wincappy"
	DefaultGeminiModel    = "gemini-3.5-transcribe"
	DefaultAzureModel     = "MAI-Transcribe-2.5"
	DefaultSummaryModel   = "gemini-4-hydrogen"
	DefaultBedrockModel   = "claude-opus-5-5"
	DefaultLocalBaseURL   = "http://localhost:11434/v1"
	DefaultClaudeFallback = "claude-opus-4-8"
)

// DefaultWindowTitles are the title patterns of meeting windows that screenshots prefer.
var DefaultWindowTitles = []string{
	"^Meet - |Google Meet",
	"Zoom Meeting|Zoom Webinar|Zoom ミーティング|Zoom ウェビナー|^Zoom$",
	"Microsoft Teams",
	"Webex",
	"Whereby|Jitsi Meet",
}

// Providers lists the transcription providers.
var Providers = []string{"google", "aws", "azure", "none"}

// Efforts lists the thinking efforts.
var Efforts = []string{"low", "medium", "high", "xhigh", "max"}

// Google is the Google Cloud account.
type Google struct {
	ProjectID         string
	Bucket            string
	DeleteRemoteAfter bool
}

// AWS is the AWS account (credentials come from ~/.aws).
type AWS struct {
	Set               bool
	Profile           string
	Region            string
	Bucket            string
	DeleteRemoteAfter bool
}

// Azure is the Azure Speech resource.
type Azure struct {
	Set      bool
	Endpoint string
	Region   string
}

// Transcribe is [transcribe].
type Transcribe struct {
	Provider string
	// Model as written (empty = the default of the service).
	Model            string
	Location         string
	ChunkMinutes     int
	Diarization      bool
	WordTimestamps   bool
	CustomVocabulary []string
	MaxSpeakers      int
	VocabularyName   string
	LanguageModel    string
	Style            string
}

// Summary is [summary].
type Summary struct {
	Provider         string // empty = same as transcribe.provider
	ProjectID        string
	Region           string
	Model            string
	FallbackModel    *string
	Effort           string
	MaxTokens        int
	Auto             bool
	InstructionsFile string
	Prompt           string
	BaseURL          string
}

// Speakers is [speakers].
type Speakers struct {
	Auto   bool
	Me     string
	Model  string
	Effort string
}

// Profile is one [profiles.<name>].
type Profile struct {
	Name         string
	Language     string
	OutputDir    string
	DiskWarnMB   int
	DiskStopMB   int
	Google       Google
	AWS          AWS
	Azure        Azure
	Transcribe   Transcribe
	Summary      Summary
	Speakers     Speakers
	WindowTitles []string
}

// NewProfile returns a profile with the defaults.
func NewProfile(name string) Profile {
	return Profile{
		Name: name, Language: DefaultLanguage, OutputDir: DefaultOutputDir, DiskWarnMB: 1024, DiskStopMB: 300,
		Google:       Google{DeleteRemoteAfter: true},
		AWS:          AWS{DeleteRemoteAfter: true},
		Transcribe:   Transcribe{Provider: "google", Diarization: true, WordTimestamps: true, MaxSpeakers: 0},
		Summary:      Summary{Region: "global", Model: DefaultSummaryModel, Effort: "high", MaxTokens: 32000, BaseURL: DefaultLocalBaseURL},
		Speakers:     Speakers{Auto: true, Effort: "low"},
		WindowTitles: append([]string(nil), DefaultWindowTitles...),
	}
}

// Service is the transcription service chosen by provider and model.
type Service string

const (
	ServiceGemini Service = "gemini"
	ServiceSpeech Service = "speech"
	ServiceAmazon Service = "amazon"
	ServiceAzure  Service = "azure"
	ServiceNone   Service = "none"
)

// DisplayName is the name shown to the user.
func (s Service) DisplayName() string {
	switch s {
	case ServiceGemini:
		return "Gemini"
	case ServiceSpeech:
		return "Speech-to-Text"
	case ServiceAmazon:
		return "Amazon Transcribe"
	case ServiceAzure:
		return "Azure MAI-Transcribe"
	}
	return "none"
}

// ServiceFor chooses the service: with google, gemini-* is Gemini and other models Speech-to-Text.
func ServiceFor(provider, model string) Service {
	switch provider {
	case "google":
		if model == "" || strings.HasPrefix(model, "gemini") {
			return ServiceGemini
		}
		return ServiceSpeech
	case "aws":
		return ServiceAmazon
	case "azure":
		return ServiceAzure
	}
	return ServiceNone
}

// Service is the transcription service of the profile.
func (p Profile) Service() Service { return ServiceFor(p.Transcribe.Provider, p.Transcribe.Model) }

// TranscribeModel is the model of the service (with defaults).
func (p Profile) TranscribeModel() string {
	if p.Transcribe.Model != "" {
		return p.Transcribe.Model
	}
	switch p.Service() {
	case ServiceGemini:
		return DefaultGeminiModel
	case ServiceAzure:
		return DefaultAzureModel
	case ServiceSpeech:
		return "chirp_3"
	}
	return ""
}

// GeminiLocation is the Vertex AI location for Gemini transcription.
func (p Profile) GeminiLocation() string {
	if p.Transcribe.Location != "" {
		return p.Transcribe.Location
	}
	return "global"
}

// ChunkMinutes for the service.
func (p Profile) ChunkMinutes(s Service) int {
	if p.Transcribe.ChunkMinutes > 0 {
		return p.Transcribe.ChunkMinutes
	}
	if s == ServiceAzure {
		return 30
	}
	return 14
}

// SummaryProvider is summary.provider, or the transcription provider (none for azure).
func (p Profile) SummaryProvider() string {
	if p.Summary.Provider != "" {
		return p.Summary.Provider
	}
	if p.Transcribe.Provider == "azure" {
		return "none"
	}
	return p.Transcribe.Provider
}

// SummaryProjectID is summary.project_id or google.project_id.
func (p Profile) SummaryProjectID() string {
	if p.Summary.ProjectID != "" {
		return p.Summary.ProjectID
	}
	return p.Google.ProjectID
}

// OutputDirectory expands the output directory.
func (p Profile) OutputDirectory() string { return core.ExpandHome(p.OutputDir) }

// EffectiveFallback is the model to retry with when the summary is refused.
func (s Summary) EffectiveFallback(model string) string {
	if model == s.Model && s.FallbackModel != nil {
		return *s.FallbackModel
	}
	if FamilyOf(model) == FamilyClaude {
		return DefaultClaudeFallback
	}
	return ""
}

// Config is the whole config file.
type Config struct {
	Profiles map[string]Profile
	Path     string
	Exists   bool
	Warnings []string
}

// DefaultPath is WINCAPPY_CONFIG, or %APPDATA%\wincappy\config.toml (~/.config/wincappy on other systems).
func DefaultPath() string {
	if v := os.Getenv("WINCAPPY_CONFIG"); v != "" {
		return core.ExpandHome(v)
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = core.ExpandHome("~/.config")
	}
	return filepath.Join(dir, "wincappy", "config.toml")
}

// PromptsDir is prompts/ next to the config file.
func PromptsDir() string { return filepath.Join(filepath.Dir(DefaultPath()), "prompts") }

// Load reads the config file (a missing file gives the defaults).
func Load(path string) (*Config, error) {
	if path == "" {
		path = DefaultPath()
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return &Config{Profiles: map[string]Profile{}, Path: path}, nil
	}
	if err != nil {
		return nil, core.Usage(l10n.T("Cannot read the config file: "+path+": "+err.Error(), "設定ファイルを読めません: "+path+": "+err.Error()))
	}
	c, err := Parse(string(data), path)
	if err != nil {
		return nil, err
	}
	for _, w := range c.Warnings {
		core.Log.Warn(w)
	}
	return c, nil
}

// Parse parses the config text.
func Parse(text, path string) (*Config, error) {
	var doc map[string]any
	if _, err := toml.Decode(text, &doc); err != nil {
		return nil, core.Usage(l10n.T("Invalid config file format: "+path+": "+err.Error(), "設定ファイルの書式が不正です: "+path+": "+err.Error()))
	}
	c := &Config{Profiles: map[string]Profile{}, Path: path, Exists: true}
	profiles, _ := doc["profiles"].(map[string]any)
	for name, v := range profiles {
		t, ok := v.(map[string]any)
		if !ok {
			return nil, core.Usage(l10n.T("profiles."+name+" must be a table", "profiles."+name+" はテーブルである必要があります"))
		}
		p, err := parseProfile(name, t, &c.Warnings)
		if err != nil {
			return nil, err
		}
		c.Profiles[name] = p
	}
	return c, nil
}

// Profile returns a profile; "default" without a config file gives the defaults.
func (c *Config) Profile(name string) (Profile, error) {
	if name == "" {
		name = "default"
	}
	if p, ok := c.Profiles[name]; ok {
		return p, nil
	}
	if name == "default" {
		return NewProfile("default"), nil
	}
	var names []string
	for n := range c.Profiles {
		names = append(names, n)
	}
	sort.Strings(names)
	e := core.Usage(l10n.T("Profile "+name+" is not in the config file: "+c.Path, "プロファイル "+name+" が設定ファイルにありません: "+c.Path))
	if len(names) > 0 {
		e.Hint = l10n.T("Available profiles: ", "利用可能なプロファイル: ") + strings.Join(names, ", ")
	}
	return Profile{}, e
}

type reader struct {
	t        map[string]any
	ctx      string
	warnings *[]string
	err      error
}

func (r *reader) fail(en, ja string) {
	if r.err == nil {
		r.err = core.Usage(l10n.T(en, ja))
	}
}

func (r *reader) str(key string, dst *string) bool {
	v, ok := r.t[key]
	if !ok {
		return false
	}
	s, ok := v.(string)
	if !ok {
		r.fail(r.ctx+"."+key+" must be a string", r.ctx+"."+key+" は文字列である必要があります")
		return false
	}
	*dst = s
	return true
}

func (r *reader) boolean(key string, dst *bool) {
	v, ok := r.t[key]
	if !ok {
		return
	}
	b, ok := v.(bool)
	if !ok {
		r.fail(r.ctx+"."+key+" must be true or false", r.ctx+"."+key+" は true / false である必要があります")
		return
	}
	*dst = b
}

func (r *reader) integer(key string, dst *int) bool {
	v, ok := r.t[key]
	if !ok {
		return false
	}
	n, ok := v.(int64)
	if !ok {
		r.fail(r.ctx+"."+key+" must be an integer", r.ctx+"."+key+" は整数である必要があります")
		return false
	}
	*dst = int(n)
	return true
}

func (r *reader) strings(key string, dst *[]string) bool {
	v, ok := r.t[key]
	if !ok {
		return false
	}
	list, ok := v.([]any)
	if !ok {
		r.fail(r.ctx+"."+key+" must be an array of strings", r.ctx+"."+key+" は文字列の配列である必要があります")
		return false
	}
	out := []string{}
	for _, x := range list {
		s, ok := x.(string)
		if !ok {
			r.fail(r.ctx+"."+key+" must be an array of strings", r.ctx+"."+key+" は文字列の配列である必要があります")
			return false
		}
		out = append(out, s)
	}
	*dst = out
	return true
}

func (r *reader) table(key string) (*reader, bool) {
	v, ok := r.t[key]
	if !ok {
		return nil, false
	}
	t, ok := v.(map[string]any)
	if !ok {
		r.fail(r.ctx+"."+key+" must be a table", r.ctx+"."+key+" はテーブルである必要があります")
		return nil, false
	}
	return &reader{t: t, ctx: r.ctx + "." + key, warnings: r.warnings}, true
}

func (r *reader) known(keys ...string) {
	set := map[string]bool{}
	for _, k := range keys {
		set[k] = true
	}
	var unknown []string
	for k := range r.t {
		if !set[k] {
			unknown = append(unknown, k)
		}
	}
	sort.Strings(unknown)
	for _, k := range unknown {
		*r.warnings = append(*r.warnings, l10n.T("Ignoring unknown setting "+r.ctx+"."+k, "設定 "+r.ctx+"."+k+" は不明なキーのため無視します"))
	}
}

func (r *reader) merge(sub *reader) {
	if sub != nil && sub.err != nil && r.err == nil {
		r.err = sub.err
	}
}

var templateNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// IsTemplateName reports whether s can be a template name in prompts/.
func IsTemplateName(s string) bool {
	return templateNameRe.MatchString(s) && !strings.HasSuffix(s, ".md")
}

// IsTemplatePath reports whether s is a path rather than a name.
func IsTemplatePath(s string) bool {
	return strings.ContainsAny(s, `/\`) || strings.HasPrefix(s, "~") || strings.HasSuffix(strings.ToLower(s), ".md")
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func parseProfile(name string, t map[string]any, warnings *[]string) (Profile, error) {
	p := NewProfile(name)
	r := &reader{t: t, ctx: "profiles." + name, warnings: warnings}
	r.str("language", &p.Language)
	r.str("output_dir", &p.OutputDir)
	r.integer("disk_warn_mb", &p.DiskWarnMB)
	r.integer("disk_stop_mb", &p.DiskStopMB)

	if g, ok := r.table("google"); ok {
		g.str("project_id", &p.Google.ProjectID)
		g.str("bucket", &p.Google.Bucket)
		g.boolean("delete_remote_after", &p.Google.DeleteRemoteAfter)
		g.known("project_id", "bucket", "delete_remote_after")
		r.merge(g)
	}
	if a, ok := r.table("aws"); ok {
		p.AWS.Set = true
		a.str("profile", &p.AWS.Profile)
		a.str("region", &p.AWS.Region)
		a.str("bucket", &p.AWS.Bucket)
		a.boolean("delete_remote_after", &p.AWS.DeleteRemoteAfter)
		a.known("profile", "region", "bucket", "delete_remote_after")
		r.merge(a)
	}
	if z, ok := r.table("azure"); ok {
		p.Azure.Set = true
		z.str("endpoint", &p.Azure.Endpoint)
		z.str("region", &p.Azure.Region)
		z.known("endpoint", "region")
		r.merge(z)
	}
	if tt, ok := r.table("transcribe"); ok {
		ctx := tt.ctx
		tt.str("provider", &p.Transcribe.Provider)
		if p.Transcribe.Provider == "local" {
			tt.fail(ctx+".provider = \"local\" is not available on Windows (google / aws / azure / none)",
				ctx+".provider = \"local\" は Windows では使えません（google / aws / azure / none）")
		} else if !contains(Providers, p.Transcribe.Provider) {
			tt.fail("Invalid "+ctx+".provider: "+p.Transcribe.Provider+" ("+strings.Join(Providers, " / ")+")",
				ctx+".provider が不正です: "+p.Transcribe.Provider+"（"+strings.Join(Providers, " / ")+"）")
		}
		tt.str("model", &p.Transcribe.Model)
		if p.Transcribe.Model != "" && p.Transcribe.Provider != "google" && p.Transcribe.Provider != "azure" {
			tt.fail(ctx+".model can be set only with provider = \"google\" or \"azure\"", ctx+".model は provider = \"google\" か \"azure\" のときだけ指定できます")
		}
		if tt.str("location", &p.Transcribe.Location) && p.Transcribe.Provider != "google" {
			tt.fail(ctx+".location can be set only with provider = \"google\"", ctx+".location は provider = \"google\" のときだけ指定できます")
		}
		if tt.integer("chunk_minutes", &p.Transcribe.ChunkMinutes) {
			switch p.Service() {
			case ServiceGemini:
				if p.Transcribe.ChunkMinutes < 1 || p.Transcribe.ChunkMinutes > 15 {
					tt.fail(ctx+".chunk_minutes must be between 1 and 15 for Gemini", "Gemini では "+ctx+".chunk_minutes は 1〜15 にしてください")
				}
			case ServiceAzure:
				if p.Transcribe.ChunkMinutes < 1 || p.Transcribe.ChunkMinutes > 120 {
					tt.fail(ctx+".chunk_minutes must be between 1 and 120 for Azure", "Azure では "+ctx+".chunk_minutes は 1〜120 にしてください")
				}
			}
		}
		tt.boolean("diarization", &p.Transcribe.Diarization)
		tt.boolean("word_timestamps", &p.Transcribe.WordTimestamps)
		if tt.integer("max_speakers", &p.Transcribe.MaxSpeakers) && p.Service() == ServiceAmazon &&
			(p.Transcribe.MaxSpeakers < 2 || p.Transcribe.MaxSpeakers > 30) {
			tt.fail(ctx+".max_speakers must be between 2 and 30 for Amazon Transcribe", "Amazon Transcribe では "+ctx+".max_speakers は 2〜30 にしてください")
		}
		if tt.strings("custom_vocabulary", &p.Transcribe.CustomVocabulary) && len(p.Transcribe.CustomVocabulary) > 1000 {
			tt.fail(ctx+".custom_vocabulary can have up to 1000 entries", ctx+".custom_vocabulary は 1000 語までです")
		}
		if tt.str("transcribe_style", &p.Transcribe.Style) && p.Transcribe.Style != "verbatim" && p.Transcribe.Style != "clean" {
			tt.fail("Invalid "+ctx+".transcribe_style: "+p.Transcribe.Style+" (verbatim / clean)", ctx+".transcribe_style が不正です: "+p.Transcribe.Style+"（verbatim / clean）")
		}
		tt.str("vocabulary_name", &p.Transcribe.VocabularyName)
		tt.str("language_model_name", &p.Transcribe.LanguageModel)
		tt.known("provider", "model", "location", "chunk_minutes", "live_model", "diarization", "word_timestamps",
			"min_speakers", "max_speakers", "custom_vocabulary", "vocabulary_name", "language_model_name", "transcribe_style")
		r.merge(tt)
	}
	sm, ok := r.table("summary")
	if !ok {
		sm = &reader{t: map[string]any{}, ctx: r.ctx + ".summary", warnings: warnings}
	}
	{
		ctx := sm.ctx
		sm.str("provider", &p.Summary.Provider)
		sm.str("project_id", &p.Summary.ProjectID)
		sm.str("region", &p.Summary.Region)
		hasModel := sm.str("model", &p.Summary.Model)
		var fb string
		if sm.str("fallback_model", &fb) {
			p.Summary.FallbackModel = &fb
		}
		sm.str("effort", &p.Summary.Effort)
		sm.integer("max_tokens", &p.Summary.MaxTokens)
		sm.boolean("auto", &p.Summary.Auto)
		sm.str("instructions_file", &p.Summary.InstructionsFile)
		sm.str("prompt", &p.Summary.Prompt)
		if sm.str("base_url", &p.Summary.BaseURL) {
			u, err := url.Parse(p.Summary.BaseURL)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				sm.fail("Invalid "+ctx+".base_url: "+p.Summary.BaseURL+" (e.g. http://localhost:11434/v1)", ctx+".base_url が不正です: "+p.Summary.BaseURL+"（例: http://localhost:11434/v1）")
			}
		}
		if v := p.Summary.Prompt; v != "" && !IsTemplatePath(v) && !IsTemplateName(v) {
			sm.fail("Invalid "+ctx+".prompt: "+v+" (a template name in prompts/ such as \"minutes\", or a path to a .md file)",
				ctx+".prompt が不正です: "+v+"（prompts/ のテンプレート名（\"minutes\" など）、または .md ファイルのパス）")
		}
		if v := p.Summary.Provider; v != "" && !contains([]string{"google", "aws", "local", "none"}, v) {
			sm.fail("Invalid "+ctx+".provider: "+v+" (google / aws / local / none)", ctx+".provider が不正です: "+v+"（google / aws / local / none）")
		}
		fallback := ""
		if p.Summary.FallbackModel != nil {
			fallback = *p.Summary.FallbackModel
		}
		switch p.SummaryProvider() {
		case "local":
			if !hasModel {
				p.Summary.Model = ""
			}
		case "aws":
			if !hasModel {
				p.Summary.Model = DefaultBedrockModel
			}
			for _, kv := range [][2]string{{"model", p.Summary.Model}, {"fallback_model", fallback}} {
				if FamilyOf(kv[1]) == FamilyGemini {
					sm.fail("Invalid "+ctx+"."+kv[0]+": "+kv[1]+" (Gemini models are not available on Bedrock)", ctx+"."+kv[0]+" が不正です: "+kv[1]+"（Bedrock では Gemini は使えません）")
				}
			}
		default:
			for _, kv := range [][2]string{{"model", p.Summary.Model}, {"fallback_model", fallback}} {
				if strings.Contains(kv[1], "anthropic.") || FamilyOf(kv[1]) == FamilyBedrockChat {
					sm.fail("Invalid "+ctx+"."+kv[0]+": "+kv[1]+" (Bedrock model IDs can be used only with provider = \"aws\")", ctx+"."+kv[0]+" が不正です: "+kv[1]+"（Bedrock のモデル ID は provider = \"aws\" のときだけ使えます）")
				}
			}
		}
		if !contains(Efforts, p.Summary.Effort) {
			sm.fail("Invalid "+ctx+".effort: "+p.Summary.Effort+" (low / medium / high / xhigh / max)", ctx+".effort が不正です: "+p.Summary.Effort+"（low / medium / high / xhigh / max）")
		}
		if p.SummaryProvider() != "local" {
			for _, kv := range [][2]string{{"model", p.Summary.Model}, {"fallback_model", fallback}} {
				if kv[1] != "" && FamilyOf(kv[1]) == FamilyNone {
					sm.fail("Invalid "+ctx+"."+kv[0]+": "+kv[1]+" (a model ID starting with claude- or gemini-; on Bedrock, an ID such as moonshotai.kimi-k3.1 is also allowed)",
						ctx+"."+kv[0]+" が不正です: "+kv[1]+"（claude- または gemini- で始まるモデル ID。Bedrock なら moonshotai.kimi-k3.1 のような ID も可）")
				}
			}
		}
		if p.Summary.MaxTokens < 1024 {
			sm.fail(ctx+".max_tokens must be 1024 or more", ctx+".max_tokens は 1024 以上にしてください")
		}
		sm.known("provider", "project_id", "region", "model", "fallback_model", "effort", "max_tokens", "auto", "instructions_file", "prompt", "base_url")
		r.merge(sm)
	}
	if sp, ok := r.table("speakers"); ok {
		ctx := sp.ctx
		sp.boolean("auto", &p.Speakers.Auto)
		if sp.str("me", &p.Speakers.Me) {
			p.Speakers.Me = strings.TrimSpace(p.Speakers.Me)
		}
		if sp.str("model", &p.Speakers.Model) && p.Speakers.Model != "" && p.SummaryProvider() != "local" && FamilyOf(p.Speakers.Model) == FamilyNone {
			sp.fail("Invalid "+ctx+".model: "+p.Speakers.Model, ctx+".model が不正です: "+p.Speakers.Model)
		}
		if sp.str("effort", &p.Speakers.Effort) && !contains(Efforts, p.Speakers.Effort) {
			sp.fail("Invalid "+ctx+".effort: "+p.Speakers.Effort+" (low / medium / high / xhigh / max)", ctx+".effort が不正です: "+p.Speakers.Effort+"（low / medium / high / xhigh / max）")
		}
		sp.known("auto", "me", "model", "effort")
		r.merge(sp)
	}
	if st, ok := r.table("screenshot"); ok {
		if st.strings("window_titles", &p.WindowTitles) {
			for _, pat := range p.WindowTitles {
				if _, err := regexp.Compile("(?i)" + pat); err != nil {
					st.fail(fmt.Sprintf("%s.window_titles: invalid regular expression %q: %v", st.ctx, pat, err),
						fmt.Sprintf("%s.window_titles: 正規表現が不正です %q: %v", st.ctx, pat, err))
				}
			}
		}
		st.known("window_titles")
		r.merge(st)
	}
	r.known("language", "output_dir", "disk_warn_mb", "disk_stop_mb", "google", "aws", "azure", "transcribe", "summary", "speakers", "screenshot")
	if r.err != nil {
		return p, r.err
	}
	return p, nil
}
