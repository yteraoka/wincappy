package configedit

import (
	"reflect"
	"strings"
	"time"

	"github.com/yteraoka/wincappy/internal/config"
	"github.com/yteraoka/wincappy/internal/core"
	"github.com/yteraoka/wincappy/internal/l10n"
)

// Key is a setting that `cappy config edit` changes (relative to [profiles.<name>]).
type Key int

// The order is the order of writing (so that [profiles.<name>] comes first in a new profile).
const (
	Language Key = iota
	OutputDir
	GoogleProject
	GoogleBucket
	AWSProfile
	AWSRegion
	AWSBucket
	AzureEndpoint
	TranscribeProvider
	TranscribeModel
	TranscribeLocation
	SummaryProvider
	SummaryModel
	SummaryRegion
	SummaryBaseURL
	SummaryAuto
	keyCount
)

// AllKeys lists the keys in writing order.
func AllKeys() []Key {
	out := make([]Key, keyCount)
	for i := range out {
		out[i] = Key(i)
	}
	return out
}

// Section is the section of the key below [profiles.<name>].
func (k Key) Section() []string {
	switch k {
	case GoogleProject, GoogleBucket:
		return []string{"google"}
	case AWSProfile, AWSRegion, AWSBucket:
		return []string{"aws"}
	case AzureEndpoint:
		return []string{"azure"}
	case TranscribeProvider, TranscribeModel, TranscribeLocation:
		return []string{"transcribe"}
	case SummaryProvider, SummaryModel, SummaryRegion, SummaryBaseURL, SummaryAuto:
		return []string{"summary"}
	}
	return nil
}

// Name is the key name in its section.
func (k Key) Name() string {
	switch k {
	case Language:
		return "language"
	case OutputDir:
		return "output_dir"
	case GoogleProject:
		return "project_id"
	case GoogleBucket, AWSBucket:
		return "bucket"
	case AWSProfile:
		return "profile"
	case AWSRegion, SummaryRegion:
		return "region"
	case AzureEndpoint:
		return "endpoint"
	case TranscribeProvider, SummaryProvider:
		return "provider"
	case TranscribeModel, SummaryModel:
		return "model"
	case TranscribeLocation:
		return "location"
	case SummaryBaseURL:
		return "base_url"
	case SummaryAuto:
		return "auto"
	}
	return ""
}

// Path is the dotted name below the profile (transcribe.model).
func (k Key) Path() string {
	return strings.Join(append(append([]string{}, k.Section()...), k.Name()), ".")
}

// Draft is one profile being edited. It holds only the keys written in the file; missing keys use the defaults.
type Draft struct {
	Name     string
	Values   map[Key]any
	Original map[Key]any
	IsNew    bool
}

// NewDraft reads the keys from the decoded [profiles.<name>] table (nil for a new profile).
func NewDraft(name string, table map[string]any) *Draft {
	d := &Draft{Name: name, Values: map[Key]any{}, Original: map[Key]any{}, IsNew: table == nil}
	if table != nil {
		for _, k := range AllKeys() {
			if v := Lookup(table, k.Section(), k.Name()); v != nil {
				d.Values[k] = v
				d.Original[k] = v
			}
		}
	}
	return d
}

// NewProfileDraft is a new profile with the suggested defaults.
func NewProfileDraft(name string, env *Environment) *Draft {
	d := NewDraft(name, nil)
	lang := "en-US"
	if l10n.Current() == l10n.JA {
		lang = "ja-JP"
	}
	d.Set(Language, lang)
	d.Set(OutputDir, config.DefaultOutputDir)
	d.Set(TranscribeProvider, "google")
	d.Set(TranscribeModel, config.DefaultGeminiModel)
	d.Set(TranscribeLocation, "global")
	if env != nil && env.GcloudProject != "" {
		d.Set(GoogleProject, env.GcloudProject)
	}
	d.Values[SummaryAuto] = true
	return d
}

// Get returns a string value ("" when not set).
func (d *Draft) Get(k Key) string {
	s, _ := d.Values[k].(string)
	return s
}

// Display shows any value.
func (d *Draft) Display(k Key) (string, bool) {
	v, ok := d.Values[k]
	if !ok {
		return "", false
	}
	if s, ok := v.(string); ok {
		return s, true
	}
	return Render(v), true
}

// Bool returns a bool value and whether it is set.
func (d *Draft) Bool(k Key) (bool, bool) {
	b, ok := d.Values[k].(bool)
	return b, ok
}

// Set sets a string value ("" removes it).
func (d *Draft) Set(k Key, v string) {
	if v == "" {
		delete(d.Values, k)
		return
	}
	d.Values[k] = v
}

// SetBool sets a bool value.
func (d *Draft) SetBool(k Key, v bool) { d.Values[k] = v }

// Changed lists the keys that differ from the file.
func (d *Draft) Changed() []Key {
	var out []Key
	for _, k := range AllKeys() {
		if !reflect.DeepEqual(d.Values[k], d.Original[k]) {
			out = append(out, k)
		}
	}
	return out
}

// Modified reports unsaved changes.
func (d *Draft) Modified() bool { return d.IsNew || len(d.Changed()) > 0 }

// Provider is transcribe.provider (google when not set).
func (d *Draft) Provider() string {
	if p := d.Get(TranscribeProvider); p != "" {
		return p
	}
	return "google"
}

// Service is the transcription service.
func (d *Draft) Service() config.Service {
	return config.ServiceFor(d.Provider(), d.Get(TranscribeModel))
}

// SummaryProviderName is summary.provider, or the transcription provider (none for azure).
func (d *Draft) SummaryProviderName() string {
	if p := d.Get(SummaryProvider); p != "" {
		return p
	}
	if d.Provider() == "azure" {
		return "none"
	}
	return d.Provider()
}

// UsesGoogle reports whether the profile uses Google Cloud.
func (d *Draft) UsesGoogle() bool {
	return d.Provider() == "google" || (d.Provider() != "none" && d.SummaryProviderName() == "google")
}

// UsesAWS reports whether the profile uses AWS.
func (d *Draft) UsesAWS() bool {
	return d.Provider() == "aws" || (d.Provider() != "none" && d.SummaryProviderName() == "aws")
}

// ChangeProvider switches the transcription provider: the settings of the old one are removed and the
// defaults of the new one are set.
func (d *Draft) ChangeProvider(p string) {
	if p == d.Provider() {
		return
	}
	d.Set(TranscribeProvider, p)
	d.Set(TranscribeModel, "")
	d.Set(TranscribeLocation, "")
	if p == "google" {
		d.Set(TranscribeModel, config.DefaultGeminiModel)
		d.Set(TranscribeLocation, "global")
	}
	// When summary.provider is not written, the summary moves too; its model is for the old cloud.
	if d.Get(SummaryProvider) == "" {
		d.clearSummaryModel()
	}
}

// ChangeTranscribeModel sets transcribe.model ("" = the default of the service).
func (d *Draft) ChangeTranscribeModel(m string) { d.Set(TranscribeModel, m) }

// ChangeSummaryProvider sets summary.provider ("" = same as the transcription).
func (d *Draft) ChangeSummaryProvider(p string) {
	before := d.SummaryProviderName()
	d.Set(SummaryProvider, p)
	if d.SummaryProviderName() == before {
		return
	}
	d.clearSummaryModel()
	if d.SummaryProviderName() == "none" {
		delete(d.Values, SummaryAuto)
	}
}

func (d *Draft) clearSummaryModel() {
	delete(d.Values, SummaryModel)
	delete(d.Values, SummaryRegion)
	delete(d.Values, SummaryBaseURL)
}

// Apply writes the changed keys into the config text ("" for a new file). The result is read back to check
// that every key has the intended value and that the profile loads.
func (d *Draft) Apply(existing, path string) (string, error) {
	base := existing
	if strings.TrimSpace(base) == "" {
		base = NewFileHeader(time.Now())
	}
	f := NewFile(base)
	sec := []string{"profiles", d.Name}
	changed := d.Changed()
	for _, k := range changed {
		v := ""
		if x, ok := d.Values[k]; ok {
			v = Render(x)
		}
		f.Set(append(append([]string{}, sec...), k.Section()...), k.Name(), v)
	}
	if d.IsNew && len(d.Values) == 0 {
		f.Set(sec, "language", Quote(config.DefaultLanguage))
	}
	text := f.Text()
	doc, err := Decode(text)
	if err != nil {
		return "", core.Usage(l10n.T("Cannot update the config file: "+err.Error(), "設定ファイルを更新できません: "+err.Error()))
	}
	var mismatched []string
	for _, k := range changed {
		got := Lookup(doc, append(append([]string{}, sec...), k.Section()...), k.Name())
		if !reflect.DeepEqual(got, d.Values[k]) {
			mismatched = append(mismatched, "profiles."+d.Name+"."+k.Path())
		}
	}
	if len(mismatched) > 0 {
		list := strings.Join(mismatched, ", ")
		return "", core.Usage(l10n.T("Cannot update "+list+" automatically (written as a dotted key or an inline table?)",
			list+" を自動では書き換えられません（ドット区切りのキーやインラインテーブルで書いていませんか）"),
			l10n.T("Edit the config file by hand, or write it as a [section]", "設定ファイルを直接編集するか、[節] の形で書いてください"))
	}
	c, err := config.Parse(text, path)
	if err != nil {
		return "", err
	}
	if _, err := c.Profile(d.Name); err != nil {
		return "", err
	}
	return text, nil
}

// Profile is the profile made from the draft alone (for listing models); ok is false when it does not load.
func (d *Draft) Profile() (config.Profile, bool) {
	f := NewFile("")
	for _, k := range AllKeys() {
		if v, ok := d.Values[k]; ok {
			f.Set(append([]string{"profiles", d.Name}, k.Section()...), k.Name(), Render(v))
		}
	}
	c, err := config.Parse(f.Text(), "")
	if err != nil {
		return config.Profile{}, false
	}
	p, err := c.Profile(d.Name)
	return p, err == nil
}
