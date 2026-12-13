package configedit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yteraoka/wincappy/internal/config"
	"github.com/yteraoka/wincappy/internal/l10n"
)

const sample = `# my config
[profiles.default]
language = "ja-JP" # meeting language

[profiles.default.transcribe]
provider = "google"
diarization = false

# the work profile
[profiles.work]
language = "en-US"
`

func TestFileSetReplaceInsertRemove(t *testing.T) {
	f := NewFile(sample)
	f.Set([]string{"profiles", "default"}, "language", Quote("en-US"))
	f.Set([]string{"profiles", "default", "transcribe"}, "model", Quote("gemini-x"))
	f.Set([]string{"profiles", "default", "google"}, "project_id", Quote("p1"))
	f.Set([]string{"profiles", "default", "transcribe"}, "diarization", "")
	got := f.Text()
	want := `# my config
[profiles.default]
language = "en-US" # meeting language

[profiles.default.transcribe]
provider = "google"
model = "gemini-x"

[profiles.default.google]
project_id = "p1"

# the work profile
[profiles.work]
language = "en-US"
`
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	// Removing the last key removes the section.
	f.Set([]string{"profiles", "default", "google"}, "project_id", "")
	if strings.Contains(f.Text(), "[profiles.default.google]") {
		t.Fatalf("empty section left:\n%s", f.Text())
	}
}

func TestTrailingCommentAndQuotes(t *testing.T) {
	if c := trailingComment(`a = "x # not" # yes`); c != " # yes" {
		t.Fatalf("comment = %q", c)
	}
	if Quote("a\"b\\c") != `"a\"b\\c"` {
		t.Fatal(Quote("a\"b\\c"))
	}
	if QuoteKey("a.b") != `"a.b"` || QuoteKey("ok_1") != "ok_1" {
		t.Fatal("QuoteKey")
	}
	if p, ok := HeaderPath(`[profiles."my.p".aws] # c`); !ok || strings.Join(p, "|") != "profiles|my.p|aws" {
		t.Fatalf("%v %v", p, ok)
	}
}

func TestRemoveProfileKeepsNextComment(t *testing.T) {
	got := RemoveProfile("default", sample)
	if strings.Contains(got, "ja-JP") || !strings.Contains(got, "# the work profile") || !strings.Contains(got, "# my config") {
		t.Fatalf("got:\n%s", got)
	}
}

func TestDraftApplyWritesOnlyChanges(t *testing.T) {
	doc, _ := Decode(sample)
	d := NewDraft("default", ProfileTable(doc, "default"))
	if d.Modified() {
		t.Fatal("not modified yet")
	}
	d.ChangeProvider("aws")
	d.Set(AWSProfile, "dev")
	d.Set(AWSBucket, "my-bucket")
	text, err := d.Apply(sample, "x.toml")
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.Parse(text, "x.toml")
	if err != nil {
		t.Fatal(err)
	}
	p := c.Profiles["default"]
	if p.Transcribe.Provider != "aws" || p.AWS.Profile != "dev" || p.AWS.Bucket != "my-bucket" || p.Transcribe.Diarization {
		t.Fatalf("%+v", p)
	}
	if !strings.Contains(text, "diarization = false") || !strings.Contains(text, "# meeting language") {
		t.Fatalf("lost settings:\n%s", text)
	}
}

func TestDraftApplyRejectsDottedKeys(t *testing.T) {
	text := "[profiles.default]\ntranscribe.provider = \"google\"\n"
	doc, _ := Decode(text)
	d := NewDraft("default", ProfileTable(doc, "default"))
	d.ChangeProvider("aws")
	if _, err := d.Apply(text, "x.toml"); err == nil {
		t.Fatal("expected an error for a dotted key")
	}
}

func TestNewFileGetsHeader(t *testing.T) {
	d := NewProfileDraft("default", &Environment{GcloudProject: "proj"})
	d.Set(GoogleBucket, "bkt")
	text, err := d.Apply("", "x.toml")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(text, "# wincappy config") || !strings.Contains(text, `project_id = "proj"`) || !strings.Contains(text, "auto = true") {
		t.Fatalf("text:\n%s", text)
	}
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDetectEnvironment(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	gc := filepath.Join(dir, "gcloud")
	write(t, filepath.Join(gc, "configurations", "config_default"), "[core]\nproject = p-default\n")
	write(t, filepath.Join(gc, "configurations", "config_work"), "[core]\nproject = p-work\naccount = a@b\n")
	write(t, filepath.Join(gc, "active_config"), "work\n")
	write(t, filepath.Join(home, ".aws", "config"), "[default]\nregion = ap-northeast-1\n[profile dev]\nsso_session = s\nregion = us-west-2\n[sso-session s]\nsso_start_url = x\n")
	write(t, filepath.Join(home, ".aws", "credentials"), "[ci]\naws_access_key_id = x\n")
	vars := map[string]string{"CLOUDSDK_CONFIG": gc, "AWS_PROFILE": "dev"}
	env := Detect(func(k string) string { return vars[k] }, home, "windows")
	if !env.GcloudConfigFromEnvironment || env.GcloudConfigDir != gc || env.GcloudProject != "p-work" {
		t.Fatalf("gcloud: %+v", env)
	}
	if len(env.AWSProfiles) != 3 || env.AWSProfiles[0].Name != "ci" || !env.AWSProfiles[2].UsesSSO {
		t.Fatalf("aws: %+v", env.AWSProfiles)
	}
	// aws.profile comes before AWS_PROFILE; AWS_PROFILE is used when it is not set.
	if name, from := env.EffectiveAWSProfile("default"); name != "default" || from != "" {
		t.Fatal(name, from)
	}
	if name, from := env.EffectiveAWSProfile(""); name != "dev" || from != "AWS_PROFILE" {
		t.Fatal(name, from)
	}
	if env.ImplicitAWSRegion("") != "us-west-2" {
		t.Fatal(env.ImplicitAWSRegion(""))
	}
	// Without CLOUDSDK_CONFIG, %APPDATA%\gcloud on Windows.
	env = Detect(func(k string) string { return map[string]string{"APPDATA": filepath.Join(dir, "appdata")}[k] }, home, "windows")
	if env.GcloudConfigDir != filepath.Join(dir, "appdata", "gcloud") || env.GcloudConfigFromEnvironment {
		t.Fatal(env.GcloudConfigDir)
	}
	vars = map[string]string{"AWS_DEFAULT_PROFILE": "ci", "CLOUDSDK_CORE_PROJECT": "env-p"}
	env = Detect(func(k string) string { return vars[k] }, home, "linux")
	if name, from := env.EffectiveAWSProfile("dev"); name != "dev" || from != "" {
		t.Fatal(name, from)
	}
	if name, from := env.EffectiveAWSProfile(""); name != "ci" || from != "AWS_DEFAULT_PROFILE" {
		t.Fatal(name, from)
	}
	if env.GcloudProject != "env-p" || env.GcloudProjectVariable != "CLOUDSDK_CORE_PROJECT" {
		t.Fatal(env.GcloudProject)
	}
}

func TestParseInput(t *testing.T) {
	keys, rest := ParseInput([]byte("a\x1b[A\x1b[1;5B\r\n\x7f\x03日\x1b"), false)
	kinds := []InputKind{InChar, InUp, InDown, InEnter, InBackspace, InInterrupt, InChar}
	if len(keys) != len(kinds) || string(rest) != "\x1b" {
		t.Fatalf("%v %q", keys, rest)
	}
	for i, k := range kinds {
		if keys[i].Kind != k {
			t.Fatalf("%d: %v", i, keys[i])
		}
	}
	if keys[6].Rune != '日' {
		t.Fatal(keys[6])
	}
	keys, rest = ParseInput(rest, true)
	if len(keys) != 1 || keys[0].Kind != InEscape || rest != nil {
		t.Fatal(keys, rest)
	}
}

func TestFitAndCut(t *testing.T) {
	if Fit("日本語", 5) != "日本…" {
		t.Fatalf("%q", Fit("日本語", 5))
	}
	if Fit("ab", 4) != "ab  " {
		t.Fatal(Fit("ab", 4))
	}
	if Cut("a日本", 2, 5) != " 本" {
		t.Fatalf("%q", Cut("a日本", 2, 5))
	}
}

func screenText(e *Editor) string {
	lines, _, _ := e.Render(100, 40)
	var out []string
	for _, l := range lines {
		out = append(out, strings.TrimRight(l.Text(), " "))
	}
	return strings.Join(out, "\n")
}

func keys(e *Editor, ins ...Input) Action {
	var a Action
	for _, in := range ins {
		a = e.Handle(in)
	}
	return a
}

func typeText(e *Editor, s string) {
	for _, r := range s {
		e.Handle(Char(r))
	}
}

func moveTo(t *testing.T, e *Editor, f Key) {
	t.Helper()
	e.Handle(Input{Kind: InHome})
	for i := 0; i < 50; i++ {
		if r, ok := e.currentRow(); ok && r.Kind == RowField && r.Field == f {
			return
		}
		e.Handle(Input{Kind: InDown})
	}
	t.Fatalf("no field %s:\n%s", f.Path(), screenText(e))
}

func TestEditorNewFileFlow(t *testing.T) {
	l10n.SetCurrent(l10n.EN)
	env := &Environment{AWSProfiles: []AWSConfigProfile{{Name: "dev", Region: "us-west-2", UsesSSO: true}}}
	e := NewEditor("", "config.toml", env, "")
	if e.Draft() == nil || e.Draft().Name != "default" {
		t.Fatal("a new default profile is opened")
	}
	// Choose AWS.
	moveTo(t, e, TranscribeProvider)
	e.Handle(Input{Kind: InEnter})
	typeText(e, "aws")
	e.Handle(Input{Kind: InEnter})
	if e.Draft().Provider() != "aws" {
		t.Fatalf("provider = %s\n%s", e.Draft().Provider(), screenText(e))
	}
	// The AWS profile from ~/.aws.
	moveTo(t, e, AWSProfile)
	e.Handle(Input{Kind: InEnter})
	if !strings.Contains(screenText(e), "dev  (us-west-2, SSO)") {
		t.Fatalf("profile list:\n%s", screenText(e))
	}
	typeText(e, "dev")
	e.Handle(Input{Kind: InEnter})
	if e.Draft().Get(AWSProfile) != "dev" {
		t.Fatal("aws.profile")
	}
	// The bucket list is loaded from S3.
	moveTo(t, e, AWSBucket)
	req, ok := e.PendingLoad()
	if !ok || req.Kind != ListS3Buckets || req.AWSProfile != "dev" {
		t.Fatalf("%+v %v", req, ok)
	}
	e.SetList(req.Key(), []Choice{{"b-one", "us-west-2"}, {"b-two", ""}}, nil)
	e.Handle(Input{Kind: InEnter})
	typeText(e, "two")
	e.Handle(Input{Kind: InEnter})
	if e.Draft().Get(AWSBucket) != "b-two" {
		t.Fatalf("bucket = %q\n%s", e.Draft().Get(AWSBucket), screenText(e))
	}
	a := keys(e, Char('s'))
	if a.Kind != ActSave {
		t.Fatalf("save: %+v\n%s", a, screenText(e))
	}
	c, err := config.Parse(a.Text, "config.toml")
	if err != nil {
		t.Fatal(err)
	}
	p := c.Profiles["default"]
	if p.Transcribe.Provider != "aws" || p.AWS.Profile != "dev" || p.AWS.Bucket != "b-two" || !p.Summary.Auto {
		t.Fatalf("%+v\n%s", p, a.Text)
	}
	e.DidSave("")
	if len(e.Saved) != 1 || !strings.Contains(screenText(e), "Saved profile default") {
		t.Fatalf("after save:\n%s", screenText(e))
	}
	steps := strings.Join(NextSteps(e.Saved[0], env), "\n")
	if !strings.Contains(steps, "aws sso login --profile dev") {
		t.Fatal(steps)
	}
}

func TestEditorDiscardAndDelete(t *testing.T) {
	l10n.SetCurrent(l10n.EN)
	e := NewEditor(sample, "config.toml", &Environment{}, "")
	if e.Draft() != nil {
		t.Fatal("starts on the profile list")
	}
	out := screenText(e)
	if !strings.Contains(out, "default   (Gemini, summary: google, ja-JP)") || !strings.Contains(out, "work") {
		t.Fatalf("profiles:\n%s", out)
	}
	e.Handle(Input{Kind: InEnter})
	moveTo(t, e, Language)
	e.Handle(Input{Kind: InRight})
	if !e.Draft().Modified() {
		t.Fatal("changed")
	}
	e.Handle(Input{Kind: InEscape})
	if !strings.Contains(screenText(e), "Discard the changes?") {
		t.Fatalf("confirm:\n%s", screenText(e))
	}
	e.Handle(Char('y'))
	if e.Draft() != nil {
		t.Fatal("back to the list")
	}
	e.Handle(Input{Kind: InDown})
	e.Handle(Char('d'))
	a := e.Handle(Char('y'))
	if a.Kind != ActSave || strings.Contains(a.Text, "profiles.work") || !strings.Contains(a.Text, "[profiles.default]") {
		t.Fatalf("%+v", a)
	}
	e.DidSave("config.toml.bak")
	if len(namesIn(e.Text)) != 1 {
		t.Fatal(namesIn(e.Text))
	}
}

func TestEditorSummaryModelValidation(t *testing.T) {
	l10n.SetCurrent(l10n.EN)
	e := NewEditor("", "config.toml", &Environment{}, "p1")
	moveTo(t, e, SummaryModel)
	if req, ok := e.PendingLoad(); !ok || req.Kind != ListSummaryModels {
		t.Fatalf("%+v", req)
	}
	e.Handle(Input{Kind: InEnter})
	// The last row is "Enter manually…".
	e.Handle(Input{Kind: InEnd})
	e.Handle(Input{Kind: InEnter})
	typeText(e, "gpt-5")
	e.Handle(Input{Kind: InEnter})
	if !strings.Contains(screenText(e), "claude- or gemini-") {
		t.Fatalf("validation:\n%s", screenText(e))
	}
}

func TestEntriesNotes(t *testing.T) {
	l10n.SetCurrent(l10n.EN)
	text := "[profiles.default.transcribe]\nprovider = \"aws\"\n[profiles.default.aws]\nprofile = \"dev\"\nbucket = \"b\"\n"
	c, err := config.Parse(text, "x")
	if err != nil {
		t.Fatal(err)
	}
	doc, _ := Decode(text)
	env := &Environment{AWSProfileFromEnvironment: "ops", AWSProfileVariable: "AWS_PROFILE", AWSRegionFromEnvironment: "eu-west-1"}
	out := RenderProfile(c.Profiles["default"], ProfileTable(doc, "default"), env)
	for _, want := range []string{`aws.profile = "dev"`, `aws.region = "eu-west-1"`, "# AWS_REGION", `aws.bucket = "b"`, "# same as transcription"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q:\n%s", want, out)
		}
	}
	// Without aws.profile, AWS_PROFILE is used.
	text = "[profiles.default.transcribe]\nprovider = \"aws\"\n[profiles.default.aws]\nbucket = \"b\"\n"
	c, _ = config.Parse(text, "x")
	doc, _ = Decode(text)
	out = RenderProfile(c.Profiles["default"], ProfileTable(doc, "default"), env)
	if !strings.Contains(out, `aws.profile = "ops"`) || !strings.Contains(out, "# AWS_PROFILE") {
		t.Fatalf("AWS_PROFILE:\n%s", out)
	}
}

func TestCatalogParsers(t *testing.T) {
	projects, next, err := ParseProjects([]byte(`{"projects":[{"projectId":"a","name":"A"},{"projectId":"b","name":"b"}],"nextPageToken":"t"}`))
	if err != nil || len(projects) != 2 || projects[0].Detail != "A" || projects[1].Detail != "" || next != "t" {
		t.Fatal(projects, next, err)
	}
	buckets, _, err := ParseGCSBuckets([]byte(`{"items":[{"name":"x","location":"ASIA-NORTHEAST1"}]}`))
	if err != nil || buckets[0].Detail != "asia-northeast1" {
		t.Fatal(buckets, err)
	}
	models, _, err := ParseTranscribeModels([]byte(`{"publisherModels":[{"name":"publishers/google/models/gemini-3.5-transcribe"},{"name":"publishers/google/models/gemini-3.5-transcribe-live"},{"name":"publishers/google/models/gemini-2.0-flash"},{"name":"publishers/google/models/gemini-1-transcribe","launchStage":"DEPRECATED"}]}`))
	if err != nil || len(models) != 1 || models[0].Value != "gemini-3.5-transcribe" {
		t.Fatal(models, err)
	}
}
