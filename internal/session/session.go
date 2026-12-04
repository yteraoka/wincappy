// Package session reads and writes session.json, which keeps every state from recording to summary,
// in the same layout as cappy.
package session

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/yteraoka/wincappy/internal/core"
	"github.com/yteraoka/wincappy/internal/l10n"
	tr "github.com/yteraoka/wincappy/internal/transcript"
)

// FileName is the state file in a session directory.
const FileName = "session.json"

// Target is what was recorded.
type Target struct {
	// Kind is app (by executable name), pid or system.
	Kind string `json:"kind"`
	// App is the executable name (Zoom.exe). Stored as bundle_id for compatibility with cappy.
	App         *string `json:"bundle_id,omitempty"`
	PID         *int32  `json:"pid,omitempty"`
	MatchedPIDs []int32 `json:"matched_pids,omitempty"`
}

// Track is one recorded track.
type Track struct {
	ID         tr.TrackID `json:"id"`
	File       string     `json:"file"`
	SampleRate float64    `json:"sample_rate"`
	Channels   int        `json:"channels"`
	OffsetMs   int64      `json:"offset_ms"`
	Frames     *int64     `json:"frames,omitempty"`
	DurationMs *int64     `json:"duration_ms,omitempty"`
	SendFile   *string    `json:"send_file,omitempty"`
	DeviceUID  *string    `json:"device_uid,omitempty"`
	DeviceName *string    `json:"device_name,omitempty"`
}

// Gap is a period that was not recorded (filled with silence).
type Gap struct {
	StartMs int64  `json:"start_ms"`
	EndMs   int64  `json:"end_ms"`
	Reason  string `json:"reason"`
}

// Marker is a mark added with Enter while recording.
type Marker struct {
	AtMs  int64   `json:"at_ms"`
	Label *string `json:"label,omitempty"`
}

// Screenshot is a screenshot taken while recording.
type Screenshot struct {
	AtMs  int64   `json:"at_ms"`
	File  string  `json:"file"`
	App   *string `json:"bundle_id,omitempty"`
	Title *string `json:"title,omitempty"`
}

// Mute is a period with the microphone muted (EndMs is nil while muted).
type Mute struct {
	StartMs int64  `json:"start_ms"`
	EndMs   *int64 `json:"end_ms,omitempty"`
}

// ApplyMute records a mute or unmute at atMs.
func ApplyMute(mutes []Mute, muted bool, atMs int64) []Mute {
	if muted {
		if n := len(mutes); n > 0 && mutes[n-1].EndMs == nil {
			return mutes
		}
		return append(mutes, Mute{StartMs: atMs})
	}
	if n := len(mutes); n > 0 && mutes[n-1].EndMs == nil {
		end := max(mutes[n-1].StartMs, atMs)
		mutes[n-1].EndMs = &end
	}
	return mutes
}

// Recording states.
const (
	StateRecording = "recording"
	StateFinalized = "finalized"
	StateConverted = "converted"
)

// Recording is the state of the recording.
type Recording struct {
	State          string  `json:"state"`
	StopReason     *string `json:"stop_reason,omitempty"`
	DroppedBuffers *int    `json:"dropped_buffers,omitempty"`
	OutputDevice   *string `json:"output_device_uid,omitempty"`
	SendFormat     *string `json:"send_format,omitempty"`
	RecoveredAt    *string `json:"recovered_at,omitempty"`
}

// Job states.
const (
	JobPending = "pending"
	JobRunning = "running"
	JobDone    = "done"
	JobFailed  = "failed"
)

// JobHandle is a job submitted to a provider, with what is needed to resume it.
type JobHandle struct {
	Provider string            `json:"provider"`
	Track    tr.TrackID        `json:"track"`
	ID       string            `json:"id"`
	Info     map[string]string `json:"info"`
}

// TranscriptionJob is the job of one track.
type TranscriptionJob struct {
	Track       tr.TrackID `json:"track"`
	State       string     `json:"state"`
	Handle      *JobHandle `json:"handle,omitempty"`
	Diarization *bool      `json:"diarization,omitempty"`
	Note        *string    `json:"note,omitempty"`
	Error       *string    `json:"error,omitempty"`
	SubmittedAt *string    `json:"submitted_at,omitempty"`
	CompletedAt *string    `json:"completed_at,omitempty"`
}

// Transcription is the state of the transcription.
type Transcription struct {
	Provider  string             `json:"provider"`
	Model     *string            `json:"model,omitempty"`
	Language  string             `json:"language"`
	Location  *string            `json:"location,omitempty"`
	Mix       bool               `json:"mix"`
	State     string             `json:"state"`
	Jobs      []TranscriptionJob `json:"jobs"`
	Error     *string            `json:"error,omitempty"`
	UpdatedAt *string            `json:"updated_at,omitempty"`
	CleanedUp *bool              `json:"cleaned_up,omitempty"`
}

// Summary is the state of the summary (never the summary text).
type Summary struct {
	Provider         string  `json:"provider"`
	Model            string  `json:"model"`
	Region           *string `json:"region,omitempty"`
	State            string  `json:"state"`
	File             *string `json:"file,omitempty"`
	TranscriptDigest *string `json:"transcript_digest,omitempty"`
	Prompt           *string `json:"prompt,omitempty"`
	PromptDigest     *string `json:"prompt_digest,omitempty"`
	InputTokens      *int    `json:"input_tokens,omitempty"`
	OutputTokens     *int    `json:"output_tokens,omitempty"`
	StopReason       *string `json:"stop_reason,omitempty"`
	Note             *string `json:"note,omitempty"`
	Error            *string `json:"error,omitempty"`
	UpdatedAt        *string `json:"updated_at,omitempty"`
}

// SpeakerGuess is an inferred speaker name.
type SpeakerGuess struct {
	Key        string  `json:"key"`
	Label      string  `json:"label"`
	Name       *string `json:"name,omitempty"`
	Confidence *string `json:"confidence,omitempty"`
	Evidence   *string `json:"evidence,omitempty"`
}

// Speakers is the state of the speaker names.
type Speakers struct {
	State          string            `json:"state"`
	Provider       *string           `json:"provider,omitempty"`
	Model          *string           `json:"model,omitempty"`
	Source         *string           `json:"source,omitempty"`
	SegmentsDigest *string           `json:"segments_digest,omitempty"`
	Guesses        []SpeakerGuess    `json:"guesses"`
	Manual         map[string]string `json:"manual"`
	InputTokens    *int              `json:"input_tokens,omitempty"`
	OutputTokens   *int              `json:"output_tokens,omitempty"`
	Error          *string           `json:"error,omitempty"`
	UpdatedAt      *string           `json:"updated_at,omitempty"`
}

// Metadata is session.json.
type Metadata struct {
	ID            string          `json:"id"`
	Name          *string         `json:"name,omitempty"`
	StartedAt     *string         `json:"started_at,omitempty"`
	EndedAt       *string         `json:"ended_at,omitempty"`
	Targets       []Target        `json:"targets"`
	Tracks        []Track         `json:"tracks"`
	Gaps          []Gap           `json:"gaps"`
	Markers       []Marker        `json:"markers"`
	MicMutes      []Mute          `json:"mic_mutes,omitempty"`
	Screenshots   []Screenshot    `json:"screenshots,omitempty"`
	Recording     Recording       `json:"recording"`
	Transcription *Transcription  `json:"transcription,omitempty"`
	Summary       *Summary        `json:"summary,omitempty"`
	Speakers      *Speakers       `json:"speakers,omitempty"`
	Live          json.RawMessage `json:"live,omitempty"`
	Profile       *string         `json:"profile,omitempty"`
	ToolVersion   string          `json:"tool_version"`
}

// NewMetadata starts a session in the recording state.
func NewMetadata(id string, name *string) Metadata {
	return Metadata{ID: id, Name: name, Targets: []Target{}, Tracks: []Track{}, Gaps: []Gap{}, Markers: []Marker{},
		Recording: Recording{State: StateRecording}, ToolVersion: core.Version}
}

// Track returns the track with the id.
func (m *Metadata) Track(id tr.TrackID) *Track {
	for i := range m.Tracks {
		if m.Tracks[i].ID == id {
			return &m.Tracks[i]
		}
	}
	return nil
}

// DurationMs is the longest track.
func (m *Metadata) DurationMs() (int64, bool) {
	var d int64
	ok := false
	for _, t := range m.Tracks {
		if t.DurationMs != nil {
			d = max(d, *t.DurationMs)
			ok = true
		}
	}
	return d, ok
}

// Store reads and writes session.json in a session directory.
type Store struct {
	Dir  string
	mu   sync.Mutex
	meta Metadata
}

// NewStore wraps metadata for a directory (not yet saved).
func NewStore(dir string, meta Metadata) *Store { return &Store{Dir: dir, meta: meta} }

// Open reads session.json.
func Open(dir string) (*Store, error) {
	p := filepath.Join(dir, FileName)
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, core.Usage(l10n.T("session.json not found: "+dir, "session.json がありません: "+dir),
			l10n.T("If the session ended abnormally, run `wincappy recover "+dir+"`", "異常終了したセッションなら `wincappy recover "+dir+"` を実行してください"))
	}
	var m Metadata
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, core.Usage(l10n.T("Cannot read session.json: "+p+": "+err.Error(), "session.json を読めません: "+p+": "+err.Error()),
			l10n.T("Recreate it with `wincappy recover "+dir+"`", "`wincappy recover "+dir+"` で再生成できます"))
	}
	return &Store{Dir: dir, meta: m}, nil
}

// Meta returns a copy of the metadata.
func (s *Store) Meta() Metadata {
	s.mu.Lock()
	defer s.mu.Unlock()
	return clone(s.meta)
}

func clone(m Metadata) Metadata {
	data, _ := json.Marshal(m)
	var c Metadata
	_ = json.Unmarshal(data, &c)
	return c
}

// Update changes the metadata and saves it.
func (s *Store) Update(body func(m *Metadata)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	body(&s.meta)
	data, err := tr.JSONBytes(s.meta)
	if err != nil {
		return err
	}
	return core.WriteFileAtomic(filepath.Join(s.Dir, FileName), data)
}

// Save writes the metadata.
func (s *Store) Save() error { return s.Update(func(*Metadata) {}) }

// Path returns a path in the session directory.
func (s *Store) Path(file string) string { return filepath.Join(s.Dir, file) }

// DirectoryName is "2026-11-11T1000_weekly-sync".
func DirectoryName(start time.Time, name string) string {
	base := start.Format("2006-01-02T1504")
	if name != "" {
		base += "_" + Sanitize(name)
	}
	return base
}

// Sanitize keeps letters, digits, - _ . and turns spaces, slashes and colons into -.
func Sanitize(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' || r == '.':
			b.WriteRune(r)
		case r == ' ' || r == '/' || r == ':' || r == '\\':
			b.WriteRune('-')
		}
	}
	out := strings.TrimLeft(b.String(), ".")
	out = strings.TrimRight(out, ". ") // Windows はファイル名の末尾の . や空白を許さない
	if out == "" {
		return "session"
	}
	rs := []rune(out)
	if len(rs) > 80 {
		rs = rs[:80]
	}
	return string(rs)
}

// CreateDirectory creates the session directory under parent (adding -2, -3 when it exists).
func CreateDirectory(parent string, start time.Time, name string) (string, error) {
	if err := core.CreatePrivateDir(parent); err != nil {
		return "", err
	}
	base := DirectoryName(start, name)
	candidate := filepath.Join(parent, base)
	for n := 2; core.Exists(candidate); n++ {
		candidate = filepath.Join(parent, fmt.Sprintf("%s-%d", base, n))
	}
	if err := core.CreatePrivateDir(candidate); err != nil {
		return "", err
	}
	return candidate, nil
}

// NameFromDirectory returns the name part of a directory name (after the first _).
func NameFromDirectory(dir string) string {
	n := filepath.Base(dir)
	if i := strings.IndexByte(n, '_'); i >= 0 {
		return n[i+1:]
	}
	return ""
}

// StartFromDirectory parses the start time from a directory name.
func StartFromDirectory(dir string) (time.Time, bool) {
	n := filepath.Base(dir)
	if len(n) < 15 {
		return time.Time{}, false
	}
	t, err := time.ParseInLocation("2006-01-02T1504", n[:15], time.Local)
	return t, err == nil
}

// Ptr returns a pointer to v.
func Ptr[T any](v T) *T { return &v }

// Now returns the current time as ISO 8601.
func Now() *string { return Ptr(core.ISO8601(time.Now())) }
