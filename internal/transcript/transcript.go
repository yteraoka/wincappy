// Package transcript holds the provider-independent transcript (transcript.json) and writes
// transcript.md / .srt, in the same format as cappy.
package transcript

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/yteraoka/wincappy/internal/core"
	"github.com/yteraoka/wincappy/internal/l10n"
)

// TrackID is mic (you), remote (the meeting app) or mix (both mixed).
type TrackID string

const (
	Mic    TrackID = "mic"
	Remote TrackID = "remote"
	Mix    TrackID = "mix"
)

// Order sorts mic before remote before mix.
func (t TrackID) Order() int {
	switch t {
	case Mic:
		return 0
	case Remote:
		return 1
	default:
		return 2
	}
}

// Label is the speaker name in the given language.
func (t TrackID) Label(l l10n.Lang) string {
	switch t {
	case Mic:
		return l.T("Me", "自分")
	case Remote:
		return l.T("Remote", "相手")
	default:
		return l.T("Speaker", "話者")
	}
}

// DisplayName is the label in the UI language.
func (t TrackID) DisplayName() string { return t.Label(l10n.Current()) }

// Segment is one utterance.
type Segment struct {
	Track      TrackID  `json:"track"`
	Speaker    *string  `json:"speaker,omitempty"`
	StartMs    int64    `json:"start_ms"`
	EndMs      int64    `json:"end_ms"`
	Text       string   `json:"text"`
	Confidence *float64 `json:"confidence,omitempty"`
}

// SpeakerOf returns the speaker label or "".
func (s Segment) SpeakerOf() string {
	if s.Speaker == nil {
		return ""
	}
	return *s.Speaker
}

// Str returns a pointer to s, or nil when s is empty.
func Str(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// Document is transcript.json.
type Document struct {
	SessionID    string            `json:"session_id"`
	Name         *string           `json:"name,omitempty"`
	StartedAt    *string           `json:"started_at,omitempty"`
	Provider     string            `json:"provider"`
	Model        *string           `json:"model,omitempty"`
	Language     string            `json:"language"`
	Mix          bool              `json:"mix"`
	Diarization  map[string]bool   `json:"diarization"`
	GeneratedAt  string            `json:"generated_at"`
	ToolVersion  string            `json:"tool_version"`
	Segments     []Segment         `json:"segments"`
	SpeakerNames map[string]string `json:"speaker_names,omitempty"`
}

// NewDocument fills in the generation time and tool version.
func NewDocument(sessionID string, name, startedAt *string, provider string, model *string, language string, mix bool,
	diarization map[string]bool, segments []Segment) Document {
	if diarization == nil {
		diarization = map[string]bool{}
	}
	if segments == nil {
		segments = []Segment{}
	}
	return Document{SessionID: sessionID, Name: name, StartedAt: startedAt, Provider: provider, Model: model,
		Language: language, Mix: mix, Diarization: diarization, GeneratedAt: core.ISO8601(time.Now()),
		ToolVersion: core.Version, Segments: segments}
}

// Format is an output format.
type Format string

const (
	MD   Format = "md"
	JSON Format = "json"
	SRT  Format = "srt"
)

// FileName is base.<format>.
func (f Format) FileName(base string) string { return base + "." + string(f) }

// ParseFormats parses "md,json,srt".
func ParseFormats(s string) ([]Format, error) {
	var out []Format
	for _, p := range strings.Split(s, ",") {
		p = strings.ToLower(strings.TrimSpace(p))
		if p == "" {
			continue
		}
		if p == "markdown" {
			p = "md"
		}
		f := Format(p)
		if f != MD && f != JSON && f != SRT {
			return nil, core.Usage(l10n.T("Invalid output format: "+p+" (md, json, srt)", "出力形式が不正です: "+p+"（md, json, srt）"))
		}
		dup := false
		for _, o := range out {
			dup = dup || o == f
		}
		if !dup {
			out = append(out, f)
		}
	}
	if len(out) == 0 {
		return nil, core.Usage(l10n.T("Specify at least one output format (md, json, srt)", "出力形式を 1 つ以上指定してください（md, json, srt）"))
	}
	return out, nil
}

// Merge sorts the segments of all tracks by time and drops empty ones.
func Merge(perTrack [][]Segment) []Segment {
	out := []Segment{}
	for _, segs := range perTrack {
		for _, s := range segs {
			if strings.TrimSpace(s.Text) != "" {
				out = append(out, s)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.StartMs != b.StartMs {
			return a.StartMs < b.StartMs
		}
		if a.Track != b.Track {
			return a.Track.Order() < b.Track.Order()
		}
		return a.EndMs < b.EndMs
	})
	return out
}

// Naming gives display names: Me / Remote, or Remote 1, Remote 2 with diarization, and "Tanaka (Remote 1)" with a name.
type Naming struct {
	numbers map[TrackID]map[string]int
	Lang    l10n.Lang
	Names   map[string]string
}

// NewNaming numbers the speakers of each track in order of appearance.
func NewNaming(segments []Segment, lang l10n.Lang, names map[string]string) *Naming {
	n := &Naming{numbers: map[TrackID]map[string]int{}, Lang: lang, Names: map[string]string{}}
	for _, s := range segments {
		if s.Speaker == nil {
			continue
		}
		m := n.numbers[s.Track]
		if m == nil {
			m = map[string]int{}
			n.numbers[s.Track] = m
		}
		if _, ok := m[*s.Speaker]; !ok {
			m[*s.Speaker] = len(m) + 1
		}
	}
	for k, v := range names {
		if strings.TrimSpace(v) != "" {
			n.Names[k] = v
		}
	}
	return n
}

func (n *Naming) numbered(s Segment) (int, bool) {
	if s.Track == Mic || s.Speaker == nil {
		return 0, false
	}
	m := n.numbers[s.Track]
	if len(m) <= 1 {
		return 0, false
	}
	v, ok := m[*s.Speaker]
	return v, ok
}

// Key identifies the speaker: mic / remote / mix, or remote:<label> / mix:<label>.
func (n *Naming) Key(s Segment) string {
	if _, ok := n.numbered(s); ok {
		return string(s.Track) + ":" + *s.Speaker
	}
	return string(s.Track)
}

// BaseLabel is the label without a name (Me, Remote, Remote 1).
func (n *Naming) BaseLabel(s Segment) string {
	base := s.Track.Label(n.Lang)
	if v, ok := n.numbered(s); ok {
		return fmt.Sprintf("%s %d", base, v)
	}
	return base
}

// Label is the label with the name, if known.
func (n *Naming) Label(s Segment) string {
	base := n.BaseLabel(s)
	name, ok := n.Names[n.Key(s)]
	if !ok {
		return base
	}
	return n.Lang.T(name+" ("+base+")", name+"（"+base+"）")
}

// Speaker is a speaker key and its base label.
type Speaker struct {
	Key   string
	Label string
}

// Speakers lists the speakers in order of appearance.
func (n *Naming) Speakers(segments []Segment) []Speaker {
	var out []Speaker
	seen := map[string]bool{}
	for _, s := range segments {
		k := n.Key(s)
		if !seen[k] {
			seen[k] = true
			out = append(out, Speaker{Key: k, Label: n.BaseLabel(s)})
		}
	}
	return out
}

// JSONBytes encodes the document like cappy (indented, sorted keys, no escaped slashes).
func JSONBytes(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Markdown renders transcript.md in the meeting language.
func Markdown(doc Document, loc *time.Location) string {
	L := l10n.ForDocument(doc.Language)
	naming := NewNaming(doc.Segments, L, doc.SpeakerNames)
	var lines []string
	title := doc.SessionID
	if doc.Name != nil && *doc.Name != "" {
		title = *doc.Name
	}
	lines = append(lines, "# "+title, "")
	if doc.StartedAt != nil {
		if t, ok := core.ParseISO8601(*doc.StartedAt); ok {
			lines = append(lines, L.T("- Recording started: ", "- 録音開始: ")+core.LocalTime(t, loc))
		}
	}
	if len(doc.Segments) > 0 {
		var last int64
		for _, s := range doc.Segments {
			last = max(last, s.EndMs)
		}
		lines = append(lines, L.T("- Length: ", "- 長さ: ")+core.HMS(last))
	}
	via := doc.Provider
	if doc.Model != nil {
		via += " / " + *doc.Model
	}
	via += " / " + doc.Language
	if doc.Mix {
		via += L.T(" (mixed)", "（ミックス）")
	}
	lines = append(lines, L.T("- Transcription: ", "- 文字起こし: ")+via, "")
	for _, s := range doc.Segments {
		lines = append(lines, fmt.Sprintf("**[%s] %s**: %s", core.HMS(s.StartMs), naming.Label(s), s.Text), "")
	}
	return strings.Join(lines, "\n")
}

// SRTText renders transcript.srt.
func SRTText(doc Document) string {
	naming := NewNaming(doc.Segments, l10n.ForDocument(doc.Language), doc.SpeakerNames)
	var b strings.Builder
	for i, s := range doc.Segments {
		end := max(s.EndMs, s.StartMs+500)
		fmt.Fprintf(&b, "%d\n%s --> %s\n%s: %s\n\n", i+1, core.SRT(s.StartMs), core.SRT(end), naming.Label(s), s.Text)
	}
	return b.String()
}

// Write writes the document in the given formats to dir and returns the paths.
func Write(doc Document, formats []Format, dir, base string) ([]string, error) {
	if base == "" {
		base = "transcript"
	}
	var paths []string
	for _, f := range formats {
		p := filepath.Join(dir, f.FileName(base))
		var data []byte
		var err error
		switch f {
		case JSON:
			data, err = JSONBytes(doc)
		case MD:
			data = []byte(Markdown(doc, nil))
		case SRT:
			data = []byte(SRTText(doc))
		}
		if err != nil {
			return paths, err
		}
		if err := core.WriteFileAtomic(p, data); err != nil {
			return paths, err
		}
		paths = append(paths, p)
	}
	return paths, nil
}

// Joiner returns "" for languages written without spaces between words (Japanese, Chinese, Thai, ...).
func Joiner(language string) string {
	l := strings.ToLower(language)
	for _, p := range []string{"ja", "zh", "cmn", "yue", "th", "lo", "my", "km"} {
		if l == p || strings.HasPrefix(l, p+"-") {
			return ""
		}
	}
	return " "
}

// TimedWord is a word with times, used to split long utterances.
type TimedWord struct {
	StartMs, EndMs int64
	Text           string
}

// MaxSegmentMs is the longest utterance before it is split at word boundaries.
const MaxSegmentMs int64 = 30_000

// Groups splits words at 30 seconds, and after 5 seconds at sentence ends or pauses of 0.8 seconds.
func Groups(words []TimedWord) [][2]int {
	var out [][2]int
	begin := 0
	for i := 1; i < len(words); i++ {
		prev := words[i-1]
		pause := words[i].StartMs - prev.EndMs
		length := prev.EndMs - words[begin].StartMs
		sentenceEnd := false
		for _, p := range []string{"。", "？", "！", ".", "?", "!"} {
			if strings.HasSuffix(prev.Text, p) {
				sentenceEnd = true
			}
		}
		if length >= MaxSegmentMs || (length >= 5_000 && (sentenceEnd || pause >= 800)) {
			out = append(out, [2]int{begin, i})
			begin = i
		}
	}
	if begin < len(words) {
		out = append(out, [2]int{begin, len(words)})
	}
	return out
}

// NormalizeLabel removes whitespace (including full-width) and lowercases.
func NormalizeLabel(s string) string {
	var b strings.Builder
	for _, r := range s {
		if !unicode.IsSpace(r) && r != '　' {
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}
