// Package recorder runs a recording session: it opens the capture streams, writes the tracks and
// session.json, and handles mute, markers and screenshots. The cappy CLI and the wincappy tray
// app are its two front ends.
package recorder

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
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
	tr "github.com/yteraoka/wincappy/internal/transcript"
)

// RemoteWarnAfter: warn when the remote side has been silent this long since the start.
const RemoteWarnAfter = time.Minute

// Options of a recording.
type Options struct {
	Apps        []string
	PIDs        []int32
	System      bool
	NoMic       bool
	Mic         string
	Muted       bool
	Name        string
	Out         string
	Patterns    []*regexp.Regexp
	Profile     config.Profile
	MaxDuration time.Duration
}

// Target is what was resolved from the options.
type Target struct {
	Roots  []int32
	System bool
	Desc   string
}

// Describe is the target as shown to the user.
func Describe(o Options) string {
	var parts []string
	for _, a := range o.Apps {
		parts = append(parts, strings.Join(capture.ExeNames(a), "|"))
	}
	for _, p := range o.PIDs {
		parts = append(parts, fmt.Sprintf("pid %d", p))
	}
	if o.System {
		parts = append(parts, l10n.T("system", "システム全体"))
	}
	return strings.Join(parts, ", ")
}

// Resolve finds the processes to record.
func Resolve(o Options) (Target, error) {
	t := Target{System: o.System, Desc: Describe(o)}
	if o.System {
		return t, nil
	}
	procs, err := capture.Processes()
	if err != nil {
		return t, core.IO(l10n.T("Cannot list the processes: "+err.Error(), "プロセスの一覧を取得できません: "+err.Error()))
	}
	t.Roots = capture.Roots(procs, o.Apps)
	alive := map[int32]bool{}
	for _, p := range procs {
		alive[p.PID] = true
	}
	for _, n := range o.PIDs {
		if !alive[n] {
			return t, core.TargetMissing(l10n.T(fmt.Sprintf("No process with PID %d", n), fmt.Sprintf("PID %d のプロセスがありません", n)))
		}
		t.Roots = append(t.Roots, n)
	}
	if len(t.Roots) == 0 {
		return t, core.TargetMissing(l10n.T("The recording target is not running: "+t.Desc, "録音対象が起動していません: "+t.Desc),
			l10n.T("Check the name with `cappy apps`, or wait for it to start", "`cappy apps` で名前を確認するか、起動を待ってください"))
	}
	return t, nil
}

// Kind of an event.
type Kind int

const (
	Info Kind = iota
	Warn
	Muted
	Unmuted
	Marker
	Shot
)

// Event is something to tell the user.
type Event struct {
	Kind    Kind
	Message string
	// Path of a screenshot.
	Path string
}

// Status of a running recording.
type Status struct {
	Elapsed       time.Duration
	RemotePeak    int16
	MicPeak       int16
	HasMic        bool
	Muted         bool
	Gaps          int
	NoRemoteAudio bool
}

// Result of a finished recording.
type Result struct {
	Dir       string
	Store     *session.Store
	Reason    string
	ElapsedMs int64
	Markers   int
	Shots     int
}

// Recording is a running recording.
type Recording struct {
	o      Options
	t      Target
	notify func(Event)

	store    *session.Store
	rec      *capture.Recorder
	writers  []*audio.Writer
	hasMic   bool
	muted    atomic.Bool
	ctl      *control.Server
	shotMu   sync.Mutex
	shotPrev uintptr
	shots    int
	gapMu    sync.Mutex
	gaps     map[string]int64
	nGaps    atomic.Int32
	stopCh   chan string
	stopOnce sync.Once
	done     chan struct{}

	statusMu     sync.Mutex
	remotePeak   int16
	micPeak      int16
	remoteHeard  bool
	silenceWarn  bool
	diskWarned   bool
	stopReason   string
	finished     chan struct{}
	finishResult Result
	finishErr    error
}

// Start creates the session directory and starts recording. notify receives the messages for the user.
func Start(o Options, t Target, notify func(Event)) (*Recording, error) {
	if notify == nil {
		notify = func(Event) {}
	}
	r := &Recording{o: o, t: t, notify: notify, gaps: map[string]int64{}, stopCh: make(chan string, 1), done: make(chan struct{}), finished: make(chan struct{})}
	p := o.Profile
	parent := p.OutputDirectory()
	if o.Out != "" {
		parent = core.ExpandHome(o.Out)
	}
	start := time.Now()
	dir, err := session.CreateDirectory(parent, start, o.Name)
	if err != nil {
		return nil, core.IO(l10n.T("Cannot create the session directory: "+parent+": "+err.Error(), "セッションディレクトリを作成できません: "+parent+": "+err.Error()))
	}
	var name *string
	if o.Name != "" {
		name = &o.Name
	}
	meta := session.NewMetadata(uuid.NewString(), name)
	meta.Profile = session.Ptr(p.Name)
	meta.StartedAt = session.Ptr(core.ISO8601(start))
	if t.System {
		meta.Targets = append(meta.Targets, session.Target{Kind: "system"})
	}
	for _, a := range o.Apps {
		meta.Targets = append(meta.Targets, session.Target{Kind: "app", App: session.Ptr(strings.Join(capture.ExeNames(a), "|")), MatchedPIDs: t.Roots})
	}
	for _, n := range o.PIDs {
		meta.Targets = append(meta.Targets, session.Target{Kind: "pid", PID: session.Ptr(n)})
	}
	r.store = session.NewStore(dir, meta)
	if err := r.store.Save(); err != nil {
		return nil, err
	}
	core.Log.Attach(dir)
	core.Log.Info(fmt.Sprintf("wincappy %s record started session=%s targets=%s", core.Version, meta.ID, t.Desc))
	if err := r.open(dir); err != nil {
		for _, w := range r.writers {
			w.Close()
		}
		core.Log.Close()
		os.RemoveAll(dir)
		return nil, err
	}
	r.muted.Store(o.Muted && r.hasMic)
	r.rec.Start()
	if r.muted.Load() {
		_ = r.store.Update(func(m *session.Metadata) { m.MicMutes = session.ApplyMute(m.MicMutes, true, 0) })
	}
	r.ctl, err = control.Serve(control.Info{Dir: dir, Name: o.Name, StartedAt: core.ISO8601(start), Muted: r.muted.Load(), Mic: r.hasMic}, r.handle)
	if err != nil {
		core.Log.Warn(l10n.T("`cappy mic` / `cappy shot` will not work: "+err.Error(), "`cappy mic` / `cappy shot` は使えません: "+err.Error()))
	}
	if o.MaxDuration > 0 {
		time.AfterFunc(o.MaxDuration, func() { r.Stop("duration") })
	}
	go r.monitor()
	return r, nil
}

// Dir is the session directory.
func (r *Recording) Dir() string { return r.store.Dir }

// Target is what is recorded.
func (r *Recording) Target() Target { return r.t }

// HasMic reports whether the microphone is recorded.
func (r *Recording) HasMic() bool { return r.hasMic }

// Stop asks the recording to stop (Wait finalizes it).
func (r *Recording) Stop(reason string) {
	r.stopOnce.Do(func() { r.stopCh <- reason })
}

// Stopping is closed when a stop was requested.
func (r *Recording) Stopping() <-chan struct{} { return r.done }

func (r *Recording) open(dir string) error {
	capture.Init()
	remote, err := audio.Create(filepath.Join(dir, session.OriginalFileName(tr.Remote)), capture.Format)
	if err != nil {
		return core.IO(err.Error())
	}
	r.writers = append(r.writers, remote)
	rt := &capture.TrackRecorder{Name: string(tr.Remote), Writer: remote}
	if r.t.System {
		st, err := capture.OpenLoopback(int32(os.Getpid()), true)
		if err != nil {
			return loopbackError(err)
		}
		rt.Sources = append(rt.Sources, &capture.Source{Name: "system", Stream: st})
	}
	for _, pid := range r.t.Roots {
		st, err := capture.OpenLoopback(pid, false)
		if err != nil {
			for _, s := range rt.Sources {
				s.Stream.Close()
			}
			return loopbackError(err)
		}
		rt.Sources = append(rt.Sources, &capture.Source{Name: fmt.Sprintf("pid %d", pid), Stream: st})
	}
	closeRemote := func() {
		for _, s := range rt.Sources {
			s.Stream.Close()
		}
	}
	tracks := []*capture.TrackRecorder{rt}
	var micTrack *session.Track
	if !r.o.NoMic {
		m, err := capture.OpenMic(r.o.Mic)
		if err != nil {
			closeRemote()
			return core.Permission(l10n.T("Cannot open the microphone: "+err.Error(), "マイクを開けません: "+err.Error()),
				l10n.T("Allow microphone access for desktop apps in Settings > Privacy & security > Microphone, or record without the microphone",
					"設定 > プライバシーとセキュリティ > マイク で「デスクトップ アプリがマイクにアクセスできるようにする」をオンにするか、マイクなしで録音してください"))
		}
		w, err := audio.Create(filepath.Join(dir, session.OriginalFileName(tr.Mic)), capture.Format)
		if err != nil {
			m.Stream.Close()
			closeRemote()
			return core.IO(err.Error())
		}
		r.writers = append(r.writers, w)
		want := r.o.Mic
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

func (r *Recording) onEvent(e capture.Event) {
	atMs := e.AtFrame * 1000 / int64(capture.Format.SampleRate)
	key := e.Track + "/" + e.Source
	switch e.Kind {
	case "lost":
		r.gapMu.Lock()
		r.gaps[key] = atMs
		r.gapMu.Unlock()
		msg := l10n.T(fmt.Sprintf("Lost the %s device (%s): %v. Recording silence until it comes back", e.Track, e.Source, e.Err),
			fmt.Sprintf("%s のデバイス（%s）が使えなくなりました: %v。戻るまで無音を記録します", e.Track, e.Source, e.Err))
		core.Log.Error(msg)
		r.notify(Event{Kind: Warn, Message: msg})
	case "restored":
		r.gapMu.Lock()
		start, ok := r.gaps[key]
		delete(r.gaps, key)
		r.gapMu.Unlock()
		if !ok {
			return
		}
		r.nGaps.Add(1)
		_ = r.store.Update(func(m *session.Metadata) {
			m.Gaps = append(m.Gaps, session.Gap{StartMs: start, EndMs: atMs, Reason: "device_lost"})
		})
		msg := l10n.T("The "+e.Track+" device is back", e.Track+" のデバイスが戻りました")
		core.Log.Info(msg)
		r.notify(Event{Kind: Info, Message: msg})
	case "ended":
		msg := l10n.T(fmt.Sprintf("Capturing %s (%s) ended: %v", e.Track, e.Source, e.Err), fmt.Sprintf("%s（%s）の取り込みが終わりました: %v", e.Track, e.Source, e.Err))
		core.Log.Error(msg)
		r.notify(Event{Kind: Warn, Message: msg})
	}
}

// IsMuted reports the mute state of the microphone.
func (r *Recording) IsMuted() bool { return r.muted.Load() }

// SetMuted mutes or unmutes the microphone.
func (r *Recording) SetMuted(m bool) {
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
		core.Log.Info("Mic muted")
		r.notify(Event{Kind: Muted, Message: l10n.T("🔇 Mic muted ("+core.HMS(at)+")", "🔇 マイクをミュートしました（"+core.HMS(at)+"）")})
	} else {
		core.Log.Info("Mic unmuted")
		r.notify(Event{Kind: Unmuted, Message: l10n.T("🎙  Mic unmuted ("+core.HMS(at)+")", "🎙  マイクのミュートを解除しました（"+core.HMS(at)+"）")})
	}
}

// ToggleMute toggles the mute.
func (r *Recording) ToggleMute() { r.SetMuted(!r.muted.Load()) }

// Screenshot captures the target's window into screenshots/.
func (r *Recording) Screenshot() (string, error) {
	r.shotMu.Lock()
	defer r.shotMu.Unlock()
	at := r.rec.ElapsedMs()
	var pids map[int32]bool
	if !r.t.System {
		procs, err := capture.Processes()
		if err != nil {
			return "", err
		}
		pids = capture.Tree(procs, r.t.Roots)
	}
	name := screenshot.FileName(r.shots+1, at)
	path := filepath.Join(r.store.Dir, screenshot.Dir, name)
	res, err := screenshot.Take(path, pids, r.o.Patterns, r.shotPrev)
	if err != nil {
		msg := l10n.T("Screenshot failed: "+err.Error(), "スクリーンショットを撮れませんでした: "+err.Error())
		core.Log.Error(msg)
		r.notify(Event{Kind: Warn, Message: msg})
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
	core.Log.Info("Screenshot " + shot.File)
	msg := l10n.T("📷 Screenshot "+strconv.Itoa(r.shots)+" ("+core.HMS(at)+", "+what+"): "+path, "📷 スクリーンショット "+strconv.Itoa(r.shots)+"（"+core.HMS(at)+"、"+what+"）: "+path)
	if res.Fallback {
		msg += l10n.T(" (no window title matched a meeting pattern; captured the front-most window)", "（会議のタイトルに一致するウインドウがないため、最前面のウインドウを撮りました）")
	}
	r.notify(Event{Kind: Shot, Message: msg, Path: path})
	return path, nil
}

// AddMarker records a marker (label may be empty).
func (r *Recording) AddMarker(label string) {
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
	r.notify(Event{Kind: Marker, Message: l10n.T(fmt.Sprintf("Marker %d added (%s)%s", n, core.HMS(at), suffix), fmt.Sprintf("マーカー %d を記録しました（%s）%s", n, core.HMS(at), suffix))})
}

func (r *Recording) handle(c control.Command) control.Reply {
	switch c.Cmd {
	case "mic":
		if !r.hasMic {
			return control.Reply{Message: l10n.T("This recording has no microphone", "この録音はマイクを録音していません")}
		}
		switch c.Arg {
		case "on":
			r.SetMuted(false)
		case "off":
			r.SetMuted(true)
		case "toggle":
			r.ToggleMute()
		}
		return control.Reply{OK: true, Muted: r.muted.Load()}
	case "shot":
		path, err := r.Screenshot()
		if err != nil {
			return control.Reply{Message: err.Error()}
		}
		return control.Reply{OK: true, Message: path}
	case "marker":
		r.AddMarker(c.Arg)
		return control.Reply{OK: true}
	case "stop":
		r.Stop("remote")
		return control.Reply{OK: true}
	}
	return control.Reply{Message: "unknown command: " + c.Cmd}
}

// Status returns the state for a status display.
func (r *Recording) Status() Status {
	r.statusMu.Lock()
	defer r.statusMu.Unlock()
	return Status{Elapsed: time.Duration(r.rec.ElapsedMs()) * time.Millisecond, RemotePeak: r.remotePeak, MicPeak: r.micPeak,
		HasMic: r.hasMic, Muted: r.muted.Load(), Gaps: int(r.nGaps.Load()), NoRemoteAudio: r.silenceWarn && !r.remoteHeard}
}

// monitor updates the levels, flushes the WAV headers, checks the disk and finalizes on stop.
func (r *Recording) monitor() {
	t := time.NewTicker(250 * time.Millisecond)
	defer t.Stop()
	lastFlush := time.Now()
	for {
		select {
		case reason := <-r.stopCh:
			close(r.done)
			r.finish(reason)
			return
		case <-t.C:
		}
		peaks := r.rec.Peaks()
		elapsed := time.Duration(r.rec.ElapsedMs()) * time.Millisecond
		r.statusMu.Lock()
		r.remotePeak = peaks[0]
		if len(peaks) > 1 {
			r.micPeak = peaks[1]
		}
		heard := !r.remoteHeard && peaks[0] >= audio.SilenceThreshold
		if heard {
			r.remoteHeard = true
		}
		warn := !r.remoteHeard && !r.silenceWarn && elapsed >= RemoteWarnAfter
		if warn {
			r.silenceWarn = true
		}
		wasWarned := r.silenceWarn
		r.statusMu.Unlock()
		if heard && wasWarned {
			core.Log.Info("Remote audio detected")
			r.notify(Event{Kind: Info, Message: l10n.T("Remote audio detected", "相手側（remote）の音声を検出しました")})
		}
		if warn {
			msg := l10n.T("No audio from the remote side for 1 min since the recording started. Check that the recording target ("+r.t.Desc+") is the meeting app and that it is playing audio",
				"録音開始から 1 分間、相手側の音声がありません。録音対象（"+r.t.Desc+"）が会議アプリで、音声が出ているかを確認してください")
			core.Log.Error(msg)
			r.notify(Event{Kind: Warn, Message: "⚠️  " + msg})
		}
		if time.Since(lastFlush) >= 5*time.Second {
			lastFlush = time.Now()
			for _, w := range r.writers {
				_ = w.Flush()
			}
			r.checkDisk()
		}
	}
}

func (r *Recording) checkDisk() {
	free, ok := freeBytes(r.store.Dir)
	if !ok {
		return
	}
	p := r.o.Profile
	mb := int(free >> 20)
	if p.DiskStopMB > 0 && mb < p.DiskStopMB {
		msg := l10n.T(fmt.Sprintf("⚠️  Stopping the recording because the disk is almost full (%d MB free)", mb), fmt.Sprintf("⚠️  ディスクの空きが少ないため録音を停止します（残り %d MB）", mb))
		core.Log.Error(msg)
		r.notify(Event{Kind: Warn, Message: msg})
		r.Stop("disk_full")
	} else if p.DiskWarnMB > 0 && mb < p.DiskWarnMB && !r.diskWarned {
		r.diskWarned = true
		msg := l10n.T(fmt.Sprintf("The disk is getting full (%d MB free)", mb), fmt.Sprintf("ディスクの空きが少なくなっています（残り %d MB）", mb))
		core.Log.Error(msg)
		r.notify(Event{Kind: Warn, Message: msg})
	}
}

func (r *Recording) finish(reason string) {
	defer close(r.finished)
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
		r.gapMu.Lock()
		for _, s := range r.gaps {
			m.Gaps = append(m.Gaps, session.Gap{StartMs: s, EndMs: elapsed, Reason: "device_lost"})
		}
		r.gapMu.Unlock()
	})
	core.Log.Info(fmt.Sprintf("Recording stopped reason=%s duration=%dms", reason, elapsed))
	r.finishResult = Result{Dir: r.store.Dir, Store: r.store, Reason: reason, ElapsedMs: elapsed, Markers: len(r.store.Meta().Markers), Shots: r.shots}
	if closeErr != nil {
		r.finishErr = core.IO(l10n.T("Failed to finalize the recording files: "+closeErr.Error(), "録音ファイルの確定に失敗しました: "+closeErr.Error()))
	}
}

// Wait waits until the recording stops and its files are finalized.
func (r *Recording) Wait() (Result, error) {
	<-r.finished
	return r.finishResult, r.finishErr
}

// Convert creates the files to send. It reports whether the remote track and all tracks were silent.
func Convert(store *session.Store) (silentRemote, allSilent bool, err error) {
	if err := session.Convert(store); err != nil {
		return false, false, err
	}
	if peak, err := audio.Peak(store.Path(session.SendFileName(tr.Remote))); err == nil && peak < audio.SilenceThreshold {
		silentRemote = true
	}
	return silentRemote, session.Silent(store), nil
}
