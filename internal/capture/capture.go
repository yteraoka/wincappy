// Package capture records the remote side (the meeting app's audio, through WASAPI process
// loopback) and the microphone into two WAV files on a common timeline.
//
// WASAPI is polled from an ordinary goroutine (no real-time callback thread is involved), so the
// recorder is written in Go; only the COM calls are Windows specific.
package capture

import (
	"errors"
	"path/filepath"
	"sort"
	"strings"

	"github.com/yteraoka/wincappy/internal/audio"
)

// Format of the original recordings: 48 kHz, stereo, 16-bit PCM. WASAPI converts to it.
var Format = audio.Format{SampleRate: 48000, Channels: 2}

// Packet is a block of captured frames.
type Packet struct {
	// Samples are interleaved in Format (nil when the packet is silent).
	Samples []int16
	// Frames is the number of frames (also set for silent packets).
	Frames int
	// At is the capture time of the first frame in ns, on the same clock as Clock().
	// Zero when the device did not report one.
	At int64
}

// Stream is an opened capture stream.
type Stream interface {
	// Read returns the packets captured since the last call (without blocking).
	Read() ([]Packet, error)
	Close() error
}

// ErrUnsupported is returned on platforms other than Windows.
var ErrUnsupported = errors.New("audio capture is only available on Windows")

// ErrLoopbackUnsupported means this Windows has no process loopback (before Windows 10 build 20348).
var ErrLoopbackUnsupported = errors.New("process loopback capture needs Windows 11 or Windows 10 build 20348 or later")

// Process is a running process.
type Process struct {
	PID    int32
	Parent int32
	Exe    string
}

// Session is an audio session of a render device (an app that has opened audio output).
type Session struct {
	PID     int32
	Exe     string
	Playing bool
}

// Device is an audio endpoint.
type Device struct {
	ID      string
	Name    string
	Default bool
}

// aliases of meeting apps (what people type → executable names).
var aliases = map[string][]string{
	"zoom":    {"Zoom.exe"},
	"teams":   {"ms-teams.exe", "Teams.exe"},
	"webex":   {"CiscoCollabHost.exe", "webexmta.exe", "atmgr.exe"},
	"slack":   {"slack.exe"},
	"discord": {"Discord.exe"},
	"chrome":  {"chrome.exe"},
	"edge":    {"msedge.exe"},
	"msedge":  {"msedge.exe"},
	"firefox": {"firefox.exe"},
	"brave":   {"brave.exe"},
}

// ExeNames turns "--app" values into executable names (zoom → Zoom.exe, foo → foo.exe).
func ExeNames(app string) []string {
	a := strings.TrimSpace(app)
	if v, ok := aliases[strings.ToLower(a)]; ok {
		return v
	}
	if i := strings.LastIndexAny(a, `\/`); i >= 0 {
		a = a[i+1:]
	}
	if !strings.EqualFold(filepath.Ext(a), ".exe") {
		a += ".exe"
	}
	return []string{a}
}

// MatchApp reports whether exe is one of the executables of app.
func MatchApp(app, exe string) bool {
	for _, n := range ExeNames(app) {
		if strings.EqualFold(n, exe) {
			return true
		}
	}
	return false
}

// Roots returns the PIDs of the processes matching the apps whose parent does not also match
// (process loopback includes each root's whole process tree).
func Roots(procs []Process, apps []string) []int32 {
	match := map[int32]bool{}
	for _, p := range procs {
		for _, a := range apps {
			if MatchApp(a, p.Exe) {
				match[p.PID] = true
			}
		}
	}
	var roots []int32
	for _, p := range procs {
		if match[p.PID] && !match[p.Parent] {
			roots = append(roots, p.PID)
		}
	}
	sort.Slice(roots, func(i, j int) bool { return roots[i] < roots[j] })
	return roots
}

// Tree returns pid and its descendants.
func Tree(procs []Process, pids []int32) map[int32]bool {
	in := map[int32]bool{}
	for _, p := range pids {
		in[p] = true
	}
	for changed := true; changed; {
		changed = false
		for _, p := range procs {
			if !in[p.PID] && in[p.Parent] && p.PID != p.Parent {
				in[p.PID] = true
				changed = true
			}
		}
	}
	return in
}

var shellParents = map[string]bool{"explorer.exe": true, "svchost.exe": true, "services.exe": true, "wininit.exe": true, "sihost.exe": true, "runtimebroker.exe": true}

// AppOf returns the executable to record pid by: its top-most ancestor that is not a shell or
// service host (so a browser's audio process maps to the browser).
func AppOf(procs []Process, pid int32) string {
	parent := map[int32]int32{}
	exe := map[int32]string{}
	for _, p := range procs {
		parent[p.PID], exe[p.PID] = p.Parent, p.Exe
	}
	name := exe[pid]
	for cur, n := pid, 0; n < 64; n++ {
		pp, ok := parent[cur]
		if !ok || pp == cur || exe[pp] == "" || shellParents[strings.ToLower(exe[pp])] {
			break
		}
		cur = pp
		name = exe[cur]
	}
	return name
}

// meetingRank orders candidates: meeting apps, then browsers, then the rest.
var meetingRank = map[string]int{
	"zoom.exe": 3, "ms-teams.exe": 3, "teams.exe": 3, "ciscocollabhost.exe": 3, "webexmta.exe": 3, "atmgr.exe": 3,
	"slack.exe": 2, "discord.exe": 2,
	"chrome.exe": 1, "msedge.exe": 1, "firefox.exe": 1, "brave.exe": 1,
}

var ignoredApps = map[string]bool{"": true, "audiodg.exe": true, "svchost.exe": true, "system": true, "explorer.exe": true}

// Candidate is an app that can be recorded.
type Candidate struct {
	Exe     string
	Playing bool
	Meeting bool
}

// Candidates turns the audio sessions into apps to offer (meeting apps and playing apps first).
func Candidates(sessions []Session, procs []Process, self int32) []Candidate {
	byExe := map[string]*Candidate{}
	var order []string
	for _, s := range sessions {
		if s.PID == self {
			continue
		}
		app := AppOf(procs, s.PID)
		if app == "" {
			app = s.Exe
		}
		key := strings.ToLower(app)
		if ignoredApps[key] {
			continue
		}
		c := byExe[key]
		if c == nil {
			c = &Candidate{Exe: app, Meeting: meetingRank[key] >= 2}
			byExe[key] = c
			order = append(order, key)
		}
		c.Playing = c.Playing || s.Playing
	}
	out := make([]Candidate, 0, len(order))
	for _, k := range order {
		out = append(out, *byExe[k])
	}
	sort.SliceStable(out, func(i, j int) bool {
		ri, rj := meetingRank[strings.ToLower(out[i].Exe)], meetingRank[strings.ToLower(out[j].Exe)]
		if ri != rj {
			return ri > rj
		}
		if out[i].Playing != out[j].Playing {
			return out[i].Playing
		}
		return strings.ToLower(out[i].Exe) < strings.ToLower(out[j].Exe)
	})
	return out
}

// Pick chooses the app for a one-key start: the preferred app if it has a session, otherwise the
// best meeting app (a playing one first). ok is false when there is nothing suitable.
func Pick(cands []Candidate, preferred string) (Candidate, bool) {
	for _, c := range cands {
		if preferred != "" && strings.EqualFold(c.Exe, preferred) {
			return c, true
		}
	}
	for _, c := range cands {
		if meetingRank[strings.ToLower(c.Exe)] > 0 {
			return c, true
		}
	}
	return Candidate{}, false
}
