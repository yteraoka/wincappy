package capture

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/yteraoka/wincappy/internal/audio"
)

type fakeStream struct {
	queue [][]Packet
	err   error
}

func (f *fakeStream) Read() ([]Packet, error) {
	if len(f.queue) == 0 {
		return nil, f.err
	}
	p := f.queue[0]
	f.queue = f.queue[1:]
	return p, nil
}
func (f *fakeStream) Close() error { return nil }

func ms(n int64) int64 { return n * int64(time.Millisecond) }

func tone(frames int, v int16) []int16 {
	s := make([]int16, frames*Format.Channels)
	for i := range s {
		s[i] = v
	}
	return s
}

func TestRecorderAlignsAndMixes(t *testing.T) {
	dir := t.TempDir()
	w, err := audio.Create(filepath.Join(dir, "remote.wav"), Format)
	if err != nil {
		t.Fatal(err)
	}
	now := int64(1_000_000_000)
	a := &fakeStream{queue: [][]Packet{{{Samples: tone(9600, 100), Frames: 9600, At: now}}}}
	// b starts 100 ms later and ends with an error (the app exited)
	b := &fakeStream{queue: [][]Packet{{{Samples: tone(9600, 50), Frames: 9600, At: now + ms(100)}}}, err: errors.New("gone")}
	var events []Event
	r := &Recorder{Clock: func() int64 { return now }, OnEvent: func(e Event) { events = append(events, e) },
		Tracks: []*TrackRecorder{{Name: "remote", Writer: w, Sources: []*Source{{Name: "a", Stream: a}, {Name: "b", Stream: b}}}}}
	r.start = now
	for _, tr := range r.Tracks {
		for _, s := range tr.Sources {
			s.timeline = audio.NewTimeline(Format.SampleRate, Format.Channels)
		}
	}
	r.Poll(now+ms(500), false)
	r.Poll(now+ms(1000), true)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if got := w.Frames(); got != 48000 {
		t.Fatalf("frames = %d", got)
	}
	rd, _ := audio.Open(filepath.Join(dir, "remote.wav"))
	buf := make([]int16, 48000*2)
	n, _ := rd.Read(buf)
	_ = rd.Close()
	if n < 48000*2 {
		t.Fatalf("read %d", n)
	}
	// 0-100 ms: a only; 100-200 ms: a+b; 200-300 ms: b only
	check := func(atMs int, want int16) {
		if v := buf[atMs*48*2]; v != want {
			t.Errorf("at %d ms = %d, want %d", atMs, v, want)
		}
	}
	check(50, 100)
	check(150, 150)
	check(250, 50)
	check(500, 0)
	if len(events) != 1 || events[0].Kind != "ended" {
		t.Fatalf("events = %+v", events)
	}
}

func TestRootsAndNames(t *testing.T) {
	procs := []Process{{1, 0, "explorer.exe"}, {10, 1, "ms-teams.exe"}, {11, 10, "ms-teams.exe"}, {12, 10, "msedgewebview2.exe"}, {20, 1, "Zoom.exe"}}
	if r := Roots(procs, []string{"teams"}); len(r) != 1 || r[0] != 10 {
		t.Fatalf("roots = %v", r)
	}
	if r := Roots(procs, []string{"zoom.exe", "teams"}); len(r) != 2 {
		t.Fatalf("roots = %v", r)
	}
	if tree := Tree(procs, []int32{10}); !tree[12] || tree[20] {
		t.Fatalf("tree = %v", tree)
	}
	if n := ExeNames(`C:\x\Foo`); n[0] != "Foo.exe" {
		t.Fatal(n)
	}
}

func TestCandidates(t *testing.T) {
	procs := []Process{{1, 0, "explorer.exe"}, {10, 1, "chrome.exe"}, {11, 10, "chrome.exe"}, {20, 1, "Spotify.exe"}, {30, 1, "Zoom.exe"}, {40, 1, "audiodg.exe"}, {50, 1, "me.exe"}}
	sessions := []Session{{PID: 11, Exe: "chrome.exe", Playing: true}, {PID: 20, Exe: "Spotify.exe", Playing: true}, {PID: 30, Exe: "Zoom.exe"}, {PID: 40, Exe: "audiodg.exe"}, {PID: 50, Exe: "me.exe"}}
	c := Candidates(sessions, procs, 50)
	if len(c) != 3 || c[0].Exe != "Zoom.exe" || c[1].Exe != "chrome.exe" || c[2].Exe != "Spotify.exe" || !c[0].Meeting || c[1].Meeting {
		t.Fatalf("%+v", c)
	}
	if p, ok := Pick(c, "spotify.exe"); !ok || p.Exe != "Spotify.exe" {
		t.Fatal(p)
	}
	if p, ok := Pick(c, ""); !ok || p.Exe != "Zoom.exe" {
		t.Fatal(p)
	}
	if _, ok := Pick(c[2:], ""); ok {
		t.Fatal("spotify is not a meeting app")
	}
}
