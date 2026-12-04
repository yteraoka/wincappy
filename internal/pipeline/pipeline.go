// Package pipeline runs the transcription, the speaker naming and the summary of a session
// (shared by the cappy CLI and the wincappy tray app).
package pipeline

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/yteraoka/wincappy/internal/cloud/aws"
	"github.com/yteraoka/wincappy/internal/cloud/azure"
	"github.com/yteraoka/wincappy/internal/cloud/google"
	"github.com/yteraoka/wincappy/internal/config"
	"github.com/yteraoka/wincappy/internal/core"
	"github.com/yteraoka/wincappy/internal/l10n"
	"github.com/yteraoka/wincappy/internal/session"
	"github.com/yteraoka/wincappy/internal/summary"
	"github.com/yteraoka/wincappy/internal/transcribe"
	tr "github.com/yteraoka/wincappy/internal/transcript"
)

// TranscribeRequest is what `transcribe` (and `record --transcribe`) asks for.
type TranscribeRequest struct {
	Provider       string
	Model          string
	Language       string
	Mix            bool
	Formats        []tr.Format
	Force          bool
	KeepRemote     bool
	BackupExisting bool
}

func needSet(v, key, profile, section string) error {
	if strings.TrimSpace(v) != "" {
		return nil
	}
	return core.Usage(l10n.T(key+" is not set", key+" が設定されていません"),
		l10n.T("Set "+key+" in [profiles."+profile+"."+section+"] of "+config.DefaultPath(), config.DefaultPath()+" の [profiles."+profile+"."+section+"] に "+key+" を書いてください"))
}

// MakeProvider creates the transcription provider and the run options.
func MakeProvider(ctx context.Context, p config.Profile, req TranscribeRequest) (transcribe.Provider, transcribe.RunOptions, error) {
	providerName := req.Provider
	if providerName == "" {
		providerName = p.Transcribe.Provider
	}
	ok := false
	for _, n := range config.Providers {
		ok = ok || n == providerName
	}
	if !ok {
		return nil, transcribe.RunOptions{}, core.Usage(l10n.T("Invalid --provider: "+providerName+" (google / aws / azure / none)", "--provider が不正です: "+providerName+"（google / aws / azure / none）"))
	}
	model := req.Model
	if model == "" && providerName == p.Transcribe.Provider {
		model = p.Transcribe.Model
	}
	svc := config.ServiceFor(providerName, model)
	if req.Model != "" && svc == config.ServiceAmazon {
		return nil, transcribe.RunOptions{}, core.Usage(l10n.T("--model can be used only with provider google or azure (Amazon Transcribe has no model to choose)", "--model は provider が google か azure のときだけ使えます（Amazon Transcribe にはモデルの選択がありません）"))
	}
	t := p.Transcribe
	opts := transcribe.RunOptions{
		Language: req.Language, Mix: req.Mix, Formats: req.Formats, Diarization: t.Diarization, WordTimestamps: t.WordTimestamps,
		MaxSpeakers: t.MaxSpeakers, Force: req.Force, BackupExisting: req.BackupExisting,
	}
	if opts.Language == "" {
		opts.Language = p.Language
	}
	tmp := p
	tmp.Transcribe.Provider, tmp.Transcribe.Model = providerName, model
	model = tmp.TranscribeModel()
	switch svc {
	case config.ServiceGemini:
		if err := needSet(p.Google.ProjectID, "project_id", p.Name, "google"); err != nil {
			return nil, opts, err
		}
		if err := needSet(p.Google.Bucket, "bucket", p.Name, "google"); err != nil {
			return nil, opts, err
		}
		auth, err := google.LoadADC(ctx, p.Google.ProjectID)
		if err != nil {
			return nil, opts, err
		}
		g, err := transcribe.NewGemini(model, tmp.GeminiLocation(), p.Google.ProjectID, p.Google.Bucket, tmp.ChunkMinutes(svc), t.CustomVocabulary, auth)
		if err != nil {
			return nil, opts, err
		}
		opts.Cleanup = p.Google.DeleteRemoteAfter && !req.KeepRemote
		opts.Location = tmp.GeminiLocation()
		return g, opts, nil
	case config.ServiceSpeech:
		return nil, opts, core.Usage(l10n.T("Speech-to-Text v2 ("+model+") is not supported by wincappy yet", "wincappy は Speech-to-Text v2（"+model+"）にまだ対応していません"),
			l10n.T("Use a gemini-* model (transcribe.model = \"gemini-3.5-transcribe\"), or provider aws / azure", "gemini-* のモデル（transcribe.model = \"gemini-3.5-transcribe\"）か、provider aws / azure を使ってください"))
	case config.ServiceAmazon:
		if err := needSet(p.AWS.Bucket, "bucket", p.Name, "aws"); err != nil {
			return nil, opts, err
		}
		s, err := aws.Load(ctx, p.AWS.Profile, p.AWS.Region)
		if err != nil {
			return nil, opts, err
		}
		a, err := transcribe.NewAmazon(s, p.AWS.Bucket, t.MaxSpeakers, t.VocabularyName, t.LanguageModel)
		if err != nil {
			return nil, opts, err
		}
		opts.Cleanup = p.AWS.DeleteRemoteAfter && !req.KeepRemote
		opts.Location = s.Region()
		return a, opts, nil
	case config.ServiceAzure:
		ep, err := azure.Endpoint(p.Azure.Endpoint, p.Azure.Region, p.Name)
		if err != nil {
			return nil, opts, err
		}
		opts.Location = strings.TrimPrefix(ep, "https://")
		return transcribe.NewAzure(model, ep, tmp.ChunkMinutes(svc), t.MaxSpeakers, t.CustomVocabulary, t.Style, azure.NewCredential(ep)), opts, nil
	}
	return nil, opts, nil
}

// Transcribe transcribes a session (provider none does nothing).
func Transcribe(ctx context.Context, store *session.Store, p config.Profile, req TranscribeRequest) (bool, error) {
	provider, opts, err := MakeProvider(ctx, p, req)
	if err != nil {
		return false, err
	}
	if provider == nil {
		core.Console.Println(l10n.T("Provider is none, so no transcription (recording only)", "プロバイダが none のため、文字起こしは行いません（録音のみ）"))
		return false, nil
	}
	if req.Mix {
		core.Console.Println(l10n.T("Note: --mix loses the distinction between you and the remote side; speakers are told apart only by the provider's diarization",
			"注意: --mix では自分と相手の区別が失われ、話者の区別はプロバイダの話者分離に頼ります"))
	}
	t := &transcribe.Transcriber{Store: store, Provider: provider, Opts: opts}
	files, err := t.Run(ctx)
	core.Console.ClearStatus()
	if err != nil {
		return false, err
	}
	if p.Speakers.Me != "" {
		if _, err := summary.ApplyNames(store, p.Speakers.Me); err != nil {
			core.Log.Warn(l10n.T("Could not apply speakers.me: "+err.Error(), "speakers.me を反映できませんでした: "+err.Error()))
		}
	}
	core.Console.Println(l10n.T("Transcription finished:", "文字起こしが完了しました:"))
	for _, f := range files {
		core.Console.Println("  " + f)
	}
	return true, nil
}

func ValidEffort(e string) error {
	if e == "" {
		return nil
	}
	for _, k := range config.Efforts {
		if k == e {
			return nil
		}
	}
	return core.Usage(l10n.T("Invalid --effort: "+e+" (low / medium / high / xhigh / max)", "--effort が不正です: "+e+"（low / medium / high / xhigh / max）"))
}

// ValidateModel checks that the model can be used with the summary provider.
func ValidateModel(model string, p config.Profile) error {
	if p.SummaryProvider() == "local" {
		if model == "" {
			return summary.NoModelError()
		}
		return nil
	}
	fam := config.FamilyOf(model)
	if fam == config.FamilyNone {
		return core.Usage(l10n.T("Invalid --model: "+model+" (a model ID starting with claude- or gemini-, or on Bedrock an ID such as moonshotai.kimi-k3.1)",
			"--model が不正です: "+model+"（claude- または gemini- で始まるモデル ID、Bedrock なら moonshotai.kimi-k3.1 のような ID）"))
	}
	if p.SummaryProvider() == "aws" && fam == config.FamilyGemini {
		return core.Usage(l10n.T("Invalid --model: "+model+" (Gemini models are not available on Bedrock)", "--model が不正です: "+model+"（Bedrock では Gemini のモデルは使えません）"))
	}
	if p.SummaryProvider() == "google" && (strings.Contains(model, "anthropic.") || fam == config.FamilyBedrockChat) {
		return core.Usage(l10n.T("Invalid --model: "+model+" (Bedrock model IDs can be used only with summary.provider = \"aws\")", "--model が不正です: "+model+"（Bedrock のモデル ID は summary.provider = \"aws\" のときだけ使えます）"))
	}
	return nil
}

// SummaryModel is the model for summaries (bedrock defaults to Claude).
func SummaryModel(p config.Profile, override string) string {
	if override != "" {
		return override
	}
	if p.Summary.Model == config.DefaultSummaryModel && p.SummaryProvider() == "aws" {
		return config.DefaultBedrockModel
	}
	return p.Summary.Model
}

type SummarizeRequest struct {
	Force          bool
	Model          string
	Effort         string
	Prompt         string
	Explicit       bool
	BackupExisting bool
}

func Summarize(ctx context.Context, store *session.Store, p config.Profile, req SummarizeRequest) error {
	if p.SummaryProvider() == "none" {
		if req.Explicit {
			core.Console.Println(l10n.T("Summary provider is none, so no summary", "要約のプロバイダが none のため、要約は行いません"))
		}
		return nil
	}
	if err := ValidEffort(req.Effort); err != nil {
		return err
	}
	model := SummaryModel(p, req.Model)
	if err := ValidateModel(model, p); err != nil {
		return err
	}
	ref := req.Prompt
	if ref == "" {
		ref = p.Summary.Prompt
	}
	tmpl, err := summary.LoadTemplate(ref, "")
	if err != nil {
		return err
	}
	client, err := summary.NewClient(ctx, p)
	if err != nil {
		return err
	}
	if p.Speakers.Auto {
		if err := InferSpeakers(ctx, store, p, client, SpeakersRequest{Quiet: true}); err != nil {
			core.Console.ClearStatus()
			if ctx.Err() != nil {
				return ctx.Err()
			}
			msg := err.Error()
			if ce := (*core.Error)(nil); errors.As(err, &ce) {
				msg = ce.Message
			}
			core.Console.Println(l10n.T("Could not name the speakers (continuing with the summary): "+msg, "話者の名前を推定できませんでした（要約は続けます）: "+msg))
		}
	}
	instr, err := summary.ReadInstructions(p)
	if err != nil {
		return err
	}
	effort := req.Effort
	if effort == "" {
		effort = p.Summary.Effort
	}
	s := &summary.Summarizer{Store: store, Client: client, Opts: summary.Options{
		Model: model, FallbackModel: p.Summary.EffectiveFallback(model), Effort: effort, MaxTokens: p.Summary.MaxTokens,
		Language: p.Language, Instructions: instr, Template: tmpl, Force: req.Force, BackupExisting: req.BackupExisting,
	}}
	out, err := s.Run(ctx)
	core.Console.ClearStatus()
	if err != nil {
		return err
	}
	if out.UpToDate {
		core.Console.Println(l10n.T("A summary of the same transcript already exists (use --force to regenerate):", "同じ文字起こしから作った要約があります（作り直すには --force）:"))
	} else {
		core.Console.Println(l10n.T("Summary created:", "要約を作成しました:"))
	}
	core.Console.Println("  " + out.Path)
	return nil
}

type SpeakersRequest struct {
	Force  bool
	Model  string
	Effort string
	Quiet  bool
}

func InferSpeakers(ctx context.Context, store *session.Store, p config.Profile, client summary.Client, req SpeakersRequest) error {
	if p.SummaryProvider() == "none" {
		return core.Usage(l10n.T("The summary provider of profile "+p.Name+" is none, so there is no model to name the speakers with", "プロファイル "+p.Name+" の要約プロバイダが none のため、話者の名前を推定するモデルがありません"),
			l10n.T("Set provider in [profiles."+p.Name+".summary], or give the names with `cappy speakers --set`", "[profiles."+p.Name+".summary] の provider を設定するか、`cappy speakers --set` で名前を指定してください"))
	}
	if err := ValidEffort(req.Effort); err != nil {
		return err
	}
	model := req.Model
	if model == "" {
		model = p.Speakers.Model
	}
	if model == "" {
		model = SummaryModel(p, "")
	}
	if err := ValidateModel(model, p); err != nil {
		return err
	}
	effort := req.Effort
	if effort == "" {
		effort = p.Speakers.Effort
	}
	if client == nil {
		c, err := summary.NewClient(ctx, p)
		if err != nil {
			return err
		}
		client = c
	}
	core.Console.Status(l10n.T("Naming the speakers ("+model+")…", "話者の名前を推定しています（"+model+"）…"))
	out, err := summary.InferSpeakers(ctx, store, client, summary.SpeakerOptions{Model: model, FallbackModel: p.Summary.EffectiveFallback(model),
		Effort: effort, MaxTokens: p.Summary.MaxTokens, Me: p.Speakers.Me, Force: req.Force})
	core.Console.ClearStatus()
	if err != nil {
		return err
	}
	switch {
	case out.NothingToName:
		if !req.Quiet {
			core.Console.Println(l10n.T("No speakers to name (the transcription has no speaker labels)", "名前を推定できる話者がいません（文字起こしに話者の区別がありません）"))
		}
		return nil
	case out.UpToDate:
		if _, err := summary.ApplyNames(store, p.Speakers.Me); err != nil {
			return err
		}
		if req.Quiet {
			return nil
		}
		core.Console.Println(l10n.T("Speakers were already named from the same transcript (use --force to infer again):", "同じ文字起こしから推定済みです（推定し直すには --force）:"))
	default:
		if _, err := summary.ApplyNames(store, p.Speakers.Me); err != nil {
			return err
		}
		core.Console.Println(l10n.T("Named the speakers:", "話者の名前を推定しました:"))
	}
	return PrintNames(store, p)
}

// PrintNames shows each speaker's name and where it comes from.
func PrintNames(store *session.Store, p config.Profile) error {
	doc, err := transcribe.LoadDocument(store.Path(tr.JSON.FileName("transcript")))
	if err != nil {
		doc, err = transcribe.LoadDocument(store.Path(tr.JSON.FileName(summary.LiveBase)))
		if err != nil {
			return err
		}
	}
	naming := tr.NewNaming(doc.Segments, l10n.ForDocument(doc.Language), nil)
	speakers := naming.Speakers(doc.Segments)
	digest := summary.SegmentsDigest(doc.Segments)
	var st *session.Speakers
	if s := store.Meta().Speakers; s != nil && s.SegmentsDigest != nil && *s.SegmentsDigest == digest {
		st = s
	}
	width := 0
	for _, sp := range speakers {
		width = max(width, utf8.RuneCountInString(sp.Label))
	}
	for _, sp := range speakers {
		var guess *session.SpeakerGuess
		manual := false
		if st != nil {
			for i := range st.Guesses {
				if st.Guesses[i].Key == sp.Key {
					guess = &st.Guesses[i]
				}
			}
			_, manual = st.Manual[sp.Key]
		}
		line := fmt.Sprintf("  %s%s  → ", sp.Label, strings.Repeat(" ", width-utf8.RuneCountInString(sp.Label)))
		if name, ok := doc.SpeakerNames[sp.Key]; ok {
			line += name
			switch {
			case manual:
				line += l10n.T("  (set by you)", "  （指定）")
			case sp.Key == string(tr.Mic) && p.Speakers.Me != "":
				line += "  (speakers.me)"
			case guess != nil:
				c := "-"
				if guess.Confidence != nil {
					c = *guess.Confidence
				}
				if guess.Evidence != nil {
					c += ": " + *guess.Evidence
				}
				line += "  (" + c + ")"
			}
		} else {
			line += l10n.T("(unknown)", "（不明）")
			switch {
			case manual:
				line += l10n.T("  (cleared by you)", "  （名前なしに指定）")
			case guess != nil && guess.Name != nil:
				ev := ""
				if guess.Evidence != nil {
					ev = "; " + *guess.Evidence
				}
				line += l10n.T("  (not used, low confidence: "+*guess.Name+ev+")", "  （確度が低いため不採用: "+*guess.Name+ev+"）")
			case guess != nil && guess.Evidence != nil:
				line += "  (" + *guess.Evidence + ")"
			}
		}
		core.Console.Println(line)
	}
	return nil
}
