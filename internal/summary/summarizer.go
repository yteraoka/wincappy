package summary

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/yteraoka/wincappy/internal/cloud"
	"github.com/yteraoka/wincappy/internal/config"
	"github.com/yteraoka/wincappy/internal/core"
	"github.com/yteraoka/wincappy/internal/l10n"
	"github.com/yteraoka/wincappy/internal/session"
	tr "github.com/yteraoka/wincappy/internal/transcript"
)

// FileName is the summary file.
const FileName = "summary.md"

// LiveBase is the base name of a live transcript (summaries use it when there is no transcript.json).
const LiveBase = "live-transcript"

// Options of a summary.
type Options struct {
	Model          string
	FallbackModel  string
	Effort         string
	MaxTokens      int
	Language       string
	Instructions   string
	Template       Template
	Force          bool
	BackupExisting bool
}

// Outcome of a summary.
type Outcome struct {
	Path     string
	UpToDate bool
}

// Summarizer writes summary.md.
type Summarizer struct {
	Store  *session.Store
	Client Client
	Opts   Options
}

// loadTranscript reads transcript.json, or live-transcript.json.
func loadTranscript(s *session.Store) (tr.Document, []byte, string, error) {
	base := "transcript"
	p := s.Path(tr.JSON.FileName(base))
	if !core.Exists(p) && core.Exists(s.Path(tr.JSON.FileName(LiveBase))) {
		base = LiveBase
		p = s.Path(tr.JSON.FileName(base))
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return tr.Document{}, nil, "", core.Usage(l10n.T("No transcription result (transcript.json): "+s.Dir, "文字起こしの結果（transcript.json）がありません: "+s.Dir),
			l10n.T("Run `wincappy transcribe "+s.Dir+"` first", "先に `wincappy transcribe "+s.Dir+"` を実行してください"))
	}
	var doc tr.Document
	if err := json.Unmarshal(data, &doc); err != nil {
		return doc, nil, "", core.Usage(l10n.T("Cannot read "+p+": "+err.Error(), p+" を読めません: "+err.Error()),
			l10n.T("Recreate it with `wincappy transcribe --force "+s.Dir+"`", "`wincappy transcribe --force "+s.Dir+"` で作り直せます"))
	}
	return doc, data, base, nil
}

// Run writes summary.md (or does nothing when a summary of the same transcript and prompt exists).
func (s *Summarizer) Run(ctx context.Context) (Outcome, error) {
	doc, data, base, err := loadTranscript(s.Store)
	if err != nil {
		return Outcome{}, err
	}
	if len(doc.Segments) == 0 {
		return Outcome{}, core.Usage(l10n.T("The transcription is empty, so there is nothing to summarize", "文字起こしの結果が空のため、要約できません"))
	}
	digest := core.SHA256Hex(data)
	out := s.Store.Path(FileName)
	system := System(s.Opts.Language, s.Opts.Instructions, s.Opts.Template)
	promptDigest := core.SHA256Hex([]byte(system))
	meta := s.Store.Meta()
	if st := meta.Summary; !s.Opts.Force && st != nil && st.State == session.JobDone && st.TranscriptDigest != nil && *st.TranscriptDigest == digest &&
		(st.PromptDigest == nil || *st.PromptDigest == promptDigest) && core.Exists(out) {
		return Outcome{Path: out, UpToDate: true}, nil
	}
	req := Request{System: system, User: User(doc, meta, nil), MaxTokens: s.Opts.MaxTokens, Effort: s.Opts.Effort}
	if err := s.Store.Update(func(m *session.Metadata) {
		st := &session.Summary{Provider: s.Client.ProviderName(), Model: s.Opts.Model, State: session.JobRunning,
			TranscriptDigest: &digest, PromptDigest: &promptDigest, UpdatedAt: session.Now()}
		if r := s.Client.Region(); r != "" {
			st.Region = &r
		}
		if !s.Opts.Template.IsBuiltin() {
			st.Prompt = &s.Opts.Template.Name
		}
		m.Summary = st
	}); err != nil {
		return Outcome{}, err
	}
	core.Log.Info(fmt.Sprintf("Summary started provider=%s model=%s segments=%d", s.Client.ProviderName(), s.Opts.Model, len(doc.Segments)))
	L := l10n.ForDocument(doc.Language)
	var notes []string
	if base == LiveBase {
		notes = append(notes, L.T("Created from the live transcription (live-transcript.json). For better accuracy, run `wincappy transcribe` and then `wincappy summarize --force`",
			"リアルタイム文字起こし（live-transcript.json）から作成しました。精度を上げるには `wincappy transcribe` の後に `wincappy summarize --force`"))
	}
	fail := func(err error) (Outcome, error) {
		msg := err.Error()
		_ = s.Store.Update(func(m *session.Metadata) {
			m.Summary.State = session.JobFailed
			m.Summary.Error = &msg
			m.Summary.UpdatedAt = session.Now()
		})
		core.Log.Error("Summary failed: " + msg)
		if ce, ok := err.(*core.Error); ok {
			return Outcome{}, ce
		}
		return Outcome{}, core.Service(l10n.T("Summary failed: "+msg, "要約に失敗しました: "+msg), Hint(err, s.Opts.Model, s.Client))
	}
	core.Console.Status(l10n.T("Summarizing with "+s.Opts.Model+"…", s.Opts.Model+" で要約しています…"))
	resp, err := s.Client.Generate(ctx, req, s.Opts.Model)
	if err == nil && resp.StopReason == "refusal" {
		if fb := s.Opts.FallbackModel; fb != "" && fb != s.Opts.Model {
			core.Log.Warn(l10n.T(s.Opts.Model+" refused to summarize. Retrying with "+fb, s.Opts.Model+" が要約を拒否しました。"+fb+" で再試行します"))
			notes = append(notes, L.T("Created with "+fb+" because "+s.Opts.Model+" refused", s.Opts.Model+" が拒否したため "+fb+" で作成"))
			resp, err = s.Client.Generate(ctx, req, fb)
		}
		if err == nil && resp.StopReason == "refusal" {
			err = core.Service(l10n.T("The model refused to summarize", "モデルが要約を拒否しました"))
		}
	}
	core.Console.ClearStatus()
	if err != nil {
		return fail(err)
	}
	if resp.Text == "" {
		e := core.Service(l10n.T("The summary response has no text (stop_reason="+resp.StopReason+")", "要約の応答に本文がありません（stop_reason="+resp.StopReason+"）"))
		if resp.StopReason == "max_tokens" {
			e.Hint = l10n.T("Increase summary.max_tokens", "summary.max_tokens を増やしてください")
		}
		return fail(e)
	}
	if resp.StopReason == "max_tokens" {
		notes = append(notes, L.T("Cut off because the output limit (max_tokens) was reached", "出力上限（max_tokens）に達したため途中で切れています"))
	}
	tmpl := ""
	if !s.Opts.Template.IsBuiltin() {
		tmpl = s.Opts.Template.Name
	}
	md := Render(resp, doc, s.Store.Meta(), s.Client.ProviderName(), notes, tmpl, nil)
	if s.Opts.BackupExisting {
		if b, _ := core.Backup([]string{out}); len(b) > 0 {
			core.Console.Println(l10n.T("Backed up the previous summary:", "以前の要約を退避しました:"))
			core.Console.Println("  " + b[0])
		}
	}
	if err := core.WriteFileAtomic(out, []byte(md)); err != nil {
		return Outcome{}, err
	}
	if err := s.Store.Update(func(m *session.Metadata) {
		m.Summary.State = session.JobDone
		m.Summary.Model = resp.Model
		m.Summary.File = session.Ptr(FileName)
		m.Summary.InputTokens = resp.InputTokens
		m.Summary.OutputTokens = resp.OutputTokens
		if resp.StopReason != "" {
			m.Summary.StopReason = &resp.StopReason
		}
		if len(notes) > 0 {
			m.Summary.Note = session.Ptr(strings.Join(notes, "; "))
		}
		m.Summary.Error = nil
		m.Summary.UpdatedAt = session.Now()
	}); err != nil {
		return Outcome{}, err
	}
	core.Log.Info("Summary finished model=" + resp.Model)
	return Outcome{Path: out}, nil
}

// Render writes summary.md in the meeting language.
func Render(resp Response, doc tr.Document, meta session.Metadata, provider string, notes []string, template string, loc *time.Location) string {
	L := l10n.ForDocument(doc.Language)
	title := meta.ID
	if meta.Name != nil && *meta.Name != "" {
		title = *meta.Name
	} else if doc.Name != nil && *doc.Name != "" {
		title = *doc.Name
	}
	lines := []string{L.T("# "+title+" summary", "# "+title+" 要約"), ""}
	started := meta.StartedAt
	if started == nil {
		started = doc.StartedAt
	}
	if started != nil {
		if t, ok := core.ParseISO8601(*started); ok {
			lines = append(lines, L.T("- Recording started: ", "- 録音開始: ")+core.LocalTime(t, loc))
		}
	}
	if d, ok := lengthMs(doc, meta); ok {
		lines = append(lines, L.T("- Length: ", "- 長さ: ")+core.HMS(d))
	}
	via := map[string]string{"vertex": "Vertex AI", "bedrock": "Amazon Bedrock"}[provider]
	if via == "" {
		via = provider
	}
	lines = append(lines, L.T("- Summary: generated automatically by "+resp.Model+" ("+via+"). Check important points in transcript.md",
		"- 要約: "+resp.Model+"（"+via+"）による自動生成です。重要な内容は transcript.md で確認してください"))
	if template != "" {
		lines = append(lines, L.T("- Template: "+template, "- テンプレート: "+template))
	}
	for _, n := range notes {
		lines = append(lines, L.T("- Note: "+n, "- 注意: "+n))
	}
	lines = append(lines, "", resp.Text, "")
	return strings.Join(lines, "\n")
}

// Hint for a failed summary.
func Hint(err error, model string, c Client) string {
	if c == nil {
		return ""
	}
	if c.ProviderName() == "local" {
		return l10n.T("Check that the local LLM server ("+c.Region()+") is running and has enough memory for "+model,
			"手元の LLM サーバー（"+c.Region()+"）が動いているか、"+model+" を動かせるだけのメモリがあるかを確認してください")
	}
	e, ok := cloud.AsAPIError(err)
	if !ok {
		return ""
	}
	if c.ProviderName() == "bedrock" {
		switch {
		case e.Status == 401:
			return l10n.T("Check your AWS credentials (for SSO, `aws sso login`). `wincappy doctor` can check them", "AWS の認証情報を確認してください（SSO なら `aws sso login`）。`wincappy doctor` で確認できます")
		case e.Status == 403:
			return l10n.T("Enable "+model+" in \"Model access\" of the Amazon Bedrock console, and check that IAM allows bedrock:InvokeModel and bedrock:InvokeModelWithResponseStream",
				"Amazon Bedrock コンソールの「モデルアクセス」で "+model+" を有効にし、IAM で bedrock:InvokeModel と bedrock:InvokeModelWithResponseStream が許可されているか確認してください")
		case e.Status == 400 && IsModelIdentifierError(e):
			id := config.BedrockModelID(model, c.Region())
			return l10n.T(id+" cannot be used. Check summary.model, summary.region (the inference profile scope) and the AWS region", id+" は使えません。summary.model と summary.region（推論プロファイルの範囲）、AWS のリージョンを確認してください")
		case e.Status == 429:
			return l10n.T("The Bedrock quota is exceeded. Run `wincappy summarize` again later", "Bedrock のクォータを超えています。時間をおいて `wincappy summarize` を再実行してください")
		}
		return ""
	}
	switch e.Status {
	case 401:
		return l10n.T("Sign in again with `gcloud auth application-default login`", "`gcloud auth application-default login` で認証し直してください")
	case 403:
		return l10n.T("Check that the Vertex AI API (aiplatform.googleapis.com) is enabled and roles/aiplatform.user is granted", "Vertex AI API の有効化（aiplatform.googleapis.com）と、roles/aiplatform.user の付与を確認してください")
	case 404:
		if config.FamilyOf(model) == config.FamilyGemini {
			return l10n.T(model+" is not available in "+c.Region()+". Check the model ID and summary.region", model+" が "+c.Region()+" で使えません。モデル ID と summary.region を確認してください")
		}
		return l10n.T(model+" is not available in "+c.Region()+". Check that Claude is enabled in Model Garden, and check summary.model / summary.region",
			model+" が "+c.Region()+" で使えません。Model Garden で Claude を有効にしているか、summary.model / summary.region を確認してください")
	case 429:
		return l10n.T("The quota on Vertex AI is exceeded. Run `wincappy summarize` again later", "Vertex AI のクォータを超えています。時間をおいて `wincappy summarize` を再実行してください")
	}
	return ""
}

// ReadInstructions reads summary.instructions_file.
func ReadInstructions(p config.Profile) (string, error) {
	if p.Summary.InstructionsFile == "" {
		return "", nil
	}
	path := core.ExpandHome(p.Summary.InstructionsFile)
	data, err := os.ReadFile(path)
	if err != nil {
		return "", core.Usage(l10n.T("Cannot read summary.instructions_file: "+path+": "+err.Error(), "summary.instructions_file を読めません: "+path+": "+err.Error()))
	}
	return string(data), nil
}
