package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/yteraoka/wincappy/internal/pipeline"
	"os"
	"time"

	"github.com/yteraoka/wincappy/internal/capture"
	"github.com/yteraoka/wincappy/internal/cloud/google"
	"github.com/yteraoka/wincappy/internal/config"
	"github.com/yteraoka/wincappy/internal/core"
	"github.com/yteraoka/wincappy/internal/l10n"
	"github.com/yteraoka/wincappy/internal/recorder"
	"github.com/yteraoka/wincappy/internal/summary"
	"github.com/yteraoka/wincappy/internal/transcribe"
)

type doctor struct {
	failed int
}

func (d *doctor) ok(msg string) { fmt.Println("✓ " + msg) }

func (d *doctor) warn(msg, hint string) {
	fmt.Println("⚠️  " + msg)
	if hint != "" {
		fmt.Println("   → " + hint)
	}
}

func (d *doctor) fail(msg string, err error) {
	d.failed++
	hint := ""
	if ce := (*core.Error)(nil); errors.As(err, &ce) {
		if ce.Message != "" {
			msg += ": " + ce.Message
		}
		hint = ce.Hint
	} else if err != nil {
		msg += ": " + err.Error()
	}
	fmt.Println("✗ " + msg)
	if hint != "" {
		fmt.Println("   → " + hint)
	}
}

func (d *doctor) check(msg string, err error) {
	if err != nil {
		d.fail(msg, err)
	} else {
		d.ok(msg)
	}
}

func runDoctor(ctx context.Context, args []string) error {
	fs := newFlags("doctor", "[--profile <name>]")
	var c common
	c.register(fs)
	if _, err := parse(fs, args); err != nil {
		return err
	}
	d := &doctor{}
	fmt.Println("cappy " + core.Version)
	if major, build, ok := windowsBuild(); ok {
		if major > 10 || build >= 20348 {
			d.ok(l10n.T(fmt.Sprintf("Windows build %d (app audio capture is available)", build), fmt.Sprintf("Windows build %d（アプリの音声を録音できます）", build)))
		} else {
			d.fail(l10n.T(fmt.Sprintf("Windows build %d cannot record the audio of an app", build), fmt.Sprintf("Windows build %d ではアプリの音声を録音できません", build)),
				core.Usage("", l10n.T("Windows 11, or Windows 10 build 20348 or later, is needed", "Windows 11、または Windows 10 build 20348 以降が必要です")))
		}
	} else {
		d.warn(l10n.T("Not running on Windows: recording is not available (transcription and summaries work)", "Windows 以外で実行しています。録音はできません（文字起こしと要約は使えます）"), "")
	}
	cfg, err := config.Load(c.config)
	if err != nil {
		d.fail(l10n.T("Config file", "設定ファイル"), err)
		return doctorResult(d)
	}
	if cfg.Exists {
		d.ok(l10n.T("Config file: ", "設定ファイル: ") + cfg.Path)
	} else {
		d.warn(l10n.T("No config file ("+cfg.Path+"); using the defaults", "設定ファイルがありません（"+cfg.Path+"）。既定値を使います"), l10n.T("Create one with `cappy config edit`", "`cappy config edit` で作成できます"))
	}
	for _, w := range cfg.Warnings {
		d.warn(w, "")
	}
	p, err := cfg.Profile(c.profile)
	if err != nil {
		d.fail(l10n.T("Profile", "プロファイル"), err)
		return doctorResult(d)
	}
	fmt.Println(l10n.T("Profile: ", "プロファイル: ") + p.Name)

	out := p.OutputDirectory()
	if err := core.CreatePrivateDir(out); err != nil {
		d.fail(l10n.T("Output directory "+out, "出力先 "+out), err)
	} else if free, ok := recorder.FreeBytes(out); ok {
		d.ok(l10n.T(fmt.Sprintf("Output directory %s (%d MB free)", out, free>>20), fmt.Sprintf("出力先 %s（空き %d MB）", out, free>>20)))
	} else {
		d.ok(l10n.T("Output directory ", "出力先 ") + out)
	}

	if devs, err := capture.Devices(true); err == nil {
		def := ""
		for _, dv := range devs {
			if dv.Default {
				def = dv.Name
			}
		}
		if def == "" {
			d.warn(l10n.T("No default input device (record with --no-mic, or connect a microphone)", "既定の入力デバイスがありません（--no-mic で録音するか、マイクを接続してください）"), "")
		} else {
			d.ok(l10n.T("Default input device: ", "既定の入力デバイス: ") + def)
		}
	} else if !errors.Is(err, capture.ErrUnsupported) {
		d.fail(l10n.T("Input devices", "入力デバイス"), err)
	}

	cctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	svc := p.Service()
	fmt.Println(l10n.T("Transcription: ", "文字起こし: ") + svc.DisplayName())
	if svc != config.ServiceNone {
		provider, _, err := pipeline.MakeProvider(cctx, p, pipeline.TranscribeRequest{})
		if err != nil {
			d.fail(l10n.T("Transcription settings and credentials", "文字起こしの設定と認証"), err)
		} else {
			switch pr := provider.(type) {
			case *transcribe.Gemini:
				d.ok(l10n.T("Google credentials (Application Default Credentials)", "Google の認証情報（Application Default Credentials）"))
				if auth, err := google.LoadADC(cctx, p.Google.ProjectID); err == nil {
					d.check(l10n.T("Bucket gs://", "バケット gs://")+p.Google.Bucket, auth.CheckBucket(cctx, p.Google.Bucket))
				}
				d.check(l10n.T("Gemini model ", "Gemini のモデル ")+pr.Model(), pr.CheckModel(cctx))
			case *transcribe.Amazon:
				d.check("Amazon Transcribe", pr.CheckAPI(cctx))
			case *transcribe.Azure:
				d.check("Azure Speech ("+pr.Model()+")", pr.CheckAPI(cctx))
			}
		}
	}
	sp := p.SummaryProvider()
	fmt.Println(l10n.T("Summary: ", "要約: ") + sp)
	if sp != "none" {
		model := pipeline.SummaryModel(p, "")
		if err := pipeline.ValidateModel(model, p); err != nil {
			d.fail(l10n.T("Summary model", "要約のモデル"), err)
		} else if client, err := summary.NewClient(cctx, p); err != nil {
			d.fail(l10n.T("Summary settings and credentials", "要約の設定と認証"), err)
		} else {
			d.check(l10n.T("Summary model ", "要約のモデル ")+model+" ("+client.Region()+")", client.CheckAccess(cctx, model, p.Summary.Effort))
		}
		if _, err := summary.LoadTemplate(p.Summary.Prompt, ""); err != nil {
			d.fail(l10n.T("Summary template", "要約のテンプレート"), err)
		}
		if _, err := summary.ReadInstructions(p); err != nil {
			d.fail("summary.instructions_file", err)
		}
	}
	return doctorResult(d)
}

func doctorResult(d *doctor) error {
	fmt.Println()
	if d.failed > 0 {
		fmt.Println(l10n.T(fmt.Sprintf("%d problem(s) found", d.failed), fmt.Sprintf("%d 件の問題があります", d.failed)))
		os.Exit(core.ExitService)
	}
	fmt.Println(l10n.T("No problems found", "問題は見つかりませんでした"))
	return nil
}
