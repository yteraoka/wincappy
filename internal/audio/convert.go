package audio

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
)

// SendRate is the sample rate of the files to send.
const SendRate = 16000

// Result is a converted file.
type Result struct {
	Path       string
	Frames     int64
	DurationMs int64
}

// resampler converts mono float samples between rates with a windowed-sinc filter.
type resampler struct {
	in, out float64
	ratio   float64
	cutoff  float64
	half    int
	hist    []float64 // input samples kept for the filter
	histPos int64     // absolute index of hist[0]
	next    float64   // absolute input position of the next output sample
}

func newResampler(in, out int) *resampler {
	r := &resampler{in: float64(in), out: float64(out), ratio: float64(in) / float64(out), half: 16}
	r.cutoff = math.Min(1, float64(out)/float64(in)) * 0.92
	return r
}

func sinc(x float64) float64 {
	if x == 0 {
		return 1
	}
	return math.Sin(math.Pi*x) / (math.Pi * x)
}

// push adds input samples and returns the output samples that can be computed.
func (r *resampler) push(samples []float64, final bool) []float64 {
	r.hist = append(r.hist, samples...)
	var out []float64
	end := r.histPos + int64(len(r.hist))
	for {
		center := int64(math.Floor(r.next))
		if !final && center+int64(r.half)+1 >= end {
			break
		}
		if center >= end {
			break
		}
		var acc, wsum float64
		for k := center - int64(r.half) + 1; k <= center+int64(r.half); k++ {
			d := r.next - float64(k)
			w := 0.5 + 0.5*math.Cos(math.Pi*d/float64(r.half)) // Hann window
			c := r.cutoff * sinc(r.cutoff*d) * w
			wsum += c
			if k < r.histPos || k >= end {
				continue
			}
			acc += r.hist[k-r.histPos] * c
		}
		if wsum != 0 {
			acc /= wsum
		}
		out = append(out, acc)
		r.next += r.ratio
	}
	// フィルターに要る分だけ残す
	keepFrom := int64(math.Floor(r.next)) - int64(r.half)
	if drop := keepFrom - r.histPos; drop > 0 {
		if drop > int64(len(r.hist)) {
			drop = int64(len(r.hist))
		}
		r.hist = append(r.hist[:0], r.hist[drop:]...)
		r.histPos += drop
	}
	return out
}

func clip16(v float64) int16 {
	v = math.Round(v)
	if v > 32767 {
		return 32767
	}
	if v < -32768 {
		return -32768
	}
	return int16(v)
}

// ConvertToSend converts a WAV file to 16 kHz mono 16-bit WAV.
func ConvertToSend(in, out string) (Result, error) {
	r, err := Open(in)
	if err != nil {
		return Result{}, err
	}
	defer r.Close()
	w, err := Create(out, Format{SampleRate: SendRate, Channels: 1})
	if err != nil {
		return Result{}, err
	}
	ch := r.Info.Channels
	rs := newResampler(r.Info.SampleRate, SendRate)
	buf := make([]int16, 8192*ch)
	mono := make([]float64, 0, 8192)
	outBuf := make([]int16, 0, 8192)
	emit := func(fs []float64) error {
		outBuf = outBuf[:0]
		for _, v := range fs {
			outBuf = append(outBuf, clip16(v))
		}
		return w.Write(outBuf)
	}
	for {
		n, rerr := r.Read(buf)
		if n > 0 {
			mono = mono[:0]
			for i := 0; i < n; i += ch {
				var s float64
				for c := 0; c < ch; c++ {
					s += float64(buf[i+c])
				}
				mono = append(mono, s/float64(ch))
			}
			var fs []float64
			if r.Info.SampleRate == SendRate {
				fs = mono
			} else {
				fs = rs.push(mono, false)
			}
			if err := emit(fs); err != nil {
				_ = w.Close()
				return Result{}, err
			}
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			_ = w.Close()
			return Result{}, rerr
		}
	}
	if r.Info.SampleRate != SendRate {
		// 入力の長さぶんの出力になるまで出す
		want := r.Info.Frames * SendRate / int64(r.Info.SampleRate)
		rest := rs.push(nil, true)
		if have := w.Frames(); have+int64(len(rest)) > want {
			rest = rest[:max(0, want-have)]
		}
		if err := emit(rest); err != nil {
			_ = w.Close()
			return Result{}, err
		}
	}
	frames := w.Frames()
	if err := w.Close(); err != nil {
		return Result{}, err
	}
	return Result{Path: out, Frames: frames, DurationMs: frames * 1000 / SendRate}, nil
}

// Chunk is one part of a split file.
type Chunk struct {
	Path       string
	OffsetMs   int64
	DurationMs int64
}

// Split splits a mono file into parts of at most maxSeconds. A file that fits is returned as is.
func Split(path string, maxSeconds int, dir string) ([]Chunk, error) {
	info, err := ReadInfo(path)
	if err != nil {
		return nil, err
	}
	per := int64(maxSeconds) * int64(info.SampleRate)
	if per <= 0 || info.Frames <= per {
		return []Chunk{{Path: path, OffsetMs: 0, DurationMs: info.DurationMs()}}, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	r, err := Open(path)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	var chunks []Chunk
	buf := make([]int16, 8192*info.Channels)
	for i, start := 0, int64(0); start < info.Frames; i, start = i+1, start+per {
		p := filepath.Join(dir, fmt.Sprintf("%03d.wav", i))
		w, err := Create(p, info.Format)
		if err != nil {
			return nil, err
		}
		left := min(per, info.Frames-start)
		for left > 0 {
			n := min(int64(len(buf)/info.Channels), left)
			got, rerr := r.Read(buf[:n*int64(info.Channels)])
			if got > 0 {
				if err := w.Write(buf[:got]); err != nil {
					_ = w.Close()
					return nil, err
				}
				left -= int64(got / info.Channels)
			}
			if rerr != nil {
				break
			}
		}
		frames := w.Frames()
		if err := w.Close(); err != nil {
			return nil, err
		}
		chunks = append(chunks, Chunk{Path: p, OffsetMs: start * 1000 / int64(info.SampleRate), DurationMs: frames * 1000 / int64(info.SampleRate)})
	}
	return chunks, nil
}

// MixInput is one track to mix.
type MixInput struct {
	Path     string
	OffsetMs int64
}

// Mix sums 16 kHz mono tracks (each starting at its offset) into one file.
func Mix(inputs []MixInput, out string) (Result, error) {
	type src struct {
		r      *Reader
		offset int64
	}
	var srcs []src
	var total int64
	defer func() {
		for _, s := range srcs {
			_ = s.r.Close()
		}
	}()
	for _, in := range inputs {
		r, err := Open(in.Path)
		if err != nil {
			return Result{}, err
		}
		if r.Info.Channels != 1 || r.Info.SampleRate != SendRate {
			_ = r.Close()
			return Result{}, fmt.Errorf("%s: mixing needs 16 kHz mono", in.Path)
		}
		off := in.OffsetMs * SendRate / 1000
		srcs = append(srcs, src{r, off})
		total = max(total, off+r.Info.Frames)
	}
	w, err := Create(out, Format{SampleRate: SendRate, Channels: 1})
	if err != nil {
		return Result{}, err
	}
	const block = 16000
	acc := make([]int32, block)
	buf := make([]int16, block)
	outBuf := make([]int16, block)
	for pos := int64(0); pos < total; pos += block {
		n := min(int64(block), total-pos)
		for i := range acc[:n] {
			acc[i] = 0
		}
		for _, s := range srcs {
			// この区間に重なる部分だけ読む
			from := max(pos, s.offset)
			if from >= pos+n {
				continue
			}
			got, _ := s.r.Read(buf[:pos+n-from])
			for i := 0; i < got; i++ {
				acc[from-pos+int64(i)] += int32(buf[i])
			}
		}
		for i := int64(0); i < n; i++ {
			outBuf[i] = clip16(float64(acc[i]))
		}
		if err := w.Write(outBuf[:n]); err != nil {
			_ = w.Close()
			return Result{}, err
		}
	}
	frames := w.Frames()
	if err := w.Close(); err != nil {
		return Result{}, err
	}
	return Result{Path: out, Frames: frames, DurationMs: frames * 1000 / SendRate}, nil
}

// SilenceThreshold is the peak (in 16-bit units, about -60 dBFS) below which a track counts as silent.
const SilenceThreshold = 33

// Peak returns the largest absolute sample of a WAV file.
func Peak(path string) (int, error) {
	r, err := Open(path)
	if err != nil {
		return 0, err
	}
	defer r.Close()
	buf := make([]int16, 16384)
	peak := 0
	for {
		n, err := r.Read(buf)
		for _, s := range buf[:n] {
			v := int(s)
			if v < 0 {
				v = -v
			}
			peak = max(peak, v)
		}
		if err != nil {
			return peak, nil
		}
	}
}
