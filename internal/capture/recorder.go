package capture

import (
	"sync"
	"time"

	"github.com/yteraoka/wincappy/internal/audio"
)

// Latency is how far behind the clock the recorder writes, so that late packets still fit.
const Latency = 300 * time.Millisecond

// Source is one stream of a track, which can be reopened when its device goes away.
type Source struct {
	Name   string
	Stream Stream
	// Reopen opens the stream again (nil when it cannot be reopened, e.g. the app exited).
	Reopen func() (Stream, error)

	timeline *audio.Timeline
	buf      []int16
	dead     bool
	lostAt   int64
	retryAt  int64
}

// Event is something that happened to a track while recording.
type Event struct {
	Track   string
	Source  string
	Kind    string // lost, restored, ended
	Err     error
	AtFrame int64
}

// TrackRecorder writes one track from one or more sources (mixed).
type TrackRecorder struct {
	Name    string
	Writer  *audio.Writer
	Sources []*Source
	// Mute writes silence instead of the captured audio.
	Mute func() bool

	peak int16
}

// Recorder polls the sources and writes the tracks on a common timeline.
type Recorder struct {
	Tracks []*TrackRecorder
	// Clock returns the time in ns (the clock of Packet.At).
	Clock func() int64
	// OnEvent is called for lost / restored sources.
	OnEvent func(Event)
	// Interval between polls.
	Interval time.Duration

	start int64
	mu    sync.Mutex
	stop  chan struct{}
	done  chan struct{}
}

func (r *Recorder) frameAt(ns int64) int64 {
	return (ns - r.start) * int64(Format.SampleRate) / int64(time.Second)
}

// Start begins writing (t=0 is now).
func (r *Recorder) Start() {
	r.start = r.Clock()
	if r.Interval == 0 {
		r.Interval = 10 * time.Millisecond
	}
	for _, t := range r.Tracks {
		for _, s := range t.Sources {
			s.timeline = audio.NewTimeline(Format.SampleRate, Format.Channels)
		}
	}
	r.stop = make(chan struct{})
	r.done = make(chan struct{})
	go r.loop()
}

// StartTime returns the clock value of frame 0.
func (r *Recorder) StartTime() int64 { return r.start }

// ElapsedMs is the recorded time.
func (r *Recorder) ElapsedMs() int64 { return (r.Clock() - r.start) / int64(time.Millisecond) }

func (r *Recorder) loop() {
	defer close(r.done)
	t := time.NewTicker(r.Interval)
	defer t.Stop()
	for {
		select {
		case <-r.stop:
			r.Poll(r.Clock(), true)
			return
		case <-t.C:
			r.Poll(r.Clock(), false)
		}
	}
}

// Stop polls one last time, writes everything up to now and closes the streams (not the writers).
func (r *Recorder) Stop() {
	close(r.stop)
	<-r.done
	for _, tr := range r.Tracks {
		for _, s := range tr.Sources {
			if s.Stream != nil {
				_ = s.Stream.Close()
			}
		}
	}
}

// Peaks returns the peak level of each track since the last call (0..32767).
func (r *Recorder) Peaks() []int16 {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]int16, len(r.Tracks))
	for i, t := range r.Tracks {
		out[i] = t.peak
		t.peak = 0
	}
	return out
}

// Poll reads every source and writes what is complete. final writes up to now.
func (r *Recorder) Poll(now int64, final bool) {
	limit := r.frameAt(now - int64(Latency))
	if final {
		limit = r.frameAt(now)
	}
	for _, tr := range r.Tracks {
		for _, s := range tr.Sources {
			r.read(tr, s, now)
			if n := s.timeline.PadTo(limit); n > 0 {
				s.buf = append(s.buf, make([]int16, n*int64(Format.Channels))...)
			}
		}
		r.emit(tr)
	}
}

func (r *Recorder) event(e Event) {
	if r.OnEvent != nil {
		r.OnEvent(e)
	}
}

func (r *Recorder) read(tr *TrackRecorder, s *Source, now int64) {
	if s.Stream == nil {
		if s.dead || s.Reopen == nil || now < s.retryAt {
			return
		}
		st, err := s.Reopen()
		if err != nil {
			s.retryAt = now + int64(time.Second)
			return
		}
		s.Stream = st
		r.event(Event{Track: tr.Name, Source: s.Name, Kind: "restored", AtFrame: r.frameAt(now)})
		return
	}
	pkts, err := s.Stream.Read()
	for _, p := range pkts {
		at := p.At
		if at == 0 {
			at = now
		}
		samples := p.Samples
		if samples == nil {
			samples = make([]int16, p.Frames*Format.Channels)
		}
		silence, keep := s.timeline.Place(r.frameAt(at), samples)
		if silence > 0 {
			s.buf = append(s.buf, make([]int16, silence*int64(Format.Channels))...)
		}
		s.buf = append(s.buf, keep...)
	}
	if err != nil {
		_ = s.Stream.Close()
		s.Stream = nil
		s.lostAt = now
		s.retryAt = now + int64(time.Second)
		kind := "lost"
		if s.Reopen == nil {
			s.dead = true
			kind = "ended"
		}
		r.event(Event{Track: tr.Name, Source: s.Name, Kind: kind, Err: err, AtFrame: r.frameAt(now)})
	}
}

func (r *Recorder) emit(tr *TrackRecorder) {
	if len(tr.Sources) == 0 {
		return
	}
	n := len(tr.Sources[0].buf)
	for _, s := range tr.Sources[1:] {
		n = min(n, len(s.buf))
	}
	if n == 0 {
		return
	}
	var out []int16
	if len(tr.Sources) == 1 {
		out = tr.Sources[0].buf[:n]
	} else {
		out = make([]int16, n)
		for i := range out {
			var sum int32
			for _, s := range tr.Sources {
				sum += int32(s.buf[i])
			}
			out[i] = int16(max(-32768, min(32767, sum)))
		}
	}
	if tr.Mute != nil && tr.Mute() {
		out = make([]int16, n)
	}
	var peak int16
	for _, v := range out {
		if v < 0 {
			v = -max(v, -32767)
		}
		peak = max(peak, v)
	}
	r.mu.Lock()
	tr.peak = max(tr.peak, peak)
	r.mu.Unlock()
	_ = tr.Writer.Write(out)
	for _, s := range tr.Sources {
		s.buf = append(s.buf[:0], s.buf[n:]...)
	}
}
