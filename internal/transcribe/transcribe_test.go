package transcribe

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yteraoka/wincappy/internal/audio"
	"github.com/yteraoka/wincappy/internal/session"
	tr "github.com/yteraoka/wincappy/internal/transcript"
)

type stub struct {
	polls    int
	cleaned  int
	diarFail bool
}

func (s *stub) Name() string  { return "stub" }
func (s *stub) Model() string { return "m1" }
func (s *stub) Submit(_ context.Context, t Track, o Options) (session.JobHandle, error) {
	return session.JobHandle{Provider: "stub", Track: t.ID, ID: string(t.ID), Info: map[string]string{"diarization": boolStr(o.Diarization)}}, nil
}
func boolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}
func (s *stub) Status(_ context.Context, h session.JobHandle) (Status, error) {
	s.polls++
	if s.diarFail && h.Info["diarization"] == "true" {
		return Status{State: session.JobFailed, Message: "speaker diarization is not supported"}, nil
	}
	if s.polls < 3 {
		return Status{State: session.JobRunning, Progress: 50}, nil
	}
	return Status{State: session.JobDone}, nil
}
func (s *stub) Result(_ context.Context, h session.JobHandle) ([]tr.Segment, error) {
	sp := "A"
	return []tr.Segment{{Track: h.Track, Speaker: &sp, StartMs: map[tr.TrackID]int64{tr.Mic: 100, tr.Remote: 50}[h.Track], EndMs: 900, Text: "hi " + string(h.Track)}}, nil
}
func (s *stub) Cleanup(context.Context, session.JobHandle) error { s.cleaned++; return nil }

func newSession(t *testing.T) *session.Store {
	dir := t.TempDir()
	meta := session.NewMetadata("sid", session.Ptr("test"))
	for _, id := range []tr.TrackID{tr.Remote, tr.Mic} {
		p := filepath.Join(dir, session.OriginalFileName(id))
		w, _ := audio.Create(p, audio.Format{SampleRate: 48000, Channels: 2})
		w.Write(make([]int16, 48000*2))
		_ = w.Close()
		meta.Tracks = append(meta.Tracks, session.Track{ID: id, File: session.OriginalFileName(id), SampleRate: 48000, Channels: 2})
	}
	meta.Recording.State = session.StateFinalized
	s := session.NewStore(dir, meta)
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	return s
}

func noSleep(context.Context, time.Duration) error { return nil }

func TestTranscriber(t *testing.T) {
	s := newSession(t)
	p := &stub{}
	tx := &Transcriber{Store: s, Provider: p, Sleep: noSleep, Opts: RunOptions{Language: "en-US", Formats: []tr.Format{tr.MD}, Diarization: true, Cleanup: true}}
	paths, err := tx.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 1 || !strings.HasSuffix(paths[0], "transcript.md") {
		t.Fatal(paths)
	}
	doc, err := LoadDocument(s.Path("transcript.json"))
	if err != nil || len(doc.Segments) != 2 || doc.Segments[0].Track != tr.Remote || !doc.Diarization["remote"] {
		t.Fatalf("%+v %v", doc, err)
	}
	m := s.Meta()
	if m.Transcription.State != session.JobDone || m.Recording.State != session.StateConverted || p.cleaned != 2 {
		t.Fatalf("%+v", m.Transcription)
	}
	// 2 回目は出力し直すだけ
	p2 := &stub{}
	if _, err := (&Transcriber{Store: s, Provider: p2, Sleep: noSleep, Opts: RunOptions{Language: "en-US", Formats: []tr.Format{tr.MD}}}).Run(context.Background()); err != nil || p2.polls != 0 {
		t.Fatal(err, p2.polls)
	}
}

func TestTranscriberDiarizationRetry(t *testing.T) {
	s := newSession(t)
	p := &stub{diarFail: true}
	tx := &Transcriber{Store: s, Provider: p, Sleep: noSleep, Opts: RunOptions{Language: "en-US", Formats: []tr.Format{tr.JSON}, Diarization: true}}
	if _, err := tx.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, j := range s.Meta().Transcription.Jobs {
		if j.Track == tr.Remote && (j.Diarization == nil || *j.Diarization || j.Note == nil) {
			t.Fatalf("%+v", j)
		}
	}
}

func TestTranscriberMix(t *testing.T) {
	s := newSession(t)
	tx := &Transcriber{Store: s, Provider: &stub{}, Sleep: noSleep, Opts: RunOptions{Language: "ja-JP", Mix: true, Formats: []tr.Format{tr.SRT}}}
	if _, err := tx.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(s.Meta().Transcription.Jobs) != 1 || s.Meta().Transcription.Jobs[0].Track != tr.Mix {
		t.Fatalf("%+v", s.Meta().Transcription)
	}
	if _, err := os.Stat(s.Path("mix-16k.wav")); err != nil {
		t.Fatal(err)
	}
}

func TestParseGemini(t *testing.T) {
	resp := `{"candidates":[{"finishReason":"STOP","content":{"parts":[
	 {"audioTranscription":{"text":"こんにちは。","speakerLabel":"1","startOffset":"1.5s","endOffset":"2.5s"}},
	 {"text":"はい","audioTranscription":{"speakerLabel":"2","words":[{"word":"は","startOffset":"3s","endOffset":"3.2s"},{"word":"い","startOffset":"3.2s","endOffset":"3.4s"}]}},
	 {"thought":true,"text":"ignored"}]}}]}`
	var obj map[string]any
	json.Unmarshal([]byte(resp), &obj)
	segs, err := ParseGemini(obj, tr.Remote, 1000, 60000, "ja-JP")
	if err != nil || len(segs) != 2 {
		t.Fatal(segs, err)
	}
	if segs[0].StartMs != 2500 || *segs[0].Speaker != "1" || segs[1].StartMs != 4000 || segs[1].EndMs != 4400 || segs[1].Text != "はい" {
		t.Fatalf("%+v", segs)
	}
	json.Unmarshal([]byte(`{"candidates":[{"finishReason":"SAFETY"}]}`), &obj)
	if _, err := ParseGemini(obj, tr.Remote, 0, 0, "ja-JP"); err == nil {
		t.Fatal("SAFETY")
	}
}

func TestParseAmazon(t *testing.T) {
	data := `{"results":{"items":[
	 {"type":"pronunciation","start_time":"0.0","end_time":"0.5","speaker_label":"spk_0","alternatives":[{"content":"Hello","confidence":"0.9"}]},
	 {"type":"punctuation","alternatives":[{"content":"."}]},
	 {"type":"pronunciation","start_time":"1.0","end_time":"1.5","speaker_label":"spk_1","alternatives":[{"content":"Hi","confidence":"0.8"}]}]}}`
	segs, err := ParseAmazon([]byte(data), tr.Remote, 100, "en-US")
	if err != nil || len(segs) != 2 || segs[0].Text != "Hello." || *segs[1].Speaker != "spk_1" || segs[1].StartMs != 1100 {
		t.Fatalf("%+v %v", segs, err)
	}
}

func TestParseAzure(t *testing.T) {
	data := `{"phrases":[{"offsetMilliseconds":1000,"durationMilliseconds":2000,"text":"Hello there","speaker":1,"confidence":0,
	  "words":[{"text":"Hello","offsetMilliseconds":1000,"durationMilliseconds":500,"speaker":1},{"text":"there","offsetMilliseconds":1600,"durationMilliseconds":400,"speaker":2}]}]}`
	var obj map[string]any
	json.Unmarshal([]byte(data), &obj)
	segs := ParseAzure(obj, tr.Remote, 0, 10000, "en-US", true)
	if len(segs) != 2 || *segs[0].Speaker != "1" || *segs[1].Speaker != "2" || segs[0].Confidence != nil {
		t.Fatalf("%+v", segs)
	}
	segs = ParseAzure(obj, tr.Remote, 0, 10000, "en-US", false)
	if len(segs) != 1 || segs[0].Speaker != nil || segs[0].Text != "Hello there" {
		t.Fatalf("%+v", segs)
	}
}
