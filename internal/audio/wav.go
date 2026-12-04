// Package audio writes and reads 16-bit PCM WAV files and makes the files to send
// (16 kHz, mono, 16 bit): resampling, splitting, mixing and silence checks.
package audio

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
)

// Format of a 16-bit PCM WAV file.
type Format struct {
	SampleRate int
	Channels   int
}

// BytesPerFrame is 2 bytes per channel.
func (f Format) BytesPerFrame() int { return 2 * f.Channels }

const headerSize = 44

func header(f Format, dataBytes int64) []byte {
	h := make([]byte, headerSize)
	copy(h[0:], "RIFF")
	riff := dataBytes + headerSize - 8
	if riff > 0xFFFFFFFF {
		riff = 0xFFFFFFFF
	}
	binary.LittleEndian.PutUint32(h[4:], uint32(riff))
	copy(h[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(h[16:], 16)
	binary.LittleEndian.PutUint16(h[20:], 1)
	binary.LittleEndian.PutUint16(h[22:], uint16(f.Channels))
	binary.LittleEndian.PutUint32(h[24:], uint32(f.SampleRate))
	binary.LittleEndian.PutUint32(h[28:], uint32(f.SampleRate*f.BytesPerFrame()))
	binary.LittleEndian.PutUint16(h[32:], uint16(f.BytesPerFrame()))
	binary.LittleEndian.PutUint16(h[34:], 16)
	copy(h[36:], "data")
	if dataBytes > 0xFFFFFFFF {
		dataBytes = 0xFFFFFFFF
	}
	binary.LittleEndian.PutUint32(h[40:], uint32(dataBytes))
	return h
}

// Writer appends 16-bit PCM frames to a WAV file. The header is updated on Flush and Close,
// so a recording that ends abnormally keeps most of its audio (and `recover` fixes the rest).
type Writer struct {
	mu     sync.Mutex
	f      *os.File
	w      *bufio.Writer
	format Format
	frames int64
	buf    []byte
}

// Create creates a WAV file.
func Create(path string, f Format) (*Writer, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if _, err := file.Write(header(f, 0)); err != nil {
		_ = file.Close()
		return nil, err
	}
	return &Writer{f: file, w: bufio.NewWriterSize(file, 1<<16), format: f}, nil
}

// Format returns the format.
func (w *Writer) Format() Format { return w.format }

// Frames returns the number of frames written.
func (w *Writer) Frames() int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.frames
}

// Write appends interleaved samples (len must be a multiple of the channel count).
func (w *Writer) Write(samples []int16) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil {
		return errors.New("wav: closed")
	}
	n := len(samples) * 2
	if cap(w.buf) < n {
		w.buf = make([]byte, n)
	}
	b := w.buf[:n]
	for i, s := range samples {
		binary.LittleEndian.PutUint16(b[2*i:], uint16(s))
	}
	if _, err := w.w.Write(b); err != nil {
		return err
	}
	w.frames += int64(len(samples) / w.format.Channels)
	return nil
}

// WriteSilence appends frames of silence.
func (w *Writer) WriteSilence(frames int64) error {
	const block = 4800
	zero := make([]int16, block*w.format.Channels)
	for frames > 0 {
		n := min(frames, block)
		if err := w.Write(zero[:int(n)*w.format.Channels]); err != nil {
			return err
		}
		frames -= n
	}
	return nil
}

// Flush writes buffered data and updates the header.
func (w *Writer) Flush() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.flushLocked()
}

func (w *Writer) flushLocked() error {
	if w.f == nil {
		return nil
	}
	if err := w.w.Flush(); err != nil {
		return err
	}
	if _, err := w.f.WriteAt(header(w.format, w.frames*int64(w.format.BytesPerFrame())), 0); err != nil {
		return err
	}
	return nil
}

// Close finalizes the file.
func (w *Writer) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil {
		return nil
	}
	err := w.flushLocked()
	if serr := w.f.Sync(); err == nil {
		err = serr
	}
	if cerr := w.f.Close(); err == nil {
		err = cerr
	}
	w.f = nil
	return err
}

// Info describes a WAV file.
type Info struct {
	Format
	DataOffset int64
	Frames     int64
}

// DurationMs is the length in milliseconds.
func (i Info) DurationMs() int64 {
	if i.SampleRate == 0 {
		return 0
	}
	return i.Frames * 1000 / int64(i.SampleRate)
}

// ReadInfo reads the header of a 16-bit PCM WAV file. The data size is taken from the file size
// when the header says 0 or more than the file holds (a recording that ended abnormally).
func ReadInfo(path string) (Info, error) {
	f, err := os.Open(path)
	if err != nil {
		return Info{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return Info{}, err
	}
	var hdr [12]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil || string(hdr[0:4]) != "RIFF" || string(hdr[8:12]) != "WAVE" {
		return Info{}, fmt.Errorf("%s: not a WAV file", path)
	}
	var info Info
	gotFmt := false
	pos := int64(12)
	for {
		var ch [8]byte
		if _, err := f.ReadAt(ch[:], pos); err != nil {
			return Info{}, fmt.Errorf("%s: no data chunk", path)
		}
		id := string(ch[0:4])
		size := int64(binary.LittleEndian.Uint32(ch[4:]))
		body := pos + 8
		switch id {
		case "fmt ":
			b := make([]byte, 16)
			if _, err := f.ReadAt(b, body); err != nil {
				return Info{}, err
			}
			tag := binary.LittleEndian.Uint16(b[0:])
			bits := binary.LittleEndian.Uint16(b[14:])
			if (tag != 1 && tag != 0xFFFE) || bits != 16 {
				return Info{}, fmt.Errorf("%s: only 16-bit PCM is supported", path)
			}
			info.Channels = int(binary.LittleEndian.Uint16(b[2:]))
			info.SampleRate = int(binary.LittleEndian.Uint32(b[4:]))
			gotFmt = true
		case "data":
			if !gotFmt || info.Channels == 0 {
				return Info{}, fmt.Errorf("%s: no fmt chunk", path)
			}
			info.DataOffset = body
			avail := st.Size() - body
			if size == 0 || size > avail || size == 0xFFFFFFFF {
				size = avail
			}
			info.Frames = size / int64(info.BytesPerFrame())
			return info, nil
		}
		pos = body + size + size%2
	}
}

// Repair rewrites the header from the file size. It returns true when the header changed.
func Repair(path string) (bool, error) {
	info, err := ReadInfo(path)
	if err != nil {
		return false, err
	}
	if info.DataOffset != headerSize {
		return false, nil
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return false, err
	}
	defer f.Close()
	old := make([]byte, headerSize)
	if _, err := f.ReadAt(old, 0); err != nil {
		return false, err
	}
	dataBytes := info.Frames * int64(info.BytesPerFrame())
	h := header(info.Format, dataBytes)
	if string(old) == string(h) {
		return false, nil
	}
	if _, err := f.WriteAt(h, 0); err != nil {
		return false, err
	}
	// 途中で切れたフレームを落とす
	if err := f.Truncate(headerSize + dataBytes); err != nil {
		return true, err
	}
	return true, nil
}

// Reader reads frames of a WAV file.
type Reader struct {
	f    *os.File
	r    *bufio.Reader
	Info Info
	left int64
}

// Open opens a WAV file for reading.
func Open(path string) (*Reader, error) {
	info, err := ReadInfo(path)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	if _, err := f.Seek(info.DataOffset, io.SeekStart); err != nil {
		_ = f.Close()
		return nil, err
	}
	return &Reader{f: f, r: bufio.NewReaderSize(f, 1<<16), Info: info, left: info.Frames}, nil
}

// Read reads up to len(dst)/channels frames of interleaved samples. It returns io.EOF at the end.
func (r *Reader) Read(dst []int16) (int, error) {
	ch := r.Info.Channels
	frames := int64(len(dst) / ch)
	if frames > r.left {
		frames = r.left
	}
	if frames == 0 {
		return 0, io.EOF
	}
	b := make([]byte, frames*int64(ch)*2)
	n, err := io.ReadFull(r.r, b)
	got := n / (2 * ch)
	for i := 0; i < got*ch; i++ {
		dst[i] = int16(binary.LittleEndian.Uint16(b[2*i:]))
	}
	r.left -= int64(got)
	if err != nil && got == 0 {
		return 0, io.EOF
	}
	return got * ch, nil
}

// Close closes the file.
func (r *Reader) Close() error { return r.f.Close() }

// WriteMono writes a 16 kHz mono file in one go (tests and small files).
func WriteMono(path string, rate int, samples []int16) error {
	w, err := Create(path, Format{SampleRate: rate, Channels: 1})
	if err != nil {
		return err
	}
	if err := w.Write(samples); err != nil {
		_ = w.Close()
		return err
	}
	return w.Close()
}

// SilenceWAV returns a 16 kHz mono WAV of silence (doctor checks).
func SilenceWAV(seconds int) []byte {
	n := int64(16000 * 2 * seconds)
	out := header(Format{SampleRate: 16000, Channels: 1}, n)
	return append(out, make([]byte, n)...)
}
