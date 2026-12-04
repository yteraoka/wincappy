package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/yteraoka/wincappy/internal/audio"
	"github.com/yteraoka/wincappy/internal/capture"
	"github.com/yteraoka/wincappy/internal/config"
	"github.com/yteraoka/wincappy/internal/control"
	"github.com/yteraoka/wincappy/internal/core"
	"github.com/yteraoka/wincappy/internal/l10n"
	"github.com/yteraoka/wincappy/internal/screenshot"
	"github.com/yteraoka/wincappy/internal/session"
	"github.com/yteraoka/wincappy/internal/summary"
	tr "github.com/yteraoka/wincappy/internal/transcript"
)

// remoteWarnAfter: warn when the remote side has been silent this long since the start.
const remoteWarnAfter = time.Minute

type recordOptions struct {
	apps, pids, shotTitles            multi
	system, noMic, muted, wait, quiet bool
	mic, name, out, duration, format  string
	transcribe, mix, noSummarize      bool
	summarize                         optBool
	summaryModel, summaryPrompt       string
	common                            common
}

// target is what was resolved from --app / --pid / --system.
type target struct {
	roots  []int32
	system bool
	desc   string
}

func describeTargets(o *recordOptions) string {
	var parts []string
	for _, a := range o.apps {
		parts = append(parts, strings.Join(capture.ExeNames(a), "|"))
	}
	for _, p := range o.pids {
		parts = append(parts, "pid "+p)
	}
	if o.system {
		parts = append(parts, l10n.T("system", "システム全体"))
	}
	return strings.Join(parts, ", ")
}

func resolveTargets(o *recordOptions) (target, error) {
	t := target{system: o.system, desc: describeTargets(o)}
	if o.system {
		return t, nil
	}
	procs, err := capture.Processes()
	if err != nil {
		return t, core.IO(l10n.T("Cannot list the processes: "+err.Error(), "プロセスの一覧を取得できません: "+err.Error()))
	}
	t.roots = capture.Roots(procs, o.apps)
	alive := map[int32]bool{}
	for _, p := range procs {
		alive[p.PID] = true
	}
	for _, s := range o.pids {
		n, err := strconv.Atoi(s)
		if err != nil || n <= 0 {
			return t, core.Usage(l10n.T("Invalid --pid: "+s, "--pid が不正です: "+s))
		}
		if !alive[int32(n)] {
			return t, core.TargetMissing(l10n.T("No process with PID "+s, "PID "+s+" のプロセスがありません"))
		}
		t.roots = append(t.roots, int32(n))
	}
	if len(t.roots) == 0 {
		return t, core.TargetMissing(l10n.T("The recording target is not running: "+t.desc, "録音対象が起動していません: "+t.desc),
			l10n.T("Check the name with `wincappy apps`, or use --wait to wait for it", "`wincappy apps` で名前を確認するか、--wait で起動を待てます"))
	}
	return t, nil
}

func runRecord(ctx context.Context, args []string) error {
	o := &recordOptions{}
	fs := newFlags("record", "(--app <name> | --pid <pid> | --system) [options]")
	o.common.register(fs)
	fs.Var(&o.apps, "app", l10n.T("Record an app by executable name (Zoom.exe, ms-teams.exe, chrome.exe; aliases zoom, teams, chrome, edge ...). Repeatable",
		"実行ファイル名でアプリを録音する（Zoom.exe、ms-teams.exe、chrome.exe。別名 zoom・teams・chrome・edge など）。複数可"))
	fs.Var(&o.pids, "pid", l10n.T("Record a process (and its child processes) by PID. Repeatable", "PID でプロセス（と子プロセス）を録音する。複数可"))
	fs.BoolVar(&o.system, "system", false, l10n.T("Record all system output except wincappy itself", "wincappy 自身を除くシステム全体の出力を録音する"))
	fs.BoolVar(&o.noMic, "no-mic", false, l10n.T("Do not record the microphone", "マイクを録音しない"))
	fs.StringVar(&o.mic, "mic", "", l10n.T("Input device (ID or part of the name from `wincappy devices`; default: the default input, following changes)",
		"入力デバイス（`wincappy devices` の ID か名前の一部。既定: 既定の入力で、変更に追従）"))
	fs.BoolVar(&o.muted, "muted", false, l10n.T("Start with the microphone muted", "マイクをミュートした状態で始める"))
	fs.Var(&o.shotTitles, "shot-title", l10n.T("Title pattern (regex) of the meeting window for screenshots. Repeatable", "スクリーンショットで優先する会議ウインドウのタイトル（正規表現）。複数可"))
	fs.StringVar(&o.out, "out", "", l10n.T("Output directory (default: output_dir of the profile)", "出力先（既定: プロファイルの output_dir）"))
	fs.StringVar(&o.name, "name", "", l10n.T("Session name", "セッション名"))
	fs.StringVar(&o.duration, "duration", "", l10n.T("Stop automatically after this duration (90m, 1h30m, 45s)", "この時間で自動的に停止する（90m、1h30m、45s）"))
	fs.BoolVar(&o.wait, "wait", false, l10n.T("Wait until the target starts", "対象が起動するまで待つ"))
	fs.BoolVar(&o.transcribe, "transcribe", false, l10n.T("Transcribe after recording", "録音後に文字起こしする"))
	fs.BoolVar(&o.mix, "mix", false, l10n.T("With --transcribe: send a single mix of the two tracks", "--transcribe と一緒に: 2 トラックをミックスして送る"))
	fs.StringVar(&o.format, "format", "md,json,srt", l10n.T("Transcript formats", "文字起こしの出力形式"))
	fs.Var(&o.summarize, "summarize", l10n.T("Summarize after --transcribe (default: summary.auto of the profile)", "--transcribe の後に要約する（既定: プロファイルの summary.auto）"))
	fs.BoolVar(&o.noSummarize, "no-summarize", false, l10n.T("Do not summarize", "要約しない"))
	fs.StringVar(&o.summaryModel, "summary-model", "", l10n.T("Model for the summary", "要約に使うモデル"))
	fs.StringVar(&o.summaryPrompt, "summary-prompt", "", l10n.T("Template for the summary", "要約のテンプレート"))
	fs.BoolVar(&o.quiet, "quiet", false, l10n.T("Do not show the recording notice", "録音の告知メッセージを表示しない"))
	if _, err := parse(fs, args); err != nil {
		return err
	}
	switch {
	case len(o.apps) == 0 && len(o.pids) == 0 && !o.system:
		return core.Usage(l10n.T("Specify what to record with --app, --pid or --system", "録音対象を --app / --pid / --system のいずれかで指定してください"),
			l10n.T("List the candidates with `wincappy apps`", "候補は `wincappy apps` で確認できます"))
	case o.system && (len(o.apps) > 0 || len(o.pids) > 0):
		return core.Usage(l10n.T("--system cannot be combined with --app / --pid", "--system と --app / --pid は同時に指定できません"))
	case o.noMic && o.mic != "":
		return core.Usage(l10n.T("--no-mic cannot be combined with --mic", "--no-mic と --mic は同時に指定できません"))
	case o.noMic && o.muted:
		return core.Usage(l10n.T("--no-mic cannot be combined with --muted", "--no-mic と --muted は同時に指定できません"))
	case o.mix && !o.transcribe:
		return core.Usage(l10n.T("--mix requires --transcribe (after recording, use `wincappy transcribe --mix`)", "--mix は --transcribe と一緒に指定してください（録音後なら `wincappy transcribe --mix`）"))
	case o.summarize.set && o.summarize.val && !o.transcribe:
		return core.Usage(l10n.T("--summarize requires --transcribe (after recording, use `wincappy transcribe --summarize`)", "--summarize は --transcribe と一緒に指定してください（録音後なら `wincappy transcribe --summarize`）"))
	}
	if runtime.GOOS != "windows" {
		return core.Usage(l10n.T("wincappy record runs only on Windows (transcribe, summarize and speakers work everywhere)", "wincappy record は Windows でだけ動きます（transcribe・summarize・speakers はどこでも動きます）"))
	}
	p, err := o.common.load()
	if err != nil {
		return err
	}
	formats, err := tr.ParseFormats(o.format)
	if err != nil {
		return err
	}
	titles := []string(o.shotTitles)
	if len(titles) == 0 {
		titles = p.WindowTitles
	}
	patterns, err := screenshot.Compile(titles)
	if err != nil {
		return core.Usage("--shot-title: " + err.Error())
	}
	wantSummary := o.transcribe && !o.noSummarize && (o.summarize.val || (!o.summarize.set && p.Summary.Auto))
	if wantSummary {
		ref := o.summaryPrompt
		if ref == "" {
			ref = p.Summary.Prompt
		}
		if _, err := summary.LoadTemplate(ref, ""); err != nil {
			return err
		}
		if err := validateModel(summaryModel(p, o.summaryModel), p); err != nil && p.SummaryProvider() != "none" {
			return err
		}
	}
	var maxDuration time.Duration
	if o.duration != "" {
		if maxDuration, err = core.ParseDuration(o.duration); err != nil {
			return err
		}
	}
	if !o.quiet {
		core.Console.Println(l10n.T("⚠️  Tell the participants and get their consent before recording.", "⚠️  録音は参加者への告知と同意を得たうえで行ってください。"))
	}
	t, err := resolveTargets(o)
	var ce *core.Error
	if err != nil && o.wait && errors.As(err, &ce) && ce.Code == core.ExitTargetMissing {
		core.Console.Println(l10n.T("Waiting for the target ("+t.desc+") to start… (Ctrl-C to cancel)", "録音対象（"+t.desc+"）の起動を待っています…（Ctrl-C で中止）"))
		for err != nil {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
			}
			t, err = resolveTargets(o)
		}
		core.Console.Println(l10n.T("Found the recording target", "録音対象が見つかりました"))
	}
	if err != nil {
		return err
	}
	r := &recording{o: o, p: p, t: t, patterns: patterns, formats: formats, maxDuration: maxDuration, wantSummary: wantSummary}
	return r.run(ctx)
}

// recording is one run of `record`.
type recording struct {
	o           *recordOptions
	p           config.Profile
	t           target
	patterns    []*regexp.Regexp
	formats     []tr.Format
	maxDuration time.Duration
	wantSummary bool

	store    *session.Store
	rec      *capture.Recorder
	writers  []*audio.Writer
	hasMic   bool
	muted    atomic.Bool
	ctl      *control.Server
	shotMu   sync.Mutex
	shotPrev uintptr
	shots    int
	gaps     map[string]int64
	nGaps    atomic.Int32
	stopCh   chan string
	stopOnce sync.Once
	input    atomic.Value // string being typed
}

func (r *recording) stop(reason string) {
	r.stopOnce.Do(func() { r.stopCh <- reason })
}

func (r *recording) open(dir string) error {
	capture.Init()
	var tracks []*capture.TrackRecorder
	remote, err := audio.Create(filepath.Join(dir, session.OriginalFileName(tr.Remote)), capture.Format)
	if err != nil {
		return core.IO(err.Error())
	}
	r.writers = append(r.writers, remote)
	rt := &capture.TrackRecorder{Name: string(tr.Remote), Writer: remote}
	if r.t.system {
		st, err := capture.OpenLoopback(int32(os.Getpid()), true)
		if err != nil {
			return loopbackError(err)
		}
		rt.Sources = append(rt.Sources, &capture.Source{Name: "system", Stream: st})
	}
	for _, pid := range r.t.roots {
		st, err := capture.OpenLoopback(pid, false)
		if err != nil {
			return loopbackError(err)
		}
		rt.Sources = append(rt.Sources, &capture.Source{Name: fmt.Sprintf("pid %d", pid), Stream: st})
	}
	tracks = append(tracks, rt)
	var micTrack *session.Track
	if !r.o.noMic {
		m, err := capture.OpenMic(r.o.mic)
		if err != nil {
			return core.Permission(l10n.T("Cannot open the microphone: "+err.Error(), "マイクを開けません: "+err.Error()),
				l10n.T("Allow microphone access for desktop apps in Settings > Privacy & security > Microphone, or record with --no-mic",
					"設定 > プライバシーとセキュリティ > マイク で「デスクトップ アプリがマイクにアクセスできるようにする」をオンにするか、--no-mic で録音してください"))
		}
		w, err := audio.Create(filepath.Join(dir, session.OriginalFileName(tr.Mic)), capture.Format)
		if err != nil {
			m.Stream.Close()
			return core.IO(err.Error())
		}
		r.writers = append(r.writers, w)
		want := r.o.mic
		tracks = append(tracks, &capture.TrackRecorder{Name: string(tr.Mic), Writer: w, Mute: r.muted.Load,
			Sources: []*capture.Source{{Name: m.Name, Stream: m.Stream, Reopen: func() (capture.Stream, error) {
				m, err := capture.OpenMic(want)
				if err != nil {
					return nil, err
				}
				return m.Stream, nil
			}}}})
		r.hasMic = true
		micTrack = &session.Track{ID: tr.Mic, File: session.OriginalFileName(tr.Mic), SampleRate: float64(capture.Format.SampleRate),
			Channels: capture.Format.Channels, DeviceUID: session.Ptr(m.ID), DeviceName: session.Ptr(m.Name)}
	}
	r.rec = &capture.Recorder{Tracks: tracks, Clock: capture.Clock, OnEvent: r.onEvent}
	return r.store.Update(func(m *session.Metadata) {
		m.Tracks = append(m.Tracks, session.Track{ID: tr.Remote, File: session.OriginalFileName(tr.Remote), SampleRate: float64(capture.Format.SampleRate), Channels: capture.Format.Channels})
		if micTrack != nil {
			m.Tracks = append(m.Tracks, *micTrack)
		}
	})
}

func loopbackError(err error) error {
	if errors.Is(err, capture.ErrLoopbackUnsupported) {
		return core.Usage(l10n.T("This Windows cannot record the audio of an app: ", "この Windows ではアプリの音声を録音できません: ")+err.Error(),
			l10n.T("Update Windows (Windows 11, or Windows 10 build 20348 or later)", "Windows を更新してください（Windows 11、または Windows 10 build 20348 以降）"))
	}
	if errors.Is(err, capture.ErrUnsupported) {
		return core.Usage(err.Error())
	}
	return core.Service(l10n.T("Cannot start recording the app's audio: "+err.Error(), "アプリの音声の録音を開始できません: "+err.Error()))
}

func (r *recording) onEvent(e capture.Event) {
	atMs := e.AtFrame * 1000 / int64(capture.Format.SampleRate)
	key := e.Track + "/" + e.Source
	switch e.Kind {
	case "lost":
		r.gaps[key] = atMs
		core.Log.Warn(l10n.T(fmt.Sprintf("Lost the %s device (%s): %v. Recording silence until it comes back", e.Track, e.Source, e.Err),
			fmt.Sprintf("%s のデバイス（%s）が使えなくなりました: %v。戻るまで無音を記録します", e.Track, e.Source, e.Err)))
	case "restored":
		start, ok := r.gaps[key]
		if !ok {
			return
		}
		delete(r.gaps, key)
		r.nGaps.Add(1)
		_ = r.store.Update(func(m *session.Metadata) {
			m.Gaps = append(m.Gaps, session.Gap{StartMs: start, EndMs: atMs, Reason: "device_lost"})
		})
		core.Log.Info(l10n.T("The "+e.Track+" device is back", e.Track+" のデバイスが戻りました"))
	case "ended":
		core.Log.Warn(l10n.T(fmt.Sprintf("Capturing %s (%s) ended: %v", e.Track, e.Source, e.Err), fmt.Sprintf("%s（%s）の取り込みが終わりました: %v", e.Track, e.Source, e.Err)))
	}
}

func (r *recording) setMuted(m bool) {
	if !r.hasMic || r.muted.Load() == m {
		return
	}
	r.muted.Store(m)
	at := r.rec.ElapsedMs()
	_ = r.store.Update(func(meta *session.Metadata) { meta.MicMutes = session.ApplyMute(meta.MicMutes, m, at) })
	if r.ctl != nil {
		r.ctl.SetMuted(m)
	}
	if m {
		core.Console.Println(l10n.T("🔇 Mic muted ("+core.HMS(at)+")", "🔇 マイクをミュートしました（"+core.HMS(at)+"）"))
	} else {
		core.Console.Println(l10n.T("🎙  Mic unmuted ("+core.HMS(at)+")", "🎙  マイクのミュートを解除しました（"+core.HMS(at)+"）"))
	}
}

// takeShot captures the target's window into screenshots/.
func (r *recording) takeShot() (string, error) {
	r.shotMu.Lock()
	defer r.shotMu.Unlock()
	at := r.rec.ElapsedMs()
	var pids map[int32]bool
	if !r.t.system {
		procs, err := capture.Processes()
		if err != nil {
			return "", err
		}
		pids = capture.Tree(procs, r.t.roots)
	}
	name := screenshot.FileName(r.shots+1, at)
	path := filepath.Join(r.store.Dir, screenshot.Dir, name)
	res, err := screenshot.Take(path, pids, r.patterns, r.shotPrev)
	if err != nil {
		core.Log.Warn(l10n.T("Screenshot failed: "+err.Error(), "スクリーンショットを撮れませんでした: "+err.Error()))
		return "", err
	}
	r.shots++
	r.shotPrev = res.Window.Handle
	shot := session.Screenshot{AtMs: at, File: screenshot.Dir + "/" + name}
	what := l10n.T("whole screen", "画面全体")
	if !res.Screen {
		procs, _ := capture.Processes()
		for _, p := range procs {
			if p.PID == res.Window.PID {
				shot.App = session.Ptr(p.Exe)
			}
		}
		shot.Title = session.Ptr(res.Window.Title)
		what = res.Window.Title
		if shot.App != nil {
			what = *shot.App + ": " + what
		}
	}
	_ = r.store.Update(func(m *session.Metadata) { m.Screenshots = append(m.Screenshots, shot) })
	msg := l10n.T("📷 Screenshot "+strconv.Itoa(r.shots)+" ("+core.HMS(at)+", "+what+"): "+path, "📷 スクリーンショット "+strconv.Itoa(r.shots)+"（"+core.HMS(at)+"、"+what+"）: "+path)
	if res.Fallback {
		msg += l10n.T(" (no window title matched a meeting pattern; captured the front-most window)", "（会議のタイトルに一致するウインドウがないため、最前面のウインドウを撮りました）")
	}
	core.Console.Println(msg)
	return path, nil
}

func (r *recording) addMarker(label string) {
	at := r.rec.ElapsedMs()
	var lp *string
	if strings.TrimSpace(label) != "" {
		lp = session.Ptr(strings.TrimSpace(label))
	}
	n := 0
	_ = r.store.Update(func(m *session.Metadata) {
		m.Markers = append(m.Markers, session.Marker{AtMs: at, Label: lp})
		n = len(m.Markers)
	})
	suffix := ""
	if lp != nil {
		suffix = ": " + *lp
	}
	core.Console.Println(l10n.T(fmt.Sprintf("Marker %d added (%s)%s", n, core.HMS(at), suffix), fmt.Sprintf("マーカー %d を記録しました（%s）%s", n, core.HMS(at), suffix)))
}

func (r *recording) handle(c control.Command) control.Reply {
	switch c.Cmd {
	case "mic":
		if !r.hasMic {
			return control.Reply{Message: l10n.T("This recording has no microphone (--no-mic)", "この録音はマイクを録音していません（--no-mic）")}
		}
		switch c.Arg {
		case "on":
			r.setMuted(false)
		case "off":
			r.setMuted(true)
		case "toggle":
			r.setMuted(!r.muted.Load())
		}
		return control.Reply{OK: true, Muted: r.muted.Load()}
	case "shot":
		path, err := r.takeShot()
		if err != nil {
			return control.Reply{Message: err.Error()}
		}
		return control.Reply{OK: true, Message: path}
	}
	return control.Reply{Message: "unknown command: " + c.Cmd}
}

func levelBar(peak int16) string {
	if peak <= 0 {
		return "▯▯▯▯▯"
	}
	db := 20 * math.Log10(float64(peak)/32767)
	n := max(0, min(5, int(math.Ceil((db+60)/60*5))))
	return strings.Repeat("▮", n) + strings.Repeat("▯", 5-n)
}

func (r *recording) run(ctx context.Context) error {
	o, p := r.o, r.p
	parent := p.OutputDirectory()
	if o.out != "" {
		parent = core.ExpandHome(o.out)
	}
	start := time.Now()
	dir, err := session.CreateDirectory(parent, start, o.name)
	if err != nil {
		return core.IO(l10n.T("Cannot create the session directory: "+parent+": "+err.Error(), "セッションディレクトリを作成できません: "+parent+": "+err.Error()))
	}
	var name *string
	if o.name != "" {
		name = &o.name
	}
	meta := session.NewMetadata(uuid.NewString(), name)
	meta.Profile = session.Ptr(p.Name)
	meta.StartedAt = session.Ptr(core.ISO8601(start))
	switch {
	case r.t.system:
		meta.Targets = append(meta.Targets, session.Target{Kind: "system"})
	default:
		for _, a := range o.apps {
			meta.Targets = append(meta.Targets, session.Target{Kind: "app", App: session.Ptr(strings.Join(capture.ExeNames(a), "|")), MatchedPIDs: r.t.roots})
		}
		for _, s := range o.pids {
			n, _ := strconv.Atoi(s)
			meta.Targets = append(meta.Targets, session.Target{Kind: "pid", PID: session.Ptr(int32(n))})
		}
	}
	r.store = session.NewStore(dir, meta)
	if err := r.store.Save(); err != nil {
		return err
	}
	core.Log.Attach(dir)
	core.Log.Info(fmt.Sprintf("wincappy %s record started session=%s targets=%s", core.Version, meta.ID, r.t.desc))
	r.gaps = map[string]int64{}
	r.stopCh = make(chan string, 1)
	if err := r.open(dir); err != nil {
		for _, w := range r.writers {
			w.Close()
		}
		core.Log.Close()
		os.RemoveAll(dir)
		return err
	}
	if o.muted {
		r.muted.Store(true)
	}
	r.rec.Start()
	if o.muted {
		_ = r.store.Update(func(m *session.Metadata) { m.MicMutes = session.ApplyMute(m.MicMutes, true, 0) })
	}
	r.ctl, err = control.Serve(control.Info{Dir: dir, Name: o.name, StartedAt: core.ISO8601(start), Muted: o.muted, Mic: r.hasMic}, r.handle)
	if err != nil {
		core.Log.Warn(l10n.T("`wincappy mic` / `wincappy shot` will not work: "+err.Error(), "`wincappy mic` / `wincappy shot` は使えません: "+err.Error()))
	}
	core.Console.Println(l10n.T("Recording started: "+dir, "録音を開始しました: "+dir))
	keys := startKeys(r)
	tracks := l10n.T("Tracks: Remote (remote)", "トラック: 相手（remote）")
	if r.hasMic {
		tracks += l10n.T(", Me (mic)", "・自分（mic）")
	}
	help := l10n.T("  Stop: Ctrl-C", "  停止: Ctrl-C")
	if keys != nil {
		if r.hasMic {
			help += l10n.T("  Mic mute: Space", "  マイクのミュート: Space")
		}
		help += l10n.T("  Marker: Enter (type a label first if you like)  Screenshot: s", "  マーカー: Enter（先に文字を入力するとラベル付き）  スクリーンショット: s")
	}
	core.Console.Println(tracks + help)
	if r.muted.Load() {
		core.Console.Println(l10n.T("🔇 The mic is muted. Unmute: Space or `wincappy mic on`", "🔇 マイクはミュート中です。解除: Space か `wincappy mic on`"))
	}
	if r.maxDuration > 0 {
		time.AfterFunc(r.maxDuration, func() { r.stop("duration") })
	}
	go func() {
		<-ctx.Done()
		r.stop("interrupt")
	}()
	statusDone := make(chan struct{})
	go r.statusLoop(statusDone, dir)
	reason := <-r.stopCh
	close(statusDone)
	if keys != nil {
		keys.restore()
	}
	core.Console.ClearStatus()
	core.Console.Println(l10n.T("Stopping the recording…", "録音を停止しています…"))
	// a second Ctrl-C from here on exits after the files are finalized
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	var skip atomic.Bool
	go func() {
		for range sig {
			if skip.Swap(true) {
				continue
			}
			core.Console.Println(l10n.T("Ctrl-C: skipping the conversion. Create the files to send with `wincappy recover "+dir+"`",
				"Ctrl-C: 変換を省略します。送信用ファイルは `wincappy recover "+dir+"` で作成できます"))
		}
	}()
	defer signal.Stop(sig)
	r.rec.Stop()
	if r.ctl != nil {
		r.ctl.Close()
	}
	end := time.Now()
	var closeErr error
	frames := map[tr.TrackID]int64{}
	for i, w := range r.writers {
		frames[tr.TrackID(r.rec.Tracks[i].Name)] = w.Frames()
		if err := w.Close(); err != nil && closeErr == nil {
			closeErr = err
		}
	}
	elapsed := r.rec.ElapsedMs()
	_ = r.store.Update(func(m *session.Metadata) {
		m.EndedAt = session.Ptr(core.ISO8601(end))
		m.Recording.State = session.StateFinalized
		m.Recording.StopReason = session.Ptr(reason)
		m.MicMutes = session.ApplyMute(m.MicMutes, false, elapsed)
		for i := range m.Tracks {
			if f, ok := frames[m.Tracks[i].ID]; ok {
				m.Tracks[i].Frames = session.Ptr(f)
				m.Tracks[i].DurationMs = session.Ptr(f * 1000 / int64(capture.Format.SampleRate))
			}
		}
		for _, s := range r.gaps {
			m.Gaps = append(m.Gaps, session.Gap{StartMs: s, EndMs: elapsed, Reason: "device_lost"})
		}
	})
	core.Log.Info(fmt.Sprintf("Recording stopped reason=%s duration=%dms", reason, elapsed))
	core.Console.Println(l10n.T("Recording finished: ", "録音が終了しました: ") + core.HMS(elapsed) + l10n.T(fmt.Sprintf(", markers %d, screenshots %d", len(r.store.Meta().Markers), r.shots),
		fmt.Sprintf("、マーカー %d、スクリーンショット %d", len(r.store.Meta().Markers), r.shots)))
	if closeErr != nil {
		return core.IO(l10n.T("Failed to finalize the recording files: "+closeErr.Error(), "録音ファイルの確定に失敗しました: "+closeErr.Error()))
	}
	if skip.Load() {
		return nil
	}
	core.Console.Println(l10n.T("Creating the files to send (16 kHz mono)…", "送信用ファイル（16 kHz・モノラル）を作成しています…"))
	if err := session.Convert(r.store); err != nil {
		return err
	}
	for _, t := range r.store.Meta().Tracks {
		if t.SendFile != nil {
			core.Console.Println("  " + r.store.Path(*t.SendFile))
		}
	}
	if peak, err := audio.Peak(r.store.Path(session.SendFileName(tr.Remote))); err == nil && peak < audio.SilenceThreshold {
		core.Console.Println(l10n.T("Warning: the remote track was completely silent. The recording target ("+r.t.desc+") may be wrong or may not have played any audio",
			"警告: 相手側（remote）が完全に無音でした。録音対象（"+r.t.desc+"）が違うか、音声が出ていなかった可能性があります"))
	}
	if !o.transcribe {
		core.Console.Println(l10n.T("Transcribe: wincappy transcribe "+dir, "文字起こし: wincappy transcribe "+dir))
		return nil
	}
	if session.Silent(r.store) {
		core.Log.Warn(l10n.T("Skipped the transcription because all tracks were completely silent", "すべてのトラックが完全に無音だったため、文字起こしを省略しました"))
		core.Console.Println(l10n.T("To transcribe anyway: wincappy transcribe "+dir, "それでも文字起こしする場合: wincappy transcribe "+dir))
		return nil
	}
	signal.Stop(sig)
	tctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	done, err := runTranscription(tctx, r.store, p, transcribeRequest{mix: o.mix, formats: r.formats})
	if err != nil {
		if tctx.Err() != nil {
			return core.Usage(l10n.T("Interrupted. Resume with `wincappy transcribe "+dir+"`", "中断しました。`wincappy transcribe "+dir+"` で再開できます"))
		}
		return err
	}
	if done && r.wantSummary {
		if err := runSummary(tctx, r.store, p, summarizeRequest{model: o.summaryModel, prompt: o.summaryPrompt, explicit: o.summarize.set}); err != nil {
			if tctx.Err() != nil {
				return core.Usage(l10n.T("Interrupted. Create the summary with `wincappy summarize "+dir+"`", "中断しました。`wincappy summarize "+dir+"` で要約を作れます"))
			}
			return err
		}
	}
	return nil
}

func (r *recording) statusLoop(done chan struct{}, dir string) {
	t := time.NewTicker(500 * time.Millisecond)
	defer t.Stop()
	flush := time.NewTicker(5 * time.Second)
	defer flush.Stop()
	var remoteHeard, warned bool
	for {
		select {
		case <-done:
			return
		case <-flush.C:
			for _, w := range r.writers {
				_ = w.Flush()
			}
			r.checkDisk(dir)
			continue
		case <-t.C:
		}
		peaks := r.rec.Peaks()
		elapsed := time.Duration(r.rec.ElapsedMs()) * time.Millisecond
		if peaks[0] >= audio.SilenceThreshold && !remoteHeard {
			remoteHeard = true
			if warned {
				core.Console.Println(l10n.T("Remote audio detected", "相手側（remote）の音声を検出しました"))
			}
		}
		if !remoteHeard && !warned && elapsed >= remoteWarnAfter {
			warned = true
			core.Log.Warn(l10n.T("No audio from the remote side for 1 min since the recording started. Check that the recording target ("+r.t.desc+") is the meeting app and that it is playing audio",
				"録音開始から 1 分間、相手側の音声がありません。録音対象（"+r.t.desc+"）が会議アプリで、音声が出ているかを確認してください"))
		}
		line := l10n.T("● REC ", "● 録音中 ") + core.Elapsed(elapsed) + l10n.T("  remote ", "  相手 ") + levelBar(peaks[0])
		if warned && !remoteHeard {
			line += l10n.T(" ⚠️ no audio", " ⚠️ 音声なし")
		}
		if r.hasMic {
			if r.muted.Load() {
				line += l10n.T("  mic 🔇muted", "  自分 🔇ミュート")
			} else {
				line += l10n.T("  mic ", "  自分 ") + levelBar(peaks[1])
			}
		}
		if n := r.nGaps.Load(); n > 0 {
			line += l10n.T(fmt.Sprintf("  gaps %d", n), fmt.Sprintf("  欠落 %d", n))
		}
		if s, _ := r.input.Load().(string); s != "" {
			line += "  ✎ " + s
		}
		core.Console.Status(line)
	}
}

var diskWarned atomic.Bool

func (r *recording) checkDisk(dir string) {
	free, ok := freeBytes(dir)
	if !ok {
		return
	}
	mb := int(free >> 20)
	if r.p.DiskStopMB > 0 && mb < r.p.DiskStopMB {
		core.Log.Error(fmt.Sprintf("Stopping because the disk is almost full (%d MB free)", mb))
		core.Console.Println(l10n.T(fmt.Sprintf("⚠️  Stopping the recording because the disk is almost full (%d MB free)", mb), fmt.Sprintf("⚠️  ディスクの空きが少ないため録音を停止します（残り %d MB）", mb)))
		r.stop("disk_full")
	} else if r.p.DiskWarnMB > 0 && mb < r.p.DiskWarnMB && !diskWarned.Swap(true) {
		core.Log.Warn(l10n.T(fmt.Sprintf("The disk is getting full (%d MB free)", mb), fmt.Sprintf("ディスクの空きが少なくなっています（残り %d MB）", mb)))
	}
}
