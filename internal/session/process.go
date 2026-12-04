package session

import (
	"fmt"
	"os"
	"time"

	"github.com/google/uuid"

	"github.com/yteraoka/wincappy/internal/audio"
	"github.com/yteraoka/wincappy/internal/core"
	"github.com/yteraoka/wincappy/internal/l10n"
	tr "github.com/yteraoka/wincappy/internal/transcript"
)

// SendFileName is the file to send for a track (remote-16k.wav).
func SendFileName(id tr.TrackID) string { return string(id) + "-16k.wav" }

// OriginalFileName is the recording of a track (remote.wav).
func OriginalFileName(id tr.TrackID) string { return string(id) + ".wav" }

// Convert creates the files to send (16 kHz, mono, 16 bit) from the recordings.
func Convert(s *Store) error {
	meta := s.Meta()
	results := map[tr.TrackID]audio.Result{}
	for _, t := range meta.Tracks {
		if t.ID == tr.Mix {
			continue
		}
		in := s.Path(t.File)
		if !core.Exists(in) {
			core.Log.Warn(l10n.T("Skipping the conversion because "+t.File+" is missing", t.File+" がないため変換を省略します"))
			continue
		}
		r, err := audio.ConvertToSend(in, s.Path(SendFileName(t.ID)))
		if err != nil {
			return core.IO(l10n.T("Cannot create the file to send from "+t.File+": "+err.Error(), t.File+" から送信用ファイルを作れません: "+err.Error()))
		}
		results[t.ID] = r
		core.Log.Info(fmt.Sprintf("Created the file to send %s duration=%dms", SendFileName(t.ID), r.DurationMs))
	}
	return s.Update(func(m *Metadata) {
		for i := range m.Tracks {
			if _, ok := results[m.Tracks[i].ID]; ok {
				m.Tracks[i].SendFile = Ptr(SendFileName(m.Tracks[i].ID))
			}
		}
		m.Recording.State = StateConverted
		m.Recording.SendFormat = Ptr("wav 16000Hz mono 16bit")
	})
}

// Silent reports whether every recorded track is completely silent.
func Silent(s *Store) bool {
	meta := s.Meta()
	any := false
	for _, t := range meta.Tracks {
		if t.ID == tr.Mix {
			continue
		}
		p := s.Path(t.File)
		if t.SendFile != nil && core.Exists(s.Path(*t.SendFile)) {
			p = s.Path(*t.SendFile)
		}
		peak, err := audio.Peak(p)
		if err != nil {
			return false
		}
		any = true
		if peak >= audio.SilenceThreshold {
			return false
		}
	}
	return any
}

// RecoveryReport describes what recover did.
type RecoveryReport struct {
	RebuiltSessionJSON bool
	RepairedFiles      []string
	Durations          map[tr.TrackID]int64
}

// Recover repairs a session that ended abnormally and recreates the files to send and session.json.
func Recover(dir string) (*RecoveryReport, error) {
	rep := &RecoveryReport{Durations: map[tr.TrackID]int64{}}
	s, err := Open(dir)
	if err != nil {
		rep.RebuiltSessionJSON = true
		meta := NewMetadata(uuid.NewString(), nil)
		if n := NameFromDirectory(dir); n != "" {
			meta.Name = &n
		}
		if t, ok := StartFromDirectory(dir); ok {
			meta.StartedAt = Ptr(core.ISO8601(t))
		}
		s = NewStore(dir, meta)
	}
	meta := s.Meta()
	tracks := meta.Tracks
	for _, id := range []tr.TrackID{tr.Remote, tr.Mic} {
		found := false
		for _, t := range tracks {
			found = found || t.ID == id
		}
		if !found && core.Exists(s.Path(OriginalFileName(id))) {
			tracks = append(tracks, Track{ID: id, File: OriginalFileName(id)})
		}
	}
	if len(tracks) == 0 {
		return nil, core.Usage(l10n.T("No recordings (remote.wav / mic.wav) in "+dir, dir+" に録音ファイル（remote.wav / mic.wav）がありません"))
	}
	var latest time.Time
	for i := range tracks {
		if tracks[i].ID == tr.Mix {
			continue
		}
		p := s.Path(tracks[i].File)
		if !core.Exists(p) {
			continue
		}
		changed, err := audio.Repair(p)
		if err != nil {
			return nil, core.IO(l10n.T("Could not repair "+tracks[i].File+": "+err.Error(), tracks[i].File+" を修復できませんでした: "+err.Error()))
		}
		if changed {
			rep.RepairedFiles = append(rep.RepairedFiles, tracks[i].File)
		}
		info, err := audio.ReadInfo(p)
		if err != nil {
			return nil, core.IO(l10n.T("Could not read "+tracks[i].File+": "+err.Error(), tracks[i].File+" を読めません: "+err.Error()))
		}
		tracks[i].SampleRate = float64(info.SampleRate)
		tracks[i].Channels = info.Channels
		tracks[i].Frames = Ptr(info.Frames)
		tracks[i].DurationMs = Ptr(info.DurationMs())
		rep.Durations[tracks[i].ID] = info.DurationMs()
		if st, err := os.Stat(p); err == nil && st.ModTime().After(latest) {
			latest = st.ModTime()
		}
	}
	err = s.Update(func(m *Metadata) {
		var kept []Track
		for _, t := range tracks {
			if t.ID != tr.Mix {
				kept = append(kept, t)
			}
		}
		m.Tracks = kept
		if m.EndedAt == nil {
			var maxMs int64
			for _, d := range rep.Durations {
				maxMs = max(maxMs, d)
			}
			if m.StartedAt != nil {
				if st, ok := core.ParseISO8601(*m.StartedAt); ok {
					m.EndedAt = Ptr(core.ISO8601(st.Add(time.Duration(maxMs) * time.Millisecond)))
				}
			} else if !latest.IsZero() {
				m.EndedAt = Ptr(core.ISO8601(latest))
			}
		}
		if m.Recording.State == StateRecording {
			m.Recording.StopReason = Ptr("recovered")
		}
		if micMs, ok := rep.Durations[tr.Mic]; ok {
			m.MicMutes = ApplyMute(m.MicMutes, false, micMs)
		}
		m.Recording.State = StateFinalized
		m.Recording.RecoveredAt = Now()
	})
	if err != nil {
		return nil, err
	}
	if err := Convert(s); err != nil {
		return nil, err
	}
	return rep, nil
}
