package configedit

import (
	"errors"
	"net/url"
	"strings"

	"github.com/yteraoka/wincappy/internal/cloud/azure"
	"github.com/yteraoka/wincappy/internal/config"
	"github.com/yteraoka/wincappy/internal/core"
	"github.com/yteraoka/wincappy/internal/l10n"
)

// Editor is the state of `cappy config edit`. It takes keys and asks the caller to get lists and to save (Action).
//
// The first screen lists the profiles, the second one shows the settings of a profile (the form). When a cloud is
// chosen, the models, projects and buckets available there are listed so that one can be picked; a value that is
// not listed can be entered with "Enter manually…".
//
// The editor is not safe for concurrent use: the caller owns it and feeds it keys and results from one goroutine.
type Editor struct {
	// Text is the content of the config file ("" when there is none).
	Text string
	Path string
	Env  *Environment
	// Lists are the lists got from the cloud APIs, by ListRequest.Key.
	Lists map[string]ListState
	// Saved are the profiles saved on this screen (for the next steps after quitting).
	Saved []*Draft

	notice        *notice
	screen        screenKind
	profileNames  []string
	profileCursor int
	draft         *Draft
	formCursor    int
	picker        *picker
	editing       *textEdit
	confirm       *confirm
	pending       *pendingSave
}

// ListState is the state of a list from a cloud API.
type ListState struct {
	Loading bool
	Choices []Choice
	Err     string
}

// ActionKind is what the caller has to do after a key.
type ActionKind int

const (
	ActNone ActionKind = iota
	// ActQuit ends the editor.
	ActQuit
	// ActSave writes Action.Text to the config file; call DidSave or DidFailSave after.
	ActSave
)

// Action is a request to the caller.
type Action struct {
	Kind ActionKind
	Text string
}

// OptionKind is the kind of a row in a picker.
type OptionKind int

const (
	// OptValue sets the value (HasValue false removes it, so the default is used).
	OptValue OptionKind = iota
	// OptManual lets the value be typed.
	OptManual
	// OptStatus is a message (loading, failed) that cannot be chosen.
	OptStatus
)

// Option is a row in a picker.
type Option struct {
	Value    string
	HasValue bool
	Label    string
	Kind     OptionKind
}

// RowKind is the kind of a row in the form.
type RowKind int

const (
	RowHeading RowKind = iota
	RowInfo
	RowField
	RowSave
	RowCancel
)

// Row is a row in the form.
type Row struct {
	Kind  RowKind
	Text  string
	Field Key
}

func (r Row) selectable() bool { return r.Kind != RowHeading && r.Kind != RowInfo }

type screenKind int

const (
	screenProfiles screenKind = iota
	screenForm
)

type notice struct {
	text    string
	isError bool
}

type picker struct {
	field  Key
	index  int
	filter string
}

type textEdit struct {
	// newProfile is set when the name of a new profile is typed; otherwise field is edited.
	newProfile bool
	field      Key
	text       string
	err        string
}

type confirm struct {
	// deleteProfile is the profile to delete ("" = discard the changes).
	deleteProfile string
	message       string
	// index is 0 for yes, 1 for no.
	index int
}

type pendingSave struct {
	text    string
	draft   *Draft
	deleted string
}

type fieldKind int

const (
	kindChoice fieldKind = iota
	kindText
	kindToggle
)

// NewEditor starts the editor. text is the config file ("" when there is none; the caller checks that it loads).
// initial is the profile to open first ("" = the profile list, or a new default profile when there is none).
func NewEditor(text, path string, env *Environment, initial string) *Editor {
	e := &Editor{Text: text, Path: path, Env: env, Lists: map[string]ListState{}}
	e.profileNames = namesIn(text)
	switch {
	case initial != "":
		found := false
		for i, n := range e.profileNames {
			if n == initial {
				e.profileCursor = i
				found = true
			}
		}
		if found {
			e.openProfile(initial)
		} else {
			e.openNewProfile(initial)
		}
	case len(e.profileNames) == 0:
		// The first time, start with a default profile.
		e.openNewProfile("default")
	}
	return e
}

func namesIn(text string) []string {
	doc, err := Decode(text)
	if err != nil {
		return nil
	}
	return ProfileNames(doc)
}

func tableIn(text, name string) map[string]any {
	doc, err := Decode(text)
	if err != nil {
		return nil
	}
	return ProfileTable(doc, name)
}

func (e *Editor) openProfile(name string) {
	t := tableIn(e.Text, name)
	if t == nil {
		t = map[string]any{}
	}
	e.draft = NewDraft(name, t)
	e.startForm()
}

func (e *Editor) openNewProfile(name string) {
	e.draft = NewProfileDraft(name, e.Env)
	e.startForm()
}

func (e *Editor) startForm() {
	e.screen = screenForm
	e.picker, e.editing, e.confirm = nil, nil, nil
	e.formCursor = 0
	for i, r := range e.Rows() {
		if r.selectable() {
			e.formCursor = i
			break
		}
	}
}

// Draft is the profile being edited (nil on the profile list).
func (e *Editor) Draft() *Draft { return e.draft }

// --- from the caller ---

// SetList stores a list (or the reason it could not be got).
func (e *Editor) SetList(key string, choices []Choice, err error) {
	if err != nil {
		e.Lists[key] = ListState{Err: describeError(err)}
	} else {
		e.Lists[key] = ListState{Choices: choices}
	}
	if e.picker != nil {
		e.picker.index = min(e.picker.index, max(0, len(e.filteredOptions(e.picker))-1))
	}
}

func describeError(err error) string {
	var ce *core.Error
	if errors.As(err, &ce) {
		if ce.Hint != "" {
			return ce.Message + "  " + ce.Hint
		}
		return ce.Message
	}
	return err.Error()
}

// DidSave is called after the file was written (backup is the copy of the previous file, or "").
func (e *Editor) DidSave(backup string) {
	p := e.pending
	if p == nil {
		return
	}
	e.pending = nil
	e.Text = p.text
	e.profileNames = namesIn(e.Text)
	where := ""
	if backup != "" {
		where = l10n.T(" (the previous file is "+backup+")", "（元のファイルは "+backup+"）")
	}
	if p.deleted != "" {
		e.removeSaved(p.deleted)
		e.notice = &notice{l10n.T("Deleted profile "+p.deleted+where, "プロファイル "+p.deleted+" を削除しました"+where), false}
		e.profileCursor = min(e.profileCursor, len(e.profileNames))
	} else if p.draft != nil {
		e.removeSaved(p.draft.Name)
		e.Saved = append(e.Saved, p.draft)
		e.notice = &notice{l10n.T("Saved profile "+p.draft.Name+" to "+e.Path+where, "プロファイル "+p.draft.Name+" を "+e.Path+" に保存しました"+where), false}
		e.profileCursor = 0
		for i, n := range e.profileNames {
			if n == p.draft.Name {
				e.profileCursor = i
			}
		}
	}
	e.backToProfiles()
}

func (e *Editor) removeSaved(name string) {
	out := e.Saved[:0]
	for _, d := range e.Saved {
		if d.Name != name {
			out = append(out, d)
		}
	}
	e.Saved = out
}

// DidFailSave is called when the file could not be written.
func (e *Editor) DidFailSave(message string) {
	e.pending = nil
	e.notice = &notice{message, true}
}

// PendingLoad returns the list to get for the current row, if it has not been asked for (it is then marked as loading).
func (e *Editor) PendingLoad() (ListRequest, bool) {
	if e.screen != screenForm || e.confirm != nil || e.editing != nil {
		return ListRequest{}, false
	}
	var field Key
	if e.picker != nil {
		field = e.picker.field
	} else if r, ok := e.currentRow(); ok && r.Kind == RowField {
		field = r.Field
	} else {
		return ListRequest{}, false
	}
	req, ok := e.listRequest(field)
	if !ok {
		return ListRequest{}, false
	}
	if _, asked := e.Lists[req.Key()]; asked {
		return ListRequest{}, false
	}
	e.Lists[req.Key()] = ListState{Loading: true}
	return req, true
}

// --- keys ---

// Handle takes a key.
func (e *Editor) Handle(in Input) Action {
	if in.Kind == InInterrupt {
		return Action{Kind: ActQuit}
	}
	if e.confirm != nil {
		return e.handleConfirm(in)
	}
	if e.editing != nil {
		return e.handleEditing(in)
	}
	if e.screen == screenProfiles {
		return e.handleProfiles(in)
	}
	if e.picker != nil {
		e.handlePicker(in)
		return Action{}
	}
	return e.handleForm(in)
}

func (e *Editor) handleProfiles(in Input) Action {
	count := len(e.profileNames) + 1 // the last row is "New profile"
	switch {
	case in.Kind == InEscape || in.is('q', 'Q'):
		return Action{Kind: ActQuit}
	case in.Kind == InUp || in.Kind == InBackTab || in.is('k'):
		e.profileCursor = max(0, e.profileCursor-1)
	case in.Kind == InDown || in.Kind == InTab || in.is('j'):
		e.profileCursor = min(count-1, e.profileCursor+1)
	case in.Kind == InHome || in.Kind == InPageUp:
		e.profileCursor = 0
	case in.Kind == InEnd || in.Kind == InPageDown:
		e.profileCursor = count - 1
	case in.Kind == InEnter:
		e.notice = nil
		if e.profileCursor < len(e.profileNames) {
			e.openProfile(e.profileNames[e.profileCursor])
		} else {
			e.beginNewProfile()
		}
	case in.is('n', 'N', '+'):
		e.notice = nil
		e.beginNewProfile()
	case in.is('d', 'D') || in.Kind == InBackspace:
		if e.profileCursor < len(e.profileNames) {
			name := e.profileNames[e.profileCursor]
			e.confirm = &confirm{deleteProfile: name, message: l10n.T("Delete profile "+name+"?", "プロファイル "+name+" を削除しますか？"), index: 1}
		}
	}
	return Action{}
}

func (e *Editor) beginNewProfile() {
	suggestion := "default"
	for _, n := range e.profileNames {
		if n == "default" {
			suggestion = ""
		}
	}
	e.editing = &textEdit{newProfile: true, text: suggestion}
}

func (e *Editor) handleForm(in Input) Action {
	r, ok := e.currentRow()
	switch {
	case in.Kind == InEscape || in.is('q', 'Q'):
		return e.leaveForm()
	case in.Kind == InUp || in.Kind == InBackTab || in.is('k'):
		e.moveCursor(-1)
	case in.Kind == InDown || in.Kind == InTab || in.is('j'):
		e.moveCursor(1)
	case in.Kind == InHome || in.Kind == InPageUp:
		e.formCursor = -1
		e.moveCursor(1)
	case in.Kind == InEnd || in.Kind == InPageDown:
		e.formCursor = len(e.Rows())
		e.moveCursor(-1)
	case in.Kind == InLeft:
		if ok && r.Kind == RowField {
			e.cycle(r.Field, -1)
		}
	case in.Kind == InRight || in.is(' '):
		if ok && r.Kind == RowField {
			e.cycle(r.Field, 1)
		}
	case in.is('s', 'S'):
		return e.save()
	case in.Kind == InEnter && ok:
		switch r.Kind {
		case RowField:
			e.activate(r.Field)
		case RowSave:
			return e.save()
		case RowCancel:
			return e.leaveForm()
		}
	}
	return Action{}
}

func (e *Editor) leaveForm() Action {
	if e.draft != nil && e.draft.Modified() {
		e.confirm = &confirm{message: l10n.T("Discard the changes?", "変更を破棄しますか？"), index: 1}
		return Action{}
	}
	e.backToProfiles()
	if len(e.profileNames) == 0 {
		return Action{Kind: ActQuit}
	}
	return Action{}
}

func (e *Editor) backToProfiles() {
	e.draft = nil
	e.screen = screenProfiles
	e.picker, e.editing, e.confirm = nil, nil, nil
}

func (e *Editor) moveCursor(delta int) {
	rows := e.Rows()
	for i := e.formCursor + delta; i >= 0 && i < len(rows); i += delta {
		if rows[i].selectable() {
			e.formCursor = i
			return
		}
	}
}

func (e *Editor) currentRow() (Row, bool) {
	rows := e.Rows()
	if e.formCursor < 0 || e.formCursor >= len(rows) {
		return Row{}, false
	}
	return rows[e.formCursor], true
}

// activate handles Enter on a field.
func (e *Editor) activate(f Key) {
	e.notice = nil
	switch kindOf(f) {
	case kindToggle:
		e.cycle(f, 1)
	case kindText:
		v, _ := e.value(f)
		e.editing = &textEdit{field: f, text: v}
	default:
		// A list that could not be got is asked for again.
		if req, ok := e.listRequest(f); ok && e.Lists[req.Key()].Err != "" {
			delete(e.Lists, req.Key())
		}
		opts := e.Options(f)
		idx := -1
		v, set := e.value(f)
		for i, o := range opts {
			if o.Kind == OptValue && o.HasValue == set && (!set || o.Value == v) {
				idx = i
				break
			}
		}
		if idx < 0 {
			idx = 0
			for i, o := range opts {
				if o.Kind != OptStatus {
					idx = i
					break
				}
			}
		}
		e.picker = &picker{field: f, index: idx}
	}
}

// cycle changes the value with ← →: a toggle flips, a choice moves to the previous / next value (wrapping around).
func (e *Editor) cycle(f Key, delta int) {
	switch kindOf(f) {
	case kindToggle:
		b, _ := e.draft.Bool(f)
		e.set(f, Render(!b), true)
	case kindChoice:
		var values []Option
		for _, o := range e.Options(f) {
			if o.Kind == OptValue {
				values = append(values, o)
			}
		}
		if len(values) < 2 {
			return
		}
		cur := -1
		v, set := e.value(f)
		for i, o := range values {
			if o.HasValue == set && (!set || o.Value == v) {
				cur = i
				break
			}
		}
		next := ((cur+delta)%len(values) + len(values)) % len(values)
		e.set(f, values[next].Value, values[next].HasValue)
	}
}

func (e *Editor) handlePicker(in Input) {
	p := e.picker
	opts := e.filteredOptions(p)
	switch in.Kind {
	case InUp, InBackTab:
		p.index = max(0, p.index-1)
	case InDown, InTab:
		p.index = min(max(0, len(opts)-1), p.index+1)
	case InHome, InPageUp:
		p.index = 0
	case InEnd, InPageDown:
		p.index = max(0, len(opts)-1)
	case InEscape:
		e.picker = nil
	case InEnter:
		if p.index < 0 || p.index >= len(opts) {
			return
		}
		o := opts[p.index]
		switch o.Kind {
		case OptManual:
			e.picker = nil
			text := p.filter
			if text == "" {
				text, _ = e.value(p.field)
			}
			e.editing = &textEdit{field: p.field, text: text}
		case OptValue:
			e.picker = nil
			e.set(p.field, o.Value, o.HasValue)
		}
	case InBackspace:
		if p.filter != "" {
			_, size := lastRune(p.filter)
			p.filter = p.filter[:len(p.filter)-size]
		}
		p.index = 0
	case InClearLine:
		p.filter = ""
		p.index = 0
	case InChar:
		if Width(p.filter) < 40 {
			p.filter += string(in.Rune)
		}
		// Select the first matching value (not the "not set" row).
		filtered := e.filteredOptions(p)
		p.index = 0
		found := false
		for i, o := range filtered {
			if o.Kind == OptValue && o.HasValue {
				p.index, found = i, true
				break
			}
		}
		if !found {
			for i, o := range filtered {
				if o.Kind != OptStatus {
					p.index = i
					break
				}
			}
		}
	}
}

func lastRune(s string) (rune, int) {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i]&0xC0 != 0x80 {
			return []rune(s[i:])[0], len(s) - i
		}
	}
	return 0, 0
}

func (e *Editor) handleEditing(in Input) Action {
	t := e.editing
	switch in.Kind {
	case InEscape:
		e.editing = nil
	case InEnter:
		value := strings.TrimSpace(t.text)
		if t.newProfile {
			if problem := CheckProfileName(value); problem != "" {
				t.err = problem
				return Action{}
			}
			for _, n := range e.profileNames {
				if n == value {
					t.err = l10n.T("Profile "+value+" already exists", "プロファイル "+value+" はすでにあります")
					return Action{}
				}
			}
			e.editing = nil
			e.openNewProfile(value)
			return Action{}
		}
		v := normalize(t.field, value)
		switch {
		case v == "" && e.allowsUnset(t.field):
			e.editing = nil
			e.set(t.field, "", false)
		case v == "":
			t.err = l10n.T("Please enter a value", "入力してください")
		default:
			if problem := e.validate(t.field, v); problem != "" {
				t.err = problem
			} else {
				e.editing = nil
				e.set(t.field, v, true)
			}
		}
	case InBackspace:
		if t.text != "" {
			_, size := lastRune(t.text)
			t.text = t.text[:len(t.text)-size]
		}
		t.err = ""
	case InClearLine:
		t.text, t.err = "", ""
	case InChar:
		if Width(t.text) < 200 {
			t.text += string(in.Rune)
		}
		t.err = ""
	}
	return Action{}
}

func (e *Editor) handleConfirm(in Input) Action {
	c := e.confirm
	answer, answered := false, false
	switch {
	case in.Kind == InUp || in.Kind == InLeft || in.Kind == InBackTab:
		c.index = 0
	case in.Kind == InDown || in.Kind == InRight || in.Kind == InTab:
		c.index = 1
	case in.is('y', 'Y'):
		answer, answered = true, true
	case in.is('n', 'N', 'q') || in.Kind == InEscape:
		answer, answered = false, true
	case in.Kind == InEnter:
		answer, answered = c.index == 0, true
	}
	if !answered {
		return Action{}
	}
	e.confirm = nil
	if !answer {
		return Action{}
	}
	if c.deleteProfile == "" {
		e.backToProfiles()
		if len(e.profileNames) == 0 {
			return Action{Kind: ActQuit}
		}
		return Action{}
	}
	text := RemoveProfile(c.deleteProfile, e.Text)
	if _, err := config.Parse(text, e.Path); err != nil {
		e.notice = &notice{describeError(err), true}
		return Action{}
	}
	e.pending = &pendingSave{text: text, deleted: c.deleteProfile}
	return Action{Kind: ActSave, Text: text}
}

func (e *Editor) save() Action {
	d := e.draft
	if d == nil {
		return Action{}
	}
	if !d.Modified() {
		e.backToProfiles()
		e.notice = &notice{l10n.T("No changes", "変更はありません"), false}
		return Action{}
	}
	text, err := d.Apply(e.Text, e.Path)
	if err != nil {
		e.notice = &notice{describeError(err), true}
		return Action{}
	}
	e.pending = &pendingSave{text: text, draft: d}
	return Action{Kind: ActSave, Text: text}
}

// --- fields and values ---

func kindOf(f Key) fieldKind {
	switch f {
	case OutputDir, AzureEndpoint:
		return kindText
	case SummaryAuto:
		return kindToggle
	}
	return kindChoice
}

func (e *Editor) value(f Key) (string, bool) {
	if e.draft == nil {
		return "", false
	}
	return e.draft.Display(f)
}

func (e *Editor) set(f Key, v string, has bool) {
	d := e.draft
	if d == nil {
		return
	}
	if !has {
		v = ""
	}
	switch f {
	case TranscribeProvider:
		if has {
			d.ChangeProvider(v)
		}
	case TranscribeModel:
		d.ChangeTranscribeModel(v)
	case SummaryProvider:
		d.ChangeSummaryProvider(v)
	case SummaryAuto:
		if has {
			d.SetBool(f, v == "true")
		} else {
			delete(d.Values, f)
		}
	default:
		d.Set(f, v)
	}
	// Keep the cursor on the same field when rows come and go.
	rows := e.Rows()
	for i, r := range rows {
		if r.Kind == RowField && r.Field == f {
			e.formCursor = i
		}
	}
	e.formCursor = min(e.formCursor, max(0, len(rows)-1))
	if r, ok := e.currentRow(); !ok || !r.selectable() {
		e.moveCursor(1)
	}
}

// Label is the name of a field.
func (e *Editor) Label(f Key) string {
	switch f {
	case Language:
		return l10n.T("Meeting language", "会議の言語")
	case OutputDir:
		return l10n.T("Save recordings in", "録音の保存先")
	case TranscribeProvider, SummaryProvider:
		return l10n.T("Service", "サービス")
	case GoogleProject:
		return l10n.T("Google Cloud project", "Google Cloud プロジェクト")
	case GoogleBucket:
		return l10n.T("Cloud Storage bucket", "Cloud Storage バケット")
	case TranscribeModel, SummaryModel:
		return l10n.T("Model", "モデル")
	case TranscribeLocation:
		return l10n.T("Location", "ロケーション")
	case AWSProfile:
		return l10n.T("AWS profile", "AWS プロファイル")
	case AWSRegion:
		return l10n.T("AWS Region", "AWS リージョン")
	case AWSBucket:
		return l10n.T("S3 bucket", "S3 バケット")
	case AzureEndpoint:
		return l10n.T("Speech endpoint", "Speech のエンドポイント")
	case SummaryRegion:
		if e.draft != nil && e.draft.SummaryProviderName() == "aws" {
			return l10n.T("Inference profile scope", "推論プロファイルの範囲")
		}
		return l10n.T("Region", "リージョン")
	case SummaryBaseURL:
		return l10n.T("Server URL", "サーバーの URL")
	case SummaryAuto:
		return l10n.T("Summarize after transcription", "文字起こしの後に要約")
	}
	return f.Path()
}

func (e *Editor) allowsUnset(f Key) bool {
	switch f {
	case TranscribeProvider, GoogleProject, GoogleBucket, AWSBucket, AzureEndpoint:
		return false
	case SummaryModel:
		return e.draft == nil || e.draft.SummaryProviderName() != "local"
	}
	return true
}

func notSet(v string) string { return l10n.T("not set: "+v, "未設定: "+v) }

// unsetLabel describes the value used when the field is not set.
func (e *Editor) unsetLabel(f Key) string {
	env := e.Env
	d := e.draft
	switch f {
	case Language:
		return notSet(config.DefaultLanguage)
	case OutputDir:
		return notSet(config.DefaultOutputDir)
	case TranscribeModel:
		if d != nil && d.Provider() == "azure" {
			return notSet(config.DefaultAzureModel)
		}
		return notSet(config.DefaultGeminiModel)
	case TranscribeLocation:
		return notSet("global")
	case AWSProfile:
		if env.AWSProfileFromEnvironment != "" {
			v := env.AWSProfileVariable + "=" + env.AWSProfileFromEnvironment
			return l10n.T("not set: use "+v, "未設定: "+v+" を使う")
		}
		return l10n.T("not set: AWS_PROFILE, or the default profile", "未設定: AWS_PROFILE、なければ default プロファイル")
	case AWSRegion:
		r := ""
		if d != nil {
			r = env.ImplicitAWSRegion(d.Get(AWSProfile))
		}
		if r != "" {
			return l10n.T("not set: AWS_REGION or the profile's region ("+r+")", "未設定: AWS_REGION かプロファイルの region（"+r+"）")
		}
		return l10n.T("not set: AWS_REGION or the profile's region", "未設定: AWS_REGION かプロファイルの region")
	case SummaryProvider:
		p := "google"
		if d != nil {
			p = d.Provider()
			if p == "azure" {
				p = "none"
			}
		}
		return l10n.T("not set: same as transcription ("+p+")", "未設定: 文字起こしと同じ（"+p+"）")
	case SummaryModel:
		switch {
		case d != nil && d.SummaryProviderName() == "aws":
			return notSet(config.DefaultBedrockModel)
		case d != nil && d.SummaryProviderName() == "local":
			return l10n.T("not set (required)", "未設定（必須）")
		}
		return notSet(config.DefaultSummaryModel)
	case SummaryRegion:
		return notSet("global")
	case SummaryBaseURL:
		return notSet(config.DefaultLocalBaseURL)
	case SummaryAuto:
		return l10n.T("No", "しない")
	case TranscribeProvider:
		return notSet("google")
	}
	return l10n.T("not set", "未設定")
}

func normalize(f Key, v string) string {
	switch f {
	case GoogleBucket:
		return StripScheme(v, "gs://")
	case AWSBucket:
		return StripScheme(v, "s3://")
	}
	return v
}

func (e *Editor) validate(f Key, v string) string {
	switch f {
	case Language:
		return CheckLanguage(v)
	case GoogleProject:
		return CheckProjectID(v)
	case GoogleBucket, AWSBucket:
		return CheckBucket(v)
	case TranscribeLocation, SummaryRegion:
		return CheckLocation(v)
	case AWSRegion:
		return CheckAWSRegion(v)
	case AzureEndpoint:
		return CheckAzureEndpoint(v)
	case SummaryBaseURL:
		return CheckURL(v)
	case SummaryModel:
		if e.draft == nil || e.draft.SummaryProviderName() == "local" {
			return ""
		}
		aws := e.draft.SummaryProviderName() == "aws"
		switch config.FamilyOf(v) {
		case config.FamilyNone:
			if aws {
				return l10n.T("Enter a model ID starting with claude-, or a Bedrock model ID", "claude- で始まるモデル ID、または Bedrock のモデル ID を入力してください")
			}
			return l10n.T("Enter a model ID starting with claude- or gemini-", "claude- または gemini- で始まるモデル ID を入力してください")
		case config.FamilyGemini:
			if aws {
				return l10n.T("Gemini models are not available on Bedrock", "Bedrock では Gemini のモデルは使えません")
			}
		case config.FamilyBedrockChat:
			if !aws {
				return l10n.T("Bedrock model IDs can be used only with Bedrock", "Bedrock のモデル ID は Bedrock でだけ使えます")
			}
		}
	}
	if strings.ContainsAny(v, "\r\n") {
		return l10n.T("Enter a single line", "1 行で入力してください")
	}
	return ""
}

// listRequest is the list to get from a cloud API for the field.
func (e *Editor) listRequest(f Key) (ListRequest, bool) {
	d := e.draft
	if d == nil {
		return ListRequest{}, false
	}
	switch f {
	case GoogleProject:
		return ListRequest{Kind: ListGoogleProjects}, true
	case GoogleBucket:
		if p := d.Get(GoogleProject); p != "" {
			return ListRequest{Kind: ListGCSBuckets, Project: p}, true
		}
	case TranscribeModel:
		if d.Provider() == "google" {
			return ListRequest{Kind: ListGeminiModels, Project: d.Get(GoogleProject)}, true
		}
	case AWSBucket:
		return ListRequest{Kind: ListS3Buckets, AWSProfile: d.Get(AWSProfile), AWSRegion: d.Get(AWSRegion)}, true
	case SummaryModel:
		if d.SummaryProviderName() == "none" {
			return ListRequest{}, false
		}
		if p, ok := d.Profile(); ok {
			return ListRequest{Kind: ListSummaryModels, Profile: p}, true
		}
	}
	return ListRequest{}, false
}

// presets are the choices that need no cloud API.
func (e *Editor) presets(f Key) []Choice {
	d := e.draft
	env := e.Env
	if d == nil {
		return nil
	}
	switch f {
	case Language:
		return Languages
	case TranscribeProvider:
		return TranscribeProviders()
	case GoogleProject:
		// The project in the environment and in the gcloud configurations (under CLOUDSDK_CONFIG).
		var list []Choice
		if env.GcloudProject != "" && env.GcloudProjectVariable != "" {
			list = append(list, Choice{env.GcloudProject, env.GcloudProjectVariable})
		}
		for _, c := range env.GcloudConfigurations {
			if c.Project == "" {
				continue
			}
			detail := l10n.T("gcloud configuration "+c.Name, "gcloud の構成 "+c.Name)
			if c.IsActive {
				detail += l10n.T(", active", "（使用中）")
			}
			list = append(list, Choice{c.Project, detail})
		}
		return list
	case TranscribeModel:
		switch d.Provider() {
		case "google":
			return []Choice{{config.DefaultGeminiModel, l10n.T("Gemini on Vertex AI. Recommended", "Vertex AI の Gemini。おすすめ")}}
		case "azure":
			return AzureModels
		}
	case TranscribeLocation:
		return GeminiLocations()
	case AWSProfile:
		var list []Choice
		for _, p := range env.AWSProfiles {
			var detail []string
			if p.Region != "" {
				detail = append(detail, p.Region)
			}
			if p.UsesSSO {
				detail = append(detail, "SSO")
			}
			if p.Name == env.AWSProfileFromEnvironment {
				detail = append(detail, env.AWSProfileVariable)
			}
			list = append(list, Choice{p.Name, strings.Join(detail, ", ")})
		}
		return list
	case AWSRegion:
		list := append([]Choice(nil), AWSRegions...)
		// The region of the chosen AWS profile comes first.
		if r := env.AWSRegionOfProfile(d.Get(AWSProfile)); r != "" {
			out := []Choice{{r, l10n.T("region of the AWS profile", "AWS プロファイルの region")}}
			for _, c := range list {
				if c.Value != r {
					out = append(out, c)
				}
			}
			return out
		}
		return list
	case SummaryProvider:
		return SummaryProviders()
	case SummaryModel:
		switch d.SummaryProviderName() {
		case "google":
			return []Choice{{config.DefaultSummaryModel, "Gemini"}, {config.DefaultBedrockModel, "Claude"}}
		case "aws":
			return []Choice{{config.DefaultBedrockModel, "Claude"}}
		}
	case SummaryRegion:
		if d.SummaryProviderName() == "aws" {
			return BedrockScopes()
		}
		return VertexSummaryRegions()
	case SummaryBaseURL:
		return LocalServers
	}
	return nil
}

// Options lists the choices: not set, the presets, the list from the API, the current value (when not listed),
// the state of the list, and "Enter manually…".
func (e *Editor) Options(f Key) []Option {
	var out []Option
	seen := map[string]bool{}
	add := func(c Choice) {
		if seen[c.Value] {
			return
		}
		seen[c.Value] = true
		label := c.Value
		if c.Detail != "" {
			label += "  (" + c.Detail + ")"
		}
		out = append(out, Option{Value: c.Value, HasValue: true, Label: label, Kind: OptValue})
	}
	if e.allowsUnset(f) {
		out = append(out, Option{Label: "(" + e.unsetLabel(f) + ")", Kind: OptValue})
	}
	for _, c := range e.presets(f) {
		add(c)
	}
	var status *Option
	if req, ok := e.listRequest(f); ok {
		st, asked := e.Lists[req.Key()]
		switch {
		case !asked || st.Loading:
			status = &Option{Label: l10n.T("Getting the list…", "一覧を取得しています…"), Kind: OptStatus}
		case st.Err != "":
			status = &Option{Label: l10n.T("✗ Cannot get the list: "+st.Err, "✗ 一覧を取得できません: "+st.Err), Kind: OptStatus}
		default:
			for _, c := range st.Choices {
				add(c)
			}
			if len(st.Choices) == 0 {
				status = &Option{Label: l10n.T("(none found)", "（見つかりませんでした）"), Kind: OptStatus}
			}
		}
	} else if f == GoogleBucket {
		status = &Option{Label: l10n.T("(choose the project first to list the buckets)", "（プロジェクトを先に選ぶとバケットを一覧できます）"), Kind: OptStatus}
	}
	if v, ok := e.value(f); ok {
		add(Choice{Value: v})
	}
	if status != nil {
		out = append(out, *status)
	}
	return append(out, Option{Label: l10n.T("Enter manually…", "直接入力…"), Kind: OptManual})
}

// filteredOptions keeps the rows that match the filter (and the not-set, status and manual rows).
func (e *Editor) filteredOptions(p *picker) []Option {
	all := e.Options(p.field)
	f := strings.ToLower(p.filter)
	if f == "" {
		return all
	}
	var out []Option
	for _, o := range all {
		if o.Kind != OptValue || !o.HasValue || strings.Contains(strings.ToLower(o.Label), f) {
			out = append(out, o)
		}
	}
	return out
}

// display is the value shown for a field.
func (e *Editor) display(f Key) (string, bool) {
	if kindOf(f) == kindToggle {
		b, ok := e.draft.Bool(f)
		if !ok {
			return e.unsetLabel(f), false
		}
		if b {
			return l10n.T("Yes", "する"), true
		}
		return l10n.T("No", "しない"), true
	}
	v, ok := e.value(f)
	if !ok {
		return "(" + e.unsetLabel(f) + ")", false
	}
	if f == TranscribeProvider || f == SummaryProvider {
		for _, c := range e.presets(f) {
			if c.Value == v && c.Detail != "" {
				return v + "  (" + c.Detail + ")", true
			}
		}
	}
	return v, true
}

// --- rows of the form ---

// Rows are the rows of the form.
func (e *Editor) Rows() []Row {
	d := e.draft
	if d == nil {
		return nil
	}
	env := e.Env
	field := func(f Key) Row { return Row{Kind: RowField, Field: f} }
	r := []Row{{Kind: RowHeading, Text: l10n.T("General", "全般")}, field(Language), field(OutputDir)}
	googleShown, awsShown := false, false
	googleInfo := func() {
		if googleShown {
			return
		}
		googleShown = true
		text := "gcloud: " + env.GcloudConfigDir
		if env.GcloudConfigFromEnvironment {
			text += " (CLOUDSDK_CONFIG)"
		}
		if a, ok := env.ActiveGcloudConfiguration(); ok {
			text += l10n.T(", configuration "+a.Name, "、構成 "+a.Name)
		}
		r = append(r, Row{Kind: RowInfo, Text: text})
	}
	awsInfo := func() {
		if awsShown {
			return
		}
		awsShown = true
		parts := []string{env.AWSConfigPath}
		if env.AWSProfileFromEnvironment != "" {
			parts = append(parts, env.AWSProfileVariable+"="+env.AWSProfileFromEnvironment)
		}
		if env.AWSRegionFromEnvironment != "" {
			parts = append(parts, "AWS_REGION="+env.AWSRegionFromEnvironment)
		}
		r = append(r, Row{Kind: RowInfo, Text: "AWS: " + strings.Join(parts, "  ")})
		if env.AWSProfileVariable == "AWS_PROFILE" && d.Get(AWSProfile) != "" && d.Get(AWSProfile) != env.AWSProfileFromEnvironment {
			r = append(r, Row{Kind: RowInfo, Text: l10n.T("AWS_PROFILE is set, so it is used instead of the AWS profile below",
				"AWS_PROFILE が設定されているため、下の AWS プロファイルではなくそちらを使います")})
		}
	}
	r = append(r, Row{Kind: RowHeading, Text: l10n.T("Transcription", "文字起こし")}, field(TranscribeProvider))
	switch d.Provider() {
	case "google":
		googleInfo()
		r = append(r, field(GoogleProject), field(GoogleBucket), field(TranscribeModel), field(TranscribeLocation))
	case "aws":
		awsInfo()
		r = append(r, field(AWSProfile), field(AWSRegion), field(AWSBucket))
	case "azure":
		r = append(r, field(AzureEndpoint), field(TranscribeModel))
	}
	if d.Provider() != "none" {
		r = append(r, Row{Kind: RowHeading, Text: l10n.T("Meeting summary", "会議の要約")}, field(SummaryProvider))
		switch d.SummaryProviderName() {
		case "google":
			if d.Provider() != "google" {
				googleInfo()
				r = append(r, field(GoogleProject))
			}
			r = append(r, field(SummaryModel), field(SummaryRegion))
		case "aws":
			if d.Provider() != "aws" {
				awsInfo()
				r = append(r, field(AWSProfile), field(AWSRegion))
			}
			r = append(r, field(SummaryModel), field(SummaryRegion))
		case "local":
			r = append(r, field(SummaryBaseURL), field(SummaryModel))
		}
		if d.SummaryProviderName() != "none" {
			r = append(r, field(SummaryAuto))
		}
	}
	return append(r, Row{Kind: RowHeading}, Row{Kind: RowSave}, Row{Kind: RowCancel})
}

// --- drawing ---

// Render draws the screen. The cursor is where text is typed (row -1 when hidden).
func (e *Editor) Render(width, height int) (lines []Line, cursorRow, cursorCol int) {
	w := max(20, width)
	cursorRow = -1
	add := func(s string, st Style) { lines = append(lines, newLine(Fit(s, w), st)) }
	if e.screen == screenProfiles {
		add(l10n.T(" cappy config — profiles", " cappy config — プロファイル"), StyleTitle)
	} else {
		state := ""
		if e.draft.IsNew {
			state = l10n.T(" (new)", "（新規）")
		} else if e.draft.Modified() {
			state = l10n.T(" (modified)", "（変更あり）")
		}
		add(l10n.T(" cappy config — profile "+e.draft.Name+state, " cappy config — プロファイル "+e.draft.Name+state), StyleTitle)
	}
	add(" "+e.Path, StyleDim)
	if e.notice != nil {
		mark, st := "✓ ", StyleHeading
		if e.notice.isError {
			mark, st = "✗ ", StyleSelected
		}
		for i, l := range Wrap(mark+e.notice.text, w-1) {
			if i < 3 {
				add(" "+l, st)
			}
		}
	}
	add("", StyleNormal)
	const footer = 2
	pickerRow, pickerCol := -1, 0
	confirmRow := -1

	if e.screen == screenProfiles {
		nameWidth := 8
		for _, n := range e.profileNames {
			nameWidth = max(nameWidth, Width(n))
		}
		nameWidth = min(30, nameWidth)
		for i, name := range e.profileNames {
			sel := e.profileCursor == i
			prefix, st := "   ", StyleNormal
			if sel {
				prefix, st = " ▶ ", StyleSelected
			}
			add(prefix+Fit(name, nameWidth)+"  "+Describe(tableIn(e.Text, name), name), st)
			if sel {
				confirmRow = len(lines) - 1
			}
		}
		prefix, st := "   ", StyleNormal
		if e.profileCursor == len(e.profileNames) {
			prefix, st = " ▶ ", StyleSelected
		}
		add(prefix+l10n.T("+ New profile", "+ 新しいプロファイル"), st)
		if t := e.editing; t != nil && t.newProfile {
			label := l10n.T("   Name of the new profile: ", "   新しいプロファイルの名前: ")
			add(label+t.text, StyleNormal)
			cursorRow, cursorCol = len(lines)-1, Width(label)+Width(t.text)
			if t.err != "" {
				add("   ✗ "+t.err, StyleSelected)
			}
		}
		add("", StyleNormal)
		env := e.Env
		add(l10n.T("   Environment", "   環境"), StyleHeading)
		g := "   gcloud: " + env.GcloudConfigDir
		if env.GcloudConfigFromEnvironment {
			g += " (CLOUDSDK_CONFIG)"
		}
		add(g, StyleDim)
		if env.GcloudProject != "" {
			from := env.GcloudProjectVariable
			if from == "" {
				from = "gcloud"
			}
			add(l10n.T("   Google Cloud project: "+env.GcloudProject+" ("+from+")", "   Google Cloud プロジェクト: "+env.GcloudProject+"（"+from+"）"), StyleDim)
		}
		a := "   AWS: " + env.AWSConfigPath + "  "
		if env.AWSProfileFromEnvironment != "" {
			a += env.AWSProfileVariable + "=" + env.AWSProfileFromEnvironment
		} else {
			a += l10n.T("AWS_PROFILE not set", "AWS_PROFILE は未設定")
		}
		add(a, StyleDim)
	} else {
		rows := e.Rows()
		labelWidth := 8
		for _, r := range rows {
			if r.Kind == RowField {
				labelWidth = max(labelWidth, Width(e.Label(r.Field)))
			}
		}
		type bodyLine struct {
			line Line
			row  int
		}
		var body []bodyLine
		anchor, anchorCol, cursorInBody, cursorColInBody, confirmInBody := -1, 0, -1, 0, -1
		for i, row := range rows {
			sel := e.formCursor == i
			mark := "   "
			if sel {
				mark = " ▶ "
			}
			switch row.Kind {
			case RowHeading:
				// A blank line before each heading but the first.
				if i > 0 && row.Text != "" {
					body = append(body, bodyLine{newLine(Fit("", w), StyleNormal), -1})
				}
				text := ""
				if row.Text != "" {
					text = "   " + row.Text
				}
				body = append(body, bodyLine{newLine(Fit(text, w), StyleHeading), i})
			case RowInfo:
				body = append(body, bodyLine{newLine(Fit("     "+row.Text, w), StyleDim), i})
			case RowField:
				f := row.Field
				l := e.Label(f)
				prefix := mark + l + strings.Repeat(" ", max(0, labelWidth-Width(l))) + "  "
				if t := e.editing; t != nil && !t.newProfile && t.field == f {
					body = append(body, bodyLine{newLine(Fit(prefix+"  "+t.text, w), StyleNormal), i})
					cursorInBody, cursorColInBody = len(body)-1, Width(prefix)+2+Width(t.text)
					if t.err != "" {
						body = append(body, bodyLine{newLine(Fit("     ✗ "+t.err, w), StyleSelected), -1})
					}
					continue
				}
				v, isSet := e.display(f)
				open := e.picker != nil && e.picker.field == f
				shown := "  " + v
				if sel && !open && kindOf(f) != kindText {
					shown = "‹ " + v + " ›"
				}
				if open {
					anchor, anchorCol = len(body), Width(prefix)
				}
				st := StyleNormal
				switch {
				case sel && !open:
					st = StyleSelected
				case !isSet:
					st = StyleDim
				}
				body = append(body, bodyLine{newLine(Fit(prefix+shown, w), st), i})
			case RowSave, RowCancel:
				text := l10n.T("[ Save ]", "[ 保存 ]")
				if row.Kind == RowCancel {
					text = l10n.T("[ Back without saving ]", "[ 保存せずに戻る ]")
				}
				st := StyleNormal
				if sel {
					st = StyleSelected
				}
				body = append(body, bodyLine{newLine(Fit(mark+text, w), st), i})
			}
			if sel {
				confirmInBody = len(body) - 1
			}
		}
		// Scroll so that the selected row is visible.
		available := max(3, height-len(lines)-footer)
		first := 0
		if len(body) > available {
			focus := 0
			for i, b := range body {
				if b.row == e.formCursor {
					focus = i
					break
				}
			}
			first = min(max(0, focus-available/2), len(body)-available)
		}
		top := len(lines)
		for i := first; i < len(body) && i < first+available; i++ {
			lines = append(lines, body[i].line)
		}
		if anchor >= 0 {
			pickerRow, pickerCol = top+anchor-first, anchorCol
		}
		if cursorInBody >= first && cursorInBody < first+available {
			cursorRow, cursorCol = top+cursorInBody-first, cursorColInBody
		}
		if confirmInBody >= 0 {
			confirmRow = top + confirmInBody - first
		}
	}
	for len(lines) < height-footer {
		add("", StyleNormal)
	}
	add("", StyleNormal)
	add(e.help(), StyleDim)
	if p := e.picker; p != nil && pickerRow >= 0 {
		opts := e.filteredOptions(p)
		labels := make([]string, len(opts))
		current := -1
		v, set := e.value(p.field)
		for i, o := range opts {
			labels[i] = o.Label
			if current < 0 && o.Kind == OptValue && o.HasValue == set && (!set || o.Value == v) {
				current = i
			}
		}
		title := e.Label(p.field)
		if p.filter != "" {
			title = l10n.T("Filter: "+p.filter, "絞り込み: "+p.filter)
		}
		overlayMenu(lines, labels, current, p.index, pickerRow, pickerCol+2, title, w, height)
	}
	if c := e.confirm; c != nil {
		if confirmRow < 0 {
			confirmRow = 3
		}
		overlayMenu(lines, []string{l10n.T("Yes", "はい"), l10n.T("No", "いいえ")}, -1, c.index, confirmRow, 8, c.message, w, height)
	}
	return lines, cursorRow, cursorCol
}

func (e *Editor) help() string {
	switch {
	case e.confirm != nil:
		return l10n.T(" y yes  n no  ↑↓ choose  Enter select", " y はい  n いいえ  ↑↓ 選択  Enter 決定")
	case e.editing != nil:
		return l10n.T(" Type the value  Enter done  Esc cancel  Ctrl-U clear", " 値を入力  Enter 確定  Esc 取り消し  Ctrl-U 消去")
	case e.picker != nil:
		return l10n.T(" ↑↓ choose  Enter select  type to filter  Esc cancel", " ↑↓ 選択  Enter 決定  文字を入力して絞り込み  Esc 取り消し")
	case e.screen == screenProfiles:
		return l10n.T(" ↑↓ move  Enter edit  n new profile  d delete  q quit", " ↑↓ 移動  Enter 編集  n 新しいプロファイル  d 削除  q 終了")
	}
	return l10n.T(" ↑↓ move  Enter choose / edit  ←→ change  s save  Esc back  Ctrl-C quit without saving",
		" ↑↓ 移動  Enter 選ぶ・編集  ←→ 変更  s 保存  Esc 戻る  Ctrl-C 保存せずに終了")
}

// Describe summarizes a profile for the profile list.
func Describe(table map[string]any, name string) string {
	d := NewDraft(name, table)
	var parts []string
	if d.Provider() == "none" {
		parts = append(parts, l10n.T("recording only", "録音のみ"))
	} else {
		parts = append(parts, d.Service().DisplayName())
		if s := d.SummaryProviderName(); s != "none" {
			parts = append(parts, l10n.T("summary: "+s, "要約: "+s))
		}
	}
	if l := d.Get(Language); l != "" {
		parts = append(parts, l)
	}
	return "(" + strings.Join(parts, ", ") + ")"
}

// NextSteps are the steps to start using a saved profile.
func NextSteps(d *Draft, env *Environment) []string {
	flag := ""
	if d.Name != "default" {
		flag = " --profile " + d.Name
	}
	var steps []string
	if d.UsesGoogle() {
		steps = append(steps, l10n.T("Sign in to Google Cloud: gcloud auth application-default login", "Google Cloud にログイン: gcloud auth application-default login"))
	}
	if d.UsesAWS() {
		name, _ := env.EffectiveAWSProfile(d.Get(AWSProfile))
		if p, ok := env.AWSProfileNamed(name); ok && p.UsesSSO {
			steps = append(steps, l10n.T("Sign in to AWS: aws sso login --profile "+name, "AWS にログイン: aws sso login --profile "+name))
		} else if len(env.AWSProfiles) == 0 {
			steps = append(steps, l10n.T("Set up AWS credentials: aws configure sso", "AWS の認証情報を設定: aws configure sso"))
		}
	}
	if d.Provider() == "azure" {
		host := "<host>"
		if u, err := url.Parse(d.Get(AzureEndpoint)); err == nil && u.Host != "" {
			host = u.Host
		}
		cmd := "cmdkey /generic:" + azure.CredentialTarget + ":" + host + " /user:key /pass"
		steps = append(steps, l10n.T("Store the Speech resource key: "+cmd+" (or set "+azure.KeyVariable+", or sign in with az login)",
			"Speech リソースのキーを保存: "+cmd+"（または "+azure.KeyVariable+" を設定するか、az login でログイン）"))
	}
	return append(steps, l10n.T("Check the settings: cappy doctor"+flag, "設定の確認: cappy doctor"+flag))
}
