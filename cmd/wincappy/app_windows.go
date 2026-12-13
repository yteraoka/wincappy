package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/yteraoka/wincappy/internal/capture"
	"github.com/yteraoka/wincappy/internal/config"
	"github.com/yteraoka/wincappy/internal/core"
	"github.com/yteraoka/wincappy/internal/l10n"
	"github.com/yteraoka/wincappy/internal/pipeline"
	"github.com/yteraoka/wincappy/internal/recorder"
	"github.com/yteraoka/wincappy/internal/screenshot"
	tr "github.com/yteraoka/wincappy/internal/transcript"
)

// menu item IDs
const (
	idStop = iota + 1
	idMute
	idShot
	idMarker
	idSystem
	idMic
	idStartMuted
	idTranscribe
	idSummarize
	idOpenFolder
	idOpenLast
	idEditConfig
	idDoctor
	idAutostart
	idQuit
	idApp     = 1000 // + candidate index
	idProfile = 2000 // + profile index
)

// hotkeys: Ctrl+Alt+R start/stop, Ctrl+Alt+M mute, Ctrl+Alt+S screenshot, Ctrl+Alt+K marker
var hotkeys = []struct {
	id int
	vk uint32
}{{1, 'R'}, {2, 'M'}, {3, 'S'}, {4, 'K'}}

const appName = "wincappy"

type app struct {
	win      *window
	tray     *trayIcon
	settings Settings

	icons struct{ idle, rec, muted, busy uintptr }

	mu         sync.Mutex
	rec        *recorder.Recording
	recDesc    string
	starting   bool
	jobs       int
	jobText    string
	ctx        context.Context
	cancel     context.CancelFunc
	cands      []capture.Candidate
	profiles   []string
	clickPath  string
	quitting   bool
	quitWanted bool
}

func main() {
	runtime.LockOSThread()
	mutex, err := windows.CreateMutex(nil, false, utf16("Local\\wincappy-tray"))
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		message(l10n.T("wincappy is already running in the notification area.", "wincappy はすでに通知領域で動いています。"), false)
		return
	}
	defer func() { _ = windows.CloseHandle(mutex) }()
	screenshot.Init()
	capture.Init()
	a := &app{settings: LoadSettings(settingsPath())}
	a.ctx, a.cancel = context.WithCancel(context.Background())
	a.win, err = newWindow("wincappyTray", a.onMessage)
	if err != nil {
		message("wincappy: "+err.Error(), true)
		os.Exit(1)
	}
	a.tray = &trayIcon{hwnd: a.win.hwnd}
	a.icons.idle = makeIcon(rgb{128, 128, 128}, true, false)
	a.icons.rec = makeIcon(rgb{220, 40, 40}, false, false)
	a.icons.muted = makeIcon(rgb{220, 40, 40}, false, true)
	a.icons.busy = makeIcon(rgb{40, 110, 220}, false, false)
	var failed []string
	for _, h := range hotkeys {
		if !a.win.registerHotKey(h.id, modControl|modAlt, h.vk) {
			failed = append(failed, "Ctrl+Alt+"+string(rune(h.vk)))
		}
	}
	a.refresh()
	a.win.setTimer(1, 1000)
	if len(failed) > 0 {
		a.tray.balloon(appName, l10n.T("These hotkeys are used by another app: ", "次のホットキーはほかのアプリが使っています: ")+strings.Join(failed, ", "), niifWarning)
	} else if !core.Exists(config.DefaultPath()) {
		a.tray.balloon(appName, l10n.T("Recording is ready. To transcribe and summarize, create the config file (right-click > Edit config file, or `cappy config edit`).",
			"録音できます。文字起こしと要約には設定ファイルを作ってください（右クリック > 設定ファイルを編集、または `cappy config edit`）。"), niifInfo)
	}
	a.win.loop()
	for _, h := range hotkeys {
		a.win.unregisterHotKey(h.id)
	}
	a.tray.remove()
}

func message(text string, isError bool) {
	flags := uint32(windows.MB_ICONINFORMATION)
	if isError {
		flags = windows.MB_ICONERROR
	}
	_, _ = windows.MessageBox(0, utf16(text), utf16(appName), flags|windows.MB_SETFOREGROUND)
}

func confirm(text string) bool {
	r, _ := windows.MessageBox(0, utf16(text), utf16(appName), windows.MB_YESNO|windows.MB_ICONQUESTION|windows.MB_SETFOREGROUND)
	return r == 6 // IDYES
}

func settingsPath() string { return filepath.Join(filepath.Dir(config.DefaultPath()), "tray.json") }

func (a *app) saveSettings() { _ = a.settings.Save(settingsPath()) }

func (a *app) onMessage(m uint32, wparam, lparam uintptr) bool {
	switch {
	case m == wmTray:
		switch uint32(lparam) & 0xffff {
		case wmRButtonUp, wmLButtonUp:
			a.showMenu()
		case wmLButtonDbl:
			a.openLast()
		case ninBalloonClick:
			if a.clickPath != "" {
				open(a.clickPath)
			}
		}
		return true
	case m == wmHotkey:
		switch int(wparam) {
		case 1:
			if a.recording() != nil {
				a.stop()
			} else {
				a.startPreferred()
			}
		case 2:
			if r := a.recording(); r != nil {
				r.ToggleMute()
			}
		case 3:
			if r := a.recording(); r != nil {
				go func() { _, _ = r.Screenshot() }()
			}
		case 4:
			if r := a.recording(); r != nil {
				r.AddMarker("")
			}
		}
		return true
	case m == wmTimer:
		a.refresh()
		return true
	case m == a.win.taskbarCreated && m != 0:
		a.tray.added = false
		a.refresh()
		return true
	}
	return false
}

func (a *app) recording() *recorder.Recording {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.rec
}

// refresh updates the icon and the tooltip.
func (a *app) refresh() {
	a.mu.Lock()
	rec, jobs, jobText, starting, desc := a.rec, a.jobs, a.jobText, a.starting, a.recDesc
	a.mu.Unlock()
	icon, tip := a.icons.idle, appName+l10n.T(" — ready to record", " — 待機中")
	switch {
	case rec != nil:
		s := rec.Status()
		icon = a.icons.rec
		tip = fmt.Sprintf("%s — ● %s %s", appName, core.Elapsed(s.Elapsed), desc)
		if s.Muted {
			icon = a.icons.muted
			tip += l10n.T(" (mic muted)", "（マイク ミュート中）")
		}
		if s.NoRemoteAudio {
			tip += l10n.T(" ⚠ no audio", " ⚠ 音声なし")
		}
	case starting:
		icon, tip = a.icons.busy, appName+l10n.T(" — starting…", " — 開始しています…")
	case jobs > 0:
		icon, tip = a.icons.busy, appName+" — "+jobText
	}
	a.tray.set(icon, tip)
}

func (a *app) notify(title, text, path string, flags uint32) {
	a.win.post(func() {
		a.clickPath = path
		a.tray.balloon(title, text, flags)
	})
}

func (a *app) showMenu() {
	a.mu.Lock()
	rec, starting, jobs, jobText, desc := a.rec, a.starting, a.jobs, a.jobText, a.recDesc
	a.mu.Unlock()
	m := newMenu()
	switch {
	case rec != nil:
		s := rec.Status()
		m.item(0, fmt.Sprintf(l10n.T("● Recording %s — %s", "● 録音中 %s — %s"), core.Elapsed(s.Elapsed), desc), false, true)
		m.item(idStop, l10n.T("Stop recording\tCtrl+Alt+R", "録音を停止\tCtrl+Alt+R"), false, false)
		m.item(idMute, l10n.T("Mute microphone\tCtrl+Alt+M", "マイクをミュート\tCtrl+Alt+M"), s.Muted, !s.HasMic)
		m.item(idShot, l10n.T("Take screenshot\tCtrl+Alt+S", "スクリーンショット\tCtrl+Alt+S"), false, false)
		m.item(idMarker, l10n.T("Add marker\tCtrl+Alt+K", "マーカーを追加\tCtrl+Alt+K"), false, false)
	case starting:
		m.item(0, l10n.T("Starting…", "開始しています…"), false, true)
	default:
		sessions, err := capture.Sessions()
		procs, _ := capture.Processes()
		a.cands = capture.Candidates(sessions, procs, int32(os.Getpid()))
		rm := newMenu()
		if err != nil {
			rm.item(0, l10n.T("Cannot list the apps: ", "アプリを一覧できません: ")+err.Error(), false, true)
		}
		for i, c := range a.cands {
			label := c.Exe
			if c.Playing {
				label += l10n.T("  (playing)", "（再生中）")
			}
			rm.item(idApp+i, label, false, false)
		}
		if len(a.cands) == 0 {
			rm.item(0, l10n.T("(no app is using audio — join the meeting first)", "（音声を使っているアプリがありません。先に会議に参加してください）"), false, true)
		}
		rm.separator()
		rm.item(idSystem, l10n.T("All system audio", "システム全体の音声"), false, false)
		m.sub(l10n.T("Record", "録音"), rm)
		hint := l10n.T("Start recording the meeting app\tCtrl+Alt+R", "会議アプリの録音を開始\tCtrl+Alt+R")
		m.item(0, hint, false, true)
	}
	if jobs > 0 {
		m.item(0, jobText, false, true)
	}
	m.separator()
	m.item(idMic, l10n.T("Record the microphone", "マイクも録音する"), a.settings.Mic, rec != nil)
	m.item(idStartMuted, l10n.T("Start with the microphone muted", "マイクをミュートして開始"), a.settings.StartMuted, rec != nil || !a.settings.Mic)
	m.item(idTranscribe, l10n.T("Transcribe after recording", "録音後に文字起こしする"), a.settings.Transcribe, false)
	m.item(idSummarize, l10n.T("Summarize after transcribing", "文字起こし後に要約する"), a.settings.Summarize, !a.settings.Transcribe)
	pm := newMenu()
	cfg, err := config.Load("")
	a.profiles = []string{"default"}
	if err == nil {
		a.profiles = profileNames(cfg)
	}
	for i, n := range a.profiles {
		pm.item(idProfile+i, n, n == a.settings.Profile, false)
	}
	m.sub(l10n.T("Profile: ", "プロファイル: ")+a.settings.Profile, pm)
	m.separator()
	m.item(idOpenFolder, l10n.T("Open recordings folder", "録音フォルダを開く"), false, false)
	m.item(idOpenLast, l10n.T("Open last session", "前回のセッションを開く"), false, a.settings.LastSession == "" || !core.Exists(a.settings.LastSession))
	m.item(idEditConfig, l10n.T("Edit config file", "設定ファイルを編集"), false, false)
	m.item(idDoctor, l10n.T("Check setup (cappy doctor)", "セットアップを確認（cappy doctor）"), false, cappyPath() == "")
	m.item(idAutostart, l10n.T("Start with Windows", "Windows の起動時に開始"), autostartEnabled(), false)
	m.separator()
	m.item(idQuit, l10n.T("Quit", "終了"), false, false)
	a.command(m.show(a.win.hwnd))
}

func (a *app) command(id int) {
	switch {
	case id == 0:
	case id == idStop:
		a.stop()
	case id == idMute:
		if r := a.recording(); r != nil {
			r.ToggleMute()
			a.refresh()
		}
	case id == idShot:
		if r := a.recording(); r != nil {
			go func() { _, _ = r.Screenshot() }()
		}
	case id == idMarker:
		if r := a.recording(); r != nil {
			r.AddMarker("")
		}
	case id == idSystem:
		a.start("")
	case id >= idApp && id < idApp+len(a.cands):
		a.start(a.cands[id-idApp].Exe)
	case id >= idProfile && id < idProfile+len(a.profiles):
		a.settings.Profile = a.profiles[id-idProfile]
		a.saveSettings()
	case id == idMic:
		a.settings.Mic = !a.settings.Mic
		a.saveSettings()
	case id == idStartMuted:
		a.settings.StartMuted = !a.settings.StartMuted
		a.saveSettings()
	case id == idTranscribe:
		a.settings.Transcribe = !a.settings.Transcribe
		a.saveSettings()
	case id == idSummarize:
		a.settings.Summarize = !a.settings.Summarize
		a.saveSettings()
	case id == idOpenFolder:
		dir := config.NewProfile("default").OutputDirectory()
		if p, err := a.profile(); err == nil {
			dir = p.OutputDirectory()
		}
		_ = core.CreatePrivateDir(dir)
		open(dir)
	case id == idOpenLast:
		a.openLast()
	case id == idEditConfig:
		path := config.DefaultPath()
		if !core.Exists(path) {
			_ = core.CreatePrivateDir(filepath.Dir(path))
			_ = core.WriteFileAtomic(path, []byte(starterConfig))
		}
		run("notepad.exe", `"`+path+`"`)
	case id == idDoctor:
		run("cmd.exe", `/k ""`+cappyPath()+`" doctor --profile `+a.settings.Profile+`"`)
	case id == idAutostart:
		setAutostart(!autostartEnabled())
	case id == idQuit:
		a.quit()
	}
}

func (a *app) profile() (config.Profile, error) {
	cfg, err := config.Load("")
	if err != nil {
		return config.Profile{}, err
	}
	return cfg.Profile(a.settings.Profile)
}

func (a *app) openLast() {
	if s := a.settings.LastSession; s != "" && core.Exists(s) {
		open(s)
	}
}

// startPreferred starts recording the last app, or the meeting app found (hotkey).
func (a *app) startPreferred() {
	sessions, err := capture.Sessions()
	if err != nil {
		a.notify(appName, l10n.T("Cannot list the apps: ", "アプリを一覧できません: ")+err.Error(), "", niifError)
		return
	}
	procs, _ := capture.Processes()
	c, ok := capture.Pick(capture.Candidates(sessions, procs, int32(os.Getpid())), a.settings.LastApp)
	if !ok {
		a.notify(appName, l10n.T("No meeting app is using audio. Join the meeting first, or choose the app from the menu.",
			"音声を使っている会議アプリがありません。先に会議に参加するか、メニューからアプリを選んでください。"), "", niifWarning)
		return
	}
	a.start(c.Exe)
}

// start records exe ("" = all system audio).
func (a *app) start(exe string) {
	a.mu.Lock()
	if a.rec != nil || a.starting {
		a.mu.Unlock()
		return
	}
	a.starting = true
	a.mu.Unlock()
	a.refresh()
	go func() {
		rec, desc, err := a.open(exe)
		a.mu.Lock()
		a.starting = false
		a.rec, a.recDesc = rec, desc
		a.mu.Unlock()
		a.win.post(a.refresh)
		if err != nil {
			a.notify(l10n.T("Could not start recording", "録音を開始できませんでした"), errText(err), "", niifError)
			return
		}
		dir := rec.Dir()
		a.win.post(func() {
			a.settings.LastSession = dir
			if exe != "" {
				a.settings.LastApp = exe
			}
			a.saveSettings()
		})
		muted := ""
		if rec.IsMuted() {
			muted = l10n.T(" The microphone is muted (Ctrl+Alt+M).", " マイクはミュート中です（Ctrl+Alt+M）。")
		}
		a.notify(l10n.T("● Recording ", "● 録音中 ")+desc,
			l10n.T("Tell the participants and get their consent. Stop with Ctrl+Alt+R or from the menu.", "参加者への告知と同意を忘れずに。停止は Ctrl+Alt+R かメニューから。")+muted, rec.Dir(), niifInfo)
	}()
}

func (a *app) open(exe string) (*recorder.Recording, string, error) {
	p, err := a.profile()
	if err != nil {
		return nil, "", err
	}
	patterns, err := screenshot.Compile(p.WindowTitles)
	if err != nil {
		return nil, "", err
	}
	o := recorder.Options{System: exe == "", NoMic: !a.settings.Mic, Muted: a.settings.Mic && a.settings.StartMuted, Patterns: patterns, Profile: p}
	if exe != "" {
		o.Apps = []string{exe}
	}
	t, err := recorder.Resolve(o)
	if err != nil {
		return nil, "", err
	}
	rec, err := recorder.Start(o, t, a.onEvent)
	if err != nil {
		return nil, "", err
	}
	go func() {
		// a stop from elsewhere (disk full, `cappy` control) also finishes here
		<-rec.Stopping()
		a.finish(rec)
	}()
	return rec, t.Desc, nil
}

func (a *app) onEvent(e recorder.Event) {
	switch e.Kind {
	case recorder.Warn:
		a.notify(appName, e.Message, "", niifWarning)
	case recorder.Shot:
		a.notify(l10n.T("Screenshot saved", "スクリーンショットを保存しました"), e.Message, e.Path, niifInfo)
	case recorder.Marker:
		a.notify(appName, e.Message, "", niifInfo)
	case recorder.Info:
		a.notify(appName, e.Message, "", niifInfo)
	}
	a.win.post(a.refresh)
}

func (a *app) stop() {
	a.mu.Lock()
	rec := a.rec
	a.mu.Unlock()
	if rec != nil {
		rec.Stop("tray")
	}
}

// finish waits for the files, then converts, transcribes and summarizes in the background.
func (a *app) finish(rec *recorder.Recording) {
	a.mu.Lock()
	a.jobs++
	a.jobText = l10n.T("Saving the recording…", "録音を保存しています…")
	a.mu.Unlock()
	a.win.post(a.refresh)
	res, err := rec.Wait()
	a.mu.Lock()
	if a.rec == rec {
		a.rec = nil
	}
	quitting := a.quitWanted
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.jobs--
		a.mu.Unlock()
		a.win.post(a.refresh)
		if quitting {
			a.win.post(a.quit)
		}
	}()
	if err != nil {
		a.notify(l10n.T("Recording failed", "録音に失敗しました"), errText(err)+"\n"+l10n.T("Repair it with `cappy recover`.", "`cappy recover` で修復できます。"), res.Dir, niifError)
		return
	}
	if quitting {
		// convert later with `cappy recover` / `cappy transcribe`
		return
	}
	a.setJob(l10n.T("Creating the files to send…", "送信用ファイルを作成しています…"))
	silentRemote, allSilent, err := recorder.Convert(res.Store)
	if err != nil {
		a.notify(l10n.T("Recording saved, but the conversion failed", "録音は保存しましたが、変換に失敗しました"), errText(err), res.Dir, niifError)
		return
	}
	summaryLine := fmt.Sprintf(l10n.T("%s, %d markers, %d screenshots", "%s、マーカー %d、スクリーンショット %d"), core.HMS(res.ElapsedMs), res.Markers, res.Shots)
	p, perr := a.profile()
	if !a.settings.Transcribe || perr != nil || p.Service() == config.ServiceNone {
		text := summaryLine
		if silentRemote {
			text += "\n" + l10n.T("⚠ The remote side was silent.", "⚠ 相手側が無音でした。")
		}
		a.notify(l10n.T("Recording saved", "録音を保存しました"), text, res.Dir, niifInfo)
		return
	}
	if allSilent {
		a.notify(l10n.T("Recording saved (silent)", "録音を保存しました（無音）"),
			l10n.T("Every track was silent, so it was not transcribed. Check the recording target.", "すべてのトラックが無音だったため、文字起こししませんでした。録音対象を確認してください。"), res.Dir, niifWarning)
		return
	}
	a.notify(l10n.T("Recording saved", "録音を保存しました"), summaryLine+"\n"+l10n.T("Transcribing in the background…", "バックグラウンドで文字起こししています…"), res.Dir, niifInfo)
	a.setJob(l10n.T("Transcribing…", "文字起こししています…"))
	done, err := pipeline.Transcribe(a.ctx, res.Store, p, pipeline.TranscribeRequest{Formats: []tr.Format{tr.MD, tr.JSON, tr.SRT}})
	if err != nil {
		if a.ctx.Err() == nil {
			a.notify(l10n.T("Transcription failed", "文字起こしに失敗しました"), errText(err)+"\n"+l10n.T("Retry with `cappy transcribe`.", "`cappy transcribe` で再開できます。"), res.Dir, niifError)
		}
		return
	}
	transcript := res.Store.Path(tr.MD.FileName("transcript"))
	if !done {
		return
	}
	if !a.settings.Summarize || p.SummaryProvider() == "none" {
		a.notify(l10n.T("Transcription finished", "文字起こしが完了しました"), l10n.T("Click to open transcript.md", "クリックで transcript.md を開きます"), transcript, niifInfo)
		return
	}
	a.setJob(l10n.T("Summarizing…", "要約しています…"))
	if err := pipeline.Summarize(a.ctx, res.Store, p, pipeline.SummarizeRequest{}); err != nil {
		if a.ctx.Err() == nil {
			a.notify(l10n.T("Summary failed (the transcript is ready)", "要約に失敗しました（文字起こしはできています）"), errText(err), transcript, niifError)
		}
		return
	}
	a.notify(l10n.T("Summary created", "要約を作成しました"), l10n.T("Click to open summary.md", "クリックで summary.md を開きます"), res.Store.Path("summary.md"), niifInfo)
}

func (a *app) setJob(text string) {
	a.mu.Lock()
	a.jobText = text
	a.mu.Unlock()
	a.win.post(a.refresh)
}

func (a *app) quit() {
	a.mu.Lock()
	rec, jobs := a.rec, a.jobs
	if a.quitting {
		a.mu.Unlock()
		return
	}
	a.mu.Unlock()
	if rec != nil {
		if !confirm(l10n.T("A recording is in progress. Stop it and quit?", "録音中です。停止して終了しますか？")) {
			return
		}
		a.mu.Lock()
		a.quitWanted = true
		a.mu.Unlock()
		rec.Stop("quit")
		return // finish() calls quit again once the files are saved
	}
	if jobs > 0 && !confirm(l10n.T("Transcription or summary is still running. Quit anyway? (resume later with `cappy transcribe`)",
		"文字起こしか要約が実行中です。終了しますか？（後で `cappy transcribe` で再開できます）")) {
		return
	}
	a.mu.Lock()
	a.quitting = true
	a.mu.Unlock()
	a.cancel()
	core.Log.Close()
	a.tray.remove()
	a.win.destroy()
}

func errText(err error) string {
	var ce *core.Error
	if errors.As(err, &ce) {
		if ce.Hint != "" {
			return ce.Message + "\n" + ce.Hint
		}
		return ce.Message
	}
	return err.Error()
}

// --- shell helpers ---

func open(path string) {
	_ = windows.ShellExecute(0, utf16("open"), utf16(path), nil, nil, windows.SW_SHOWNORMAL)
}

func run(exe, args string) {
	_ = windows.ShellExecute(0, utf16("open"), utf16(exe), utf16(args), nil, windows.SW_SHOWNORMAL)
}

// cappyPath is cappy.exe next to wincappy.exe ("" when missing).
func cappyPath() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	p := filepath.Join(filepath.Dir(exe), "cappy.exe")
	if core.Exists(p) {
		return p
	}
	return ""
}

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

func autostartEnabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	_, _, err = k.GetStringValue(appName)
	return err == nil
}

func setAutostart(on bool) {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return
	}
	defer k.Close()
	if !on {
		_ = k.DeleteValue(appName)
		return
	}
	if exe, err := os.Executable(); err == nil {
		_ = k.SetStringValue(appName, `"`+exe+`"`)
	}
}
