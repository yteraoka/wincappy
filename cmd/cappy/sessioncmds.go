package main

import (
	"context"
	"fmt"
	"github.com/yteraoka/wincappy/internal/pipeline"
	"strings"

	"github.com/yteraoka/wincappy/internal/core"
	"github.com/yteraoka/wincappy/internal/l10n"
	"github.com/yteraoka/wincappy/internal/session"
	"github.com/yteraoka/wincappy/internal/summary"
	tr "github.com/yteraoka/wincappy/internal/transcript"
)

func openSession(dir string) (*session.Store, error) {
	s, err := session.Open(dir)
	if err != nil {
		return nil, err
	}
	core.Log.Attach(dir)
	return s, nil
}

func runTranscribe(ctx context.Context, args []string) error {
	fs := newFlags("transcribe", "[options] <session directory>")
	var c common
	c.register(fs)
	provider := fs.String("provider", "", l10n.T("google / aws / azure / none (default: transcribe.provider of the profile)", "google / aws / azure / none（既定: プロファイルの transcribe.provider）"))
	model := fs.String("model", "", l10n.T("Model (google: gemini-*; azure: MAI-Transcribe-*)", "モデル（google: gemini-*、azure: MAI-Transcribe-*）"))
	language := fs.String("language", "", l10n.T("Language, e.g. ja-JP (default: language of the profile)", "言語。例: ja-JP（既定: プロファイルの language）"))
	mix := fs.Bool("mix", false, l10n.T("Send a single mix of the two tracks", "2 トラックをミックスして送る"))
	format := fs.String("format", "md,json,srt", l10n.T("Output formats", "出力形式"))
	force := fs.Bool("force", false, l10n.T("Discard existing jobs and start over", "既存のジョブを破棄してやり直す"))
	keep := fs.Bool("keep-remote", false, l10n.T("Keep the audio and results in the bucket", "バケットの音声と結果を残す"))
	var summarize optBool
	fs.Var(&summarize, "summarize", l10n.T("Then summarize (default: summary.auto of the profile)", "続けて要約する（既定: プロファイルの summary.auto）"))
	noSummarize := fs.Bool("no-summarize", false, l10n.T("Do not summarize", "要約しない"))
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	dir, err := sessionDir(pos, "transcribe")
	if err != nil {
		return err
	}
	p, err := c.load()
	if err != nil {
		return err
	}
	formats, err := tr.ParseFormats(*format)
	if err != nil {
		return err
	}
	store, err := openSession(dir)
	if err != nil {
		return err
	}
	done, err := pipeline.Transcribe(ctx, store, p, pipeline.TranscribeRequest{Provider: *provider, Model: *model, Language: *language, Mix: *mix,
		Formats: formats, Force: *force, KeepRemote: *keep})
	if err != nil {
		if ctx.Err() != nil {
			return core.Usage(l10n.T("Interrupted. Resume with `cappy transcribe "+dir+"`", "中断しました。`cappy transcribe "+dir+"` で再開できます"))
		}
		return err
	}
	auto := p.Summary.Auto
	if summarize.set {
		auto = summarize.val
	}
	if done && auto && !*noSummarize {
		return pipeline.Summarize(ctx, store, p, pipeline.SummarizeRequest{Explicit: summarize.set})
	}
	return nil
}

func runSummarize(ctx context.Context, args []string) error {
	fs := newFlags("summarize", "[options] <session directory>")
	var c common
	c.register(fs)
	model := fs.String("model", "", l10n.T("Model (default: summary.model of the profile)", "モデル（既定: プロファイルの summary.model）"))
	effort := fs.String("effort", "", "low / medium / high / xhigh / max")
	force := fs.Bool("force", false, l10n.T("Regenerate even if a summary of the same transcript and prompt exists", "同じ文字起こしとプロンプトの要約があっても作り直す"))
	prompt := fs.String("prompt", "", l10n.T("Template (a name in prompts/ or a path)", "テンプレート（prompts/ の名前かパス）"))
	printPrompt := fs.Bool("print-prompt", false, l10n.T("Print the template and exit", "テンプレートを表示して終了する"))
	printSystem := fs.Bool("print-system-prompt", false, l10n.T("Print the whole prompt that would be sent and exit", "送るプロンプト全体を表示して終了する"))
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	p, err := c.load()
	if err != nil {
		return err
	}
	ref := *prompt
	if ref == "" {
		ref = p.Summary.Prompt
	}
	if *printPrompt {
		t, err := summary.LoadTemplate(ref, "")
		if err != nil {
			return err
		}
		if t.Body != nil {
			fmt.Print(*t.Body)
		} else {
			fmt.Println(summary.BuiltinBody(l10n.ForDocument(p.Language)))
		}
		return nil
	}
	if *printSystem {
		t, err := summary.LoadTemplate(ref, "")
		if err != nil {
			return err
		}
		instr, err := summary.ReadInstructions(p)
		if err != nil {
			return err
		}
		lang := p.Language
		if len(pos) == 1 {
			dir, err := sessionDir(pos, "summarize")
			if err != nil {
				return err
			}
			if s, err := session.Open(dir); err == nil && s.Meta().Transcription != nil {
				lang = s.Meta().Transcription.Language
			}
		}
		fmt.Println(summary.System(lang, instr, t))
		return nil
	}
	dir, err := sessionDir(pos, "summarize")
	if err != nil {
		return err
	}
	store, err := openSession(dir)
	if err != nil {
		return err
	}
	if p.SummaryProvider() == "none" {
		return core.Usage(l10n.T("The summary provider of profile "+p.Name+" is none", "プロファイル "+p.Name+" の要約プロバイダが none です"),
			l10n.T("Set provider in [profiles."+p.Name+".summary]", "[profiles."+p.Name+".summary] の provider を設定してください"))
	}
	return pipeline.Summarize(ctx, store, p, pipeline.SummarizeRequest{Force: *force, Model: *model, Effort: *effort, Prompt: *prompt, Explicit: true})
}

func runSpeakers(ctx context.Context, args []string) error {
	fs := newFlags("speakers", "[options] <session directory>")
	var c common
	c.register(fs)
	var set, unset multi
	fs.Var(&set, "set", l10n.T("Give a name: \"<label>=<name>\" (repeatable)", "名前を指定する: \"<ラベル>=<名前>\"（複数可）"))
	fs.Var(&unset, "unset", l10n.T("Drop a name given with --set (repeatable)", "--set で指定した名前を取り消す（複数可）"))
	clear := fs.Bool("clear", false, l10n.T("Remove all names", "すべての名前を消す"))
	list := fs.Bool("list", false, l10n.T("Show the current names", "いまの名前を表示する"))
	force := fs.Bool("force", false, l10n.T("Infer again", "推定し直す"))
	model := fs.String("model", "", l10n.T("Model (default: speakers.model or summary.model)", "モデル（既定: speakers.model か summary.model）"))
	effort := fs.String("effort", "", "low / medium / high / xhigh / max")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	dir, err := sessionDir(pos, "speakers")
	if err != nil {
		return err
	}
	p, err := c.load()
	if err != nil {
		return err
	}
	store, err := openSession(dir)
	if err != nil {
		return err
	}
	switch {
	case *list:
		return pipeline.PrintNames(store, p)
	case *clear:
		if err := summary.ClearNames(store); err != nil {
			return err
		}
		if _, err := summary.ApplyNames(store, ""); err != nil {
			return err
		}
		core.Console.Println(l10n.T("Removed all speaker names", "話者の名前をすべて消しました"))
		return nil
	case len(set) > 0 || len(unset) > 0:
		var as []summary.Assignment
		for _, s := range set {
			k, v, ok := strings.Cut(s, "=")
			if !ok || strings.TrimSpace(k) == "" {
				return core.Usage(l10n.T("Invalid --set: "+s+" (\"<label>=<name>\")", "--set が不正です: "+s+"（\"<ラベル>=<名前>\"）"))
			}
			as = append(as, summary.Assignment{Label: k, Name: session.Ptr(v)})
		}
		for _, u := range unset {
			as = append(as, summary.Assignment{Label: u})
		}
		if err := summary.SetManual(store, as); err != nil {
			return err
		}
		if _, err := summary.ApplyNames(store, p.Speakers.Me); err != nil {
			return err
		}
		core.Console.Println(l10n.T("Updated the speaker names:", "話者の名前を更新しました:"))
		return pipeline.PrintNames(store, p)
	}
	return pipeline.InferSpeakers(ctx, store, p, nil, pipeline.SpeakersRequest{Force: *force, Model: *model, Effort: *effort})
}

func runRecover(_ context.Context, args []string) error {
	fs := newFlags("recover", "<session directory>")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	dir, err := sessionDir(pos, "recover")
	if err != nil {
		return err
	}
	core.Log.Attach(dir)
	rep, err := session.Recover(dir)
	if err != nil {
		return err
	}
	if rep.RebuiltSessionJSON {
		core.Console.Println(l10n.T("Recreated session.json", "session.json を作り直しました"))
	}
	for _, f := range rep.RepairedFiles {
		core.Console.Println(l10n.T("Repaired: ", "修復しました: ") + f)
	}
	for id, d := range rep.Durations {
		core.Console.Println(fmt.Sprintf("  %s: %s", tr.TrackID(id).DisplayName(), core.HMS(d)))
	}
	core.Console.Println(l10n.T("Created the files to send. Transcribe: cappy transcribe "+dir, "送信用ファイルを作成しました。文字起こし: cappy transcribe "+dir))
	return nil
}
