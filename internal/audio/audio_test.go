package audio

import (
	"math"
	"os"
	"path/filepath"
	"testing"
)

func sine(rate, ch, frames int, freq float64) []int16 {
	out := make([]int16, frames*ch)
	for i := 0; i < frames; i++ {
		v := int16(10000 * math.Sin(2*math.Pi*freq*float64(i)/float64(rate)))
		for c := 0; c < ch; c++ {
			out[i*ch+c] = v
		}
	}
	return out
}

func TestConvertSplitMix(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "remote.wav")
	w, err := Create(in, Format{SampleRate: 48000, Channels: 2})
	if err != nil {
		t.Fatal(err)
	}
	w.Write(sine(48000, 2, 48000*3, 440))
	_ = w.Close()
	info, err := ReadInfo(in)
	if err != nil || info.Frames != 48000*3 || info.DurationMs() != 3000 {
		t.Fatal(info, err)
	}
	r, err := ConvertToSend(in, filepath.Join(dir, "remote-16k.wav"))
	if err != nil {
		t.Fatal(err)
	}
	if r.Frames != 16000*3 {
		t.Fatalf("frames %d", r.Frames)
	}
	peak, _ := Peak(r.Path)
	if peak < 9000 || peak > 11000 {
		t.Fatalf("peak %d", peak)
	}
	chunks, err := Split(r.Path, 1, filepath.Join(dir, "chunks"))
	if err != nil || len(chunks) != 3 || chunks[2].OffsetMs != 2000 || chunks[2].DurationMs != 1000 {
		t.Fatal(chunks, err)
	}
	m, err := Mix([]MixInput{{r.Path, 0}, {chunks[0].Path, 2500}}, filepath.Join(dir, "mix.wav"))
	if err != nil || m.DurationMs != 3500 {
		t.Fatal(m, err)
	}
}

func TestRepair(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "mic.wav")
	w, _ := Create(p, Format{SampleRate: 16000, Channels: 1})
	w.Write(make([]int16, 16000))
	w.w.Flush() // ヘッダーを更新せずに終わった状態
	_ = w.f.Close()
	f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	f.Write([]byte{1}) // 半端なバイト
	_ = f.Close()
	changed, err := Repair(p)
	if err != nil || !changed {
		t.Fatal(changed, err)
	}
	info, _ := ReadInfo(p)
	if info.Frames != 16000 {
		t.Fatal(info.Frames)
	}
}

func TestTimeline(t *testing.T) {
	tl := NewTimeline(1000, 1) // 30 frames tolerance
	if s, k := tl.Place(0, make([]int16, 100)); s != 0 || len(k) != 100 {
		t.Fatal(s, len(k))
	}
	if s, k := tl.Place(110, make([]int16, 100)); s != 0 || len(k) != 100 { // jitter
		t.Fatal(s, len(k))
	}
	if s, k := tl.Place(400, make([]int16, 100)); s != 200 || len(k) != 100 { // gap
		t.Fatal(s, len(k))
	}
	if s, k := tl.Place(450, make([]int16, 100)); s != 0 || len(k) != 50 { // overlap
		t.Fatal(s, len(k))
	}
	if tl.PadTo(700) != 150 || tl.Written() != 700 {
		t.Fatal(tl.Written())
	}
}
