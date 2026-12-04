package audio

// Timeline places captured packets on the recording's timeline. Each packet carries the time
// it was captured (as a frame index from the start of the recording). Packets that arrive later
// than the frames written so far are preceded by silence (the app was not playing, or the device
// delivered nothing), and packets that overlap what was already written are trimmed, so every
// track stays aligned with real time and with the other tracks.
type Timeline struct {
	Channels int
	// Tolerance is the drift (in frames) accepted without padding or trimming.
	Tolerance int64
	written   int64
}

// NewTimeline returns a timeline that tolerates 30 ms of jitter.
func NewTimeline(rate, channels int) *Timeline {
	return &Timeline{Channels: channels, Tolerance: int64(rate) * 30 / 1000}
}

// Written is the number of frames placed so far.
func (t *Timeline) Written() int64 { return t.written }

// Place returns the silence to write before the packet and the part of the packet to write.
func (t *Timeline) Place(at int64, samples []int16) (silence int64, keep []int16) {
	frames := int64(len(samples) / t.Channels)
	switch {
	case at > t.written+t.Tolerance:
		silence = at - t.written
	case at < t.written-t.Tolerance:
		drop := t.written - at
		if drop >= frames {
			return 0, nil
		}
		samples = samples[drop*int64(t.Channels):]
		frames -= drop
	}
	t.written += silence + frames
	return silence, samples
}

// PadTo returns the silence needed to reach the frame (0 when already there).
func (t *Timeline) PadTo(frame int64) int64 {
	if frame <= t.written {
		return 0
	}
	n := frame - t.written
	t.written = frame
	return n
}
