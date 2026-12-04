package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/yteraoka/wincappy/internal/core"
	"github.com/yteraoka/wincappy/internal/l10n"
	"github.com/yteraoka/wincappy/internal/pipeline"
	"github.com/yteraoka/wincappy/internal/recorder"
	"github.com/yteraoka/wincappy/internal/screenshot"
	"github.com/yteraoka/wincappy/internal/summary"
	tr "github.com/yteraoka/wincappy/internal/transcript"
)

func levelBar(peak int16) string {
	if peak <= 0 {
		return "▯▯▯▯▯"
	}
	db := 20 * math.Log10(float64(peak)/32767)
	n := max(0, min(5, int(math.Ceil((db+60)/60*5))))
	return strings.Repeat("▮", n) + strings.Repeat("▯", 5-n)
}

func runRecord(ctx context.Context, args []string) error {
	var c common
	var apps, pids, shotTitles multi
	var summarize optBool
	fs := newFlags("record", "(--app <name> | --pid <pid> | --system) [options]")
	c.register(fs)
	fs.Var(&apps, "app", l10n.T("Record an app by executable name (Zoom.exe, ms-teams.exe, chrome.exe; aliases zoom, teams, chrome, edge ...). Repeatable",
		"実行ファイル名でアプリを録音する（Zoom.exe、ms-teams.exe、chrome.exe。別名 zoom・teams・chrome・edge など）。複数可"))
	fs.Var(&pids, "pid", l10n.T("Record a process (and its child processes) by PID. Repeatable", "PID でプロセス（と子プロセス）を録音する。複数可"))
	system := fs.Bool("system", false, l10n.T("Record all system output except this process", "このプロセスを除くシステム全体の出力を録音する"))
	noMic := fs.Bool("no-mic", false, l10n.T("Do not record the microphone", "マイクを録音しない"))
	mic := fs.String("mic", "", l10n.T("Input device (ID or part of the name from `cappy devices`; default: the default input, following changes)",
		"入力デバイス（`cappy devices` の ID か名前の一部。既定: 既定の入力で、変更に追従）"))
	muted := fs.Bool("muted", false, l10n.T("Start with the microphone muted", "マイクをミュートした状態で始める"))
	fs.Var(&shotTitles, "shot-title", l10n.T("Title pattern (regex) of the meeting window for screenshots. Repeatable", "スクリーンショットで優先する会議ウインドウのタイトル（正規表現）。複数可"))
	out := fs.String("out", "", l10n.T("Output directory (default: output_dir of the profile)", "出力先（既定: プロファイルの output_dir）"))
	name := fs.String("name", "", l10n.T("Session name", "セッション名"))
	duration := fs.String("duration", "", l10n.T("Stop automatically after this duration (90m, 1h30m, 45s)", "この時間で自動的に停止する（90m、1h30m、45s）"))
	wait := fs.Bool("wait", false, l10n.T("Wait until the target starts", "対象が起動するまで待つ"))
	transcribe := fs.Bool("transcribe", false, l10n.T("Transcribe after recording", "録音後に文字起こしする"))
	mix := fs.Bool("mix", false, l10n.T("With --transcribe: send a single mix of the two tracks", "--transcribe と一緒に: 2 トラックをミックスして送る"))
	format := fs.String("format", "md,json,srt", l10n.T("Transcript formats", "文字起こしの出力形式"))
	fs.Var(&summarize, "summarize", l10n.T("Summarize after --transcribe (default: summary.auto of the profile)", "--transcribe の後に要約する（既定: プロファイルの summary.auto）"))
	noSummarize := fs.Bool("no-summarize", false, l10n.T("Do not summarize", "要約しない"))
	sumModel := fs.String("summary-model", "", l10n.T("Model for the summary", "要約に使うモデル"))
	sumPrompt := fs.String("summary-prompt", "", l10n.T("Template for the summary", "要約のテンプレート"))
	quiet := fs.Bool("quiet", false, l10n.T("Do not show the recording notice", "録音の告知メッセージを表示しない"))
	if _, err := parse(fs, args); err != nil {
		return err
	}
	switch {
	case len(apps) == 0 && len(pids) == 0 && !*system:
		return core.Usage(l10n.T("Specify what to record with --app, --pid or --system", "録音対象を --app / --pid / --system のいずれかで指定してください"),
			l10n.T("List the candidates with `cappy apps`", "候補は `cappy apps` で確認できます"))
	case *system && (len(apps) > 0 || len(pids) > 0):
		return core.Usage(l10n.T("--system cannot be combined with --app / --pid", "--system と --app / --pid は同時に指定できません"))
	case *noMic && *mic != "":
		return core.Usage(l10n.T("--no-mic cannot be combined with --mic", "--no-mic と --mic は同時に指定できません"))
	case *noMic && *muted:
		return core.Usage(l10n.T("--no-mic cannot be combined with --muted", "--no-mic と --muted は同時に指定できません"))
	case *mix && !*transcribe:
		return core.Usage(l10n.T("--mix requires --transcribe (after recording, use `cappy transcribe --mix`)", "--mix は --transcribe と一緒に指定してください（録音後なら `cappy transcribe --mix`）"))
	case summarize.set && summarize.val && !*transcribe:
		return core.Usage(l10n.T("--summarize requires --transcribe (after recording, use `cappy transcribe --summarize`)", "--summarize は --transcribe と一緒に指定してください（録音後なら `cappy transcribe --summarize`）"))
	}
	if runtime.GOOS != "windows" {
		return core.Usage(l10n.T("cappy record runs only on Windows (transcribe, summarize and speakers work everywhere)", "cappy record は Windows でだけ動きます（transcribe・summarize・speakers はどこでも動きます）"))
	}
	p, err := c.load()
	if err != nil {
		return err
	}
	formats, err := tr.ParseFormats(*format)
	if err != nil {
		return err
	}
	titles := []string(shotTitles)
	if len(titles) == 0 {
		titles = p.WindowTitles
	}
	patterns, err := screenshot.Compile(titles)
	if err != nil {
		return core.Usage("--shot-title: " + err.Error())
	}
	wantSummary := *transcribe && !*noSummarize && (summarize.val || (!summarize.set && p.Summary.Auto))
	if wantSummary && p.SummaryProvider() != "none" {
		ref := *sumPrompt
		if ref == "" {
			ref = p.Summary.Prompt
		}
		if _, err := summary.LoadTemplate(ref, ""); err != nil {
			return err
		}
		if err := pipeline.ValidateModel(pipeline.SummaryModel(p, *sumModel), p); err != nil {
			return err
		}
	}
	o := recorder.Options{Apps: apps, System: *system, NoMic: *noMic, Mic: *mic, Muted: *muted, Name: *name, Out: *out, Patterns: patterns, Profile: p}
	for _, s := range pids {
		n, err := strconv.ParseInt(s, 10, 32)
		if err != nil || n <= 0 {
			return core.Usage(l10n.T("Invalid --pid: "+s, "--pid が不正です: "+s))
		}
		o.PIDs = append(o.PIDs, int32(n))
	}
	if *duration != "" {
		if o.MaxDuration, err = core.ParseDuration(*duration); err != nil {
			return err
		}
	}
	if !*quiet {
		core.Console.Println(l10n.T("⚠️  Tell the participants and get their consent before recording.", "⚠️  録音は参加者への告知と同意を得たうえで行ってください。"))
	}
	t, err := recorder.Resolve(o)
	var ce *core.Error
	if err != nil && *wait && errors.As(err, &ce) && ce.Code == core.ExitTargetMissing {
		core.Console.Println(l10n.T("Waiting for the target ("+t.Desc+") to start… (Ctrl-C to cancel)", "録音対象（"+t.Desc+"）の起動を待っています…（Ctrl-C で中止）"))
		for err != nil {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
			}
			t, err = recorder.Resolve(o)
		}
		core.Console.Println(l10n.T("Found the recording target", "録音対象が見つかりました"))
	}
	if err != nil {
		return err
	}
	rec, err := recorder.Start(o, t, func(e recorder.Event) { core.Console.Println(e.Message) })
	if err != nil {
		return err
	}
	dir := rec.Dir()
	core.Console.Println(l10n.T("Recording started: "+dir, "録音を開始しました: "+dir))
	var input atomic.Value
	input.Store("")
	keys := startKeys(rec, &input)
	tracks := l10n.T("Tracks: Remote (remote)", "トラック: 相手（remote）")
	if rec.HasMic() {
		tracks += l10n.T(", Me (mic)", "・自分（mic）")
	}
	help := l10n.T("  Stop: Ctrl-C", "  停止: Ctrl-C")
	if keys != nil {
		if rec.HasMic() {
			help += l10n.T("  Mic mute: Space", "  マイクのミュート: Space")
		}
		help += l10n.T("  Marker: Enter (type a label first if you like)  Screenshot: s", "  マーカー: Enter（先に文字を入力するとラベル付き）  スクリーンショット: s")
	}
	core.Console.Println(tracks + help)
	if rec.IsMuted() {
		core.Console.Println(l10n.T("🔇 The mic is muted. Unmute: Space or `cappy mic on`", "🔇 マイクはミュート中です。解除: Space か `cappy mic on`"))
	}
	go func() {
		select {
		case <-ctx.Done():
			rec.Stop("interrupt")
		case <-rec.Stopping():
		}
	}()
	tick := time.NewTicker(500 * time.Millisecond)
loop:
	for {
		select {
		case <-rec.Stopping():
			break loop
		case <-tick.C:
		}
		s := rec.Status()
		line := l10n.T("● REC ", "● 録音中 ") + core.Elapsed(s.Elapsed) + l10n.T("  remote ", "  相手 ") + levelBar(s.RemotePeak)
		if s.NoRemoteAudio {
			line += l10n.T(" ⚠️ no audio", " ⚠️ 音声なし")
		}
		if s.HasMic {
			if s.Muted {
				line += l10n.T("  mic 🔇muted", "  自分 🔇ミュート")
			} else {
				line += l10n.T("  mic ", "  自分 ") + levelBar(s.MicPeak)
			}
		}
		if s.Gaps > 0 {
			line += l10n.T(fmt.Sprintf("  gaps %d", s.Gaps), fmt.Sprintf("  欠落 %d", s.Gaps))
		}
		if v, _ := input.Load().(string); v != "" {
			line += "  ✎ " + v
		}
		core.Console.Status(line)
	}
	tick.Stop()
	if keys != nil {
		keys.restore()
	}
	core.Console.ClearStatus()
	core.Console.Println(l10n.T("Stopping the recording…", "録音を停止しています…"))
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	var skip atomic.Bool
	go func() {
		for range sig {
			if !skip.Swap(true) {
				core.Console.Println(l10n.T("Ctrl-C: skipping the conversion. Create the files to send with `cappy recover "+dir+"`",
					"Ctrl-C: 変換を省略します。送信用ファイルは `cappy recover "+dir+"` で作成できます"))
			}
		}
	}()
	res, err := rec.Wait()
	core.Console.Println(l10n.T("Recording finished: ", "録音が終了しました: ") + core.HMS(res.ElapsedMs) +
		l10n.T(fmt.Sprintf(", markers %d, screenshots %d", res.Markers, res.Shots), fmt.Sprintf("、マーカー %d、スクリーンショット %d", res.Markers, res.Shots)))
	if err != nil {
		signal.Stop(sig)
		return err
	}
	if skip.Load() {
		signal.Stop(sig)
		return nil
	}
	core.Console.Println(l10n.T("Creating the files to send (16 kHz mono)…", "送信用ファイル（16 kHz・モノラル）を作成しています…"))
	silentRemote, allSilent, err := recorder.Convert(res.Store)
	signal.Stop(sig)
	if err != nil {
		return err
	}
	for _, t := range res.Store.Meta().Tracks {
		if t.SendFile != nil {
			core.Console.Println("  " + res.Store.Path(*t.SendFile))
		}
	}
	if silentRemote {
		core.Console.Println(l10n.T("Warning: the remote track was completely silent. The recording target ("+t.Desc+") may be wrong or may not have played any audio",
			"警告: 相手側（remote）が完全に無音でした。録音対象（"+t.Desc+"）が違うか、音声が出ていなかった可能性があります"))
	}
	if !*transcribe {
		core.Console.Println(l10n.T("Transcribe: cappy transcribe "+dir, "文字起こし: cappy transcribe "+dir))
		return nil
	}
	if allSilent {
		core.Log.Warn(l10n.T("Skipped the transcription because all tracks were completely silent", "すべてのトラックが完全に無音だったため、文字起こしを省略しました"))
		core.Console.Println(l10n.T("To transcribe anyway: cappy transcribe "+dir, "それでも文字起こしする場合: cappy transcribe "+dir))
		return nil
	}
	tctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	done, err := pipeline.Transcribe(tctx, res.Store, p, pipeline.TranscribeRequest{Mix: *mix, Formats: formats})
	if err != nil {
		if tctx.Err() != nil {
			return core.Usage(l10n.T("Interrupted. Resume with `cappy transcribe "+dir+"`", "中断しました。`cappy transcribe "+dir+"` で再開できます"))
		}
		return err
	}
	if done && wantSummary {
		if err := pipeline.Summarize(tctx, res.Store, p, pipeline.SummarizeRequest{Model: *sumModel, Prompt: *sumPrompt, Explicit: summarize.set}); err != nil {
			if tctx.Err() != nil {
				return core.Usage(l10n.T("Interrupted. Create the summary with `cappy summarize "+dir+"`", "中断しました。`cappy summarize "+dir+"` で要約を作れます"))
			}
			return err
		}
	}
	return nil
}
