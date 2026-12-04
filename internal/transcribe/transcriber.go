package transcribe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/yteraoka/wincappy/internal/audio"
	"github.com/yteraoka/wincappy/internal/cloud"
	"github.com/yteraoka/wincappy/internal/core"
	"github.com/yteraoka/wincappy/internal/l10n"
	"github.com/yteraoka/wincappy/internal/session"
	tr "github.com/yteraoka/wincappy/internal/transcript"
)

// RunOptions of a transcription.
type RunOptions struct {
	Language       string
	Mix            bool
	Formats        []tr.Format
	Diarization    bool
	WordTimestamps bool
	MaxSpeakers    int
	Cleanup        bool
	Force          bool
	Location       string
	BackupExisting bool
	PollInitial    time.Duration
	PollMax        time.Duration
}

// Transcriber runs and resumes a transcription.
type Transcriber struct {
	Store    *session.Store
	Provider Provider
	Opts     RunOptions
	Sleep    func(context.Context, time.Duration) error
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	select {
	case <-time.After(d):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Run transcribes and writes the transcript; it returns the files written.
func (t *Transcriber) Run(ctx context.Context) ([]string, error) {
	if t.Sleep == nil {
		t.Sleep = sleepCtx
	}
	if t.Opts.PollInitial == 0 {
		t.Opts.PollInitial = 5 * time.Second
	}
	if t.Opts.PollMax == 0 {
		t.Opts.PollMax = 5 * time.Minute
	}
	if err := t.ensureSendFiles(); err != nil {
		return nil, err
	}
	meta := t.Store.Meta()
	if !t.Opts.Force && meta.Transcription != nil && meta.Transcription.State == session.JobDone && meta.Transcription.Mix == t.Opts.Mix {
		if doc, err := LoadDocument(t.Store.Path(tr.JSON.FileName("transcript"))); err == nil {
			core.Console.Println(l10n.T("Transcription is already done. Writing the transcript again (use --force to rerun)", "文字起こしは完了済みです。transcript を出力し直します（再実行は --force）"))
			return tr.Write(doc, t.Opts.Formats, t.Store.Dir, "transcript")
		}
	}
	if err := t.prepare(); err != nil {
		return nil, err
	}
	if err := t.submitPending(ctx); err != nil {
		return nil, err
	}
	if err := t.poll(ctx); err != nil {
		return nil, err
	}
	doc, err := t.collect(ctx)
	if err != nil {
		return nil, err
	}
	formats := t.Opts.Formats
	hasJSON := false
	for _, f := range formats {
		hasJSON = hasJSON || f == tr.JSON
	}
	if !hasJSON {
		formats = append(append([]tr.Format{}, formats...), tr.JSON)
	}
	if t.Opts.BackupExisting {
		var paths []string
		for _, f := range formats {
			paths = append(paths, t.Store.Path(f.FileName("transcript")))
		}
		if b, _ := core.Backup(paths); len(b) > 0 {
			core.Console.Println(l10n.T("Backed up the previous transcript:", "以前の文字起こしを退避しました:"))
			for _, p := range b {
				core.Console.Println("  " + p)
			}
		}
	}
	paths, err := tr.Write(doc, formats, t.Store.Dir, "transcript")
	if err != nil {
		return nil, err
	}
	if err := t.Store.Update(func(m *session.Metadata) {
		m.Transcription.State = session.JobDone
		m.Transcription.Error = nil
		m.Transcription.UpdatedAt = session.Now()
	}); err != nil {
		return nil, err
	}
	core.Log.Info(fmt.Sprintf("Transcription finished segments=%d", len(doc.Segments)))
	if t.Opts.Cleanup {
		t.cleanup(ctx)
	}
	var shown []string
	for _, p := range paths {
		for _, f := range t.Opts.Formats {
			if strings.HasSuffix(p, f.FileName("transcript")) {
				shown = append(shown, p)
			}
		}
	}
	return shown, nil
}

// LoadDocument reads transcript.json.
func LoadDocument(path string) (tr.Document, error) {
	var doc tr.Document
	data, err := os.ReadFile(path)
	if err != nil {
		return doc, err
	}
	err = json.Unmarshal(data, &doc)
	return doc, err
}

func (t *Transcriber) ensureSendFiles() error {
	meta := t.Store.Meta()
	switch meta.Recording.State {
	case session.StateRecording:
		return core.Usage(l10n.T("This session is still recording or ended abnormally", "このセッションは録音中か、異常終了しています"),
			l10n.T("If it ended abnormally, run `cappy recover "+t.Store.Dir+"`", "異常終了した場合は `cappy recover "+t.Store.Dir+"` を実行してください"))
	case session.StateFinalized:
		core.Console.Println(l10n.T("Creating the files to send…", "送信用ファイルを作成しています…"))
		if err := session.Convert(t.Store); err != nil {
			return err
		}
	default:
		for _, tk := range meta.Tracks {
			if tk.ID != tr.Mix && (tk.SendFile == nil || !core.Exists(t.Store.Path(*tk.SendFile))) {
				core.Console.Println(l10n.T("The files to send are missing; creating them again…", "送信用ファイルが見つからないため作り直しています…"))
				if err := session.Convert(t.Store); err != nil {
					return err
				}
				break
			}
		}
	}
	if !t.Opts.Mix {
		return nil
	}
	meta = t.Store.Meta()
	var inputs []audio.MixInput
	for _, tk := range meta.Tracks {
		if tk.ID != tr.Mix && tk.SendFile != nil {
			inputs = append(inputs, audio.MixInput{Path: t.Store.Path(*tk.SendFile), OffsetMs: tk.OffsetMs})
		}
	}
	if len(inputs) == 0 {
		return core.Usage(l10n.T("No tracks to mix", "ミックスするトラックがありません"))
	}
	if m := meta.Track(tr.Mix); m != nil && m.SendFile != nil && core.Exists(t.Store.Path(*m.SendFile)) {
		return nil
	}
	r, err := audio.Mix(inputs, t.Store.Path(session.SendFileName(tr.Mix)))
	if err != nil {
		return core.IO(l10n.T("Cannot mix the tracks: "+err.Error(), "トラックをミックスできません: "+err.Error()))
	}
	return t.Store.Update(func(m *session.Metadata) {
		var kept []session.Track
		for _, tk := range m.Tracks {
			if tk.ID != tr.Mix {
				kept = append(kept, tk)
			}
		}
		name := session.SendFileName(tr.Mix)
		kept = append(kept, session.Track{ID: tr.Mix, File: name, SampleRate: audio.SendRate, Channels: 1, SendFile: &name,
			Frames: session.Ptr(r.Frames), DurationMs: session.Ptr(r.DurationMs)})
		m.Tracks = kept
	})
}

func (t *Transcriber) tracksToSend() []session.Track {
	var out []session.Track
	for _, tk := range t.Store.Meta().Tracks {
		if tk.SendFile == nil {
			continue
		}
		if (t.Opts.Mix && tk.ID == tr.Mix) || (!t.Opts.Mix && tk.ID != tr.Mix) {
			out = append(out, tk)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID.Order() < out[j].ID.Order() })
	return out
}

func (t *Transcriber) prepare() error {
	meta := t.Store.Meta()
	if tx := meta.Transcription; tx != nil && !t.Opts.Force {
		submitted := false
		for _, j := range tx.Jobs {
			submitted = submitted || j.Handle != nil
		}
		compatible := tx.Provider == t.Provider.Name() && tx.Mix == t.Opts.Mix && tx.Language == t.Opts.Language
		if submitted && !compatible {
			mix := ""
			if tx.Mix {
				mix = ", mix"
			}
			return core.Usage(l10n.T(fmt.Sprintf("The options differ from the existing transcription job (%s, %s%s)", tx.Provider, tx.Language, mix),
				fmt.Sprintf("既存の文字起こしジョブ（%s, %s%s）と指定が異なります", tx.Provider, tx.Language, mix)),
				l10n.T("Use --force to start over", "やり直す場合は --force を指定してください"))
		}
		if compatible {
			if tx.State == session.JobFailed {
				return t.Store.Update(func(m *session.Metadata) {
					for i, j := range m.Transcription.Jobs {
						if j.State == session.JobFailed {
							m.Transcription.Jobs[i] = session.TranscriptionJob{Track: j.Track, State: session.JobPending}
						}
					}
					m.Transcription.State = session.JobRunning
					m.Transcription.Error = nil
				})
			}
			return nil
		}
	}
	state := &session.Transcription{Provider: t.Provider.Name(), Language: t.Opts.Language, Mix: t.Opts.Mix, State: session.JobRunning, UpdatedAt: session.Now()}
	if m := t.Provider.Model(); m != "" {
		state.Model = &m
	}
	if t.Opts.Location != "" {
		state.Location = &t.Opts.Location
	}
	for _, tk := range t.tracksToSend() {
		state.Jobs = append(state.Jobs, session.TranscriptionJob{Track: tk.ID, State: session.JobPending})
	}
	if len(state.Jobs) == 0 {
		return core.Usage(l10n.T("No tracks to send", "送信するトラックがありません"))
	}
	return t.Store.Update(func(m *session.Metadata) { m.Transcription = state })
}

func (t *Transcriber) audioTrack(tk session.Track) Track {
	var d int64
	if tk.DurationMs != nil {
		d = *tk.DurationMs
	}
	return Track{ID: tk.ID, Path: t.Store.Path(*tk.SendFile), OffsetMs: tk.OffsetMs, DurationMs: d, SessionID: t.Store.Meta().ID}
}

func (t *Transcriber) options(id tr.TrackID, diar bool) Options {
	return Options{Language: t.Opts.Language, Diarization: diar && id != tr.Mic, WordTimestamps: t.Opts.WordTimestamps, MaxSpeakers: t.Opts.MaxSpeakers}
}

func (t *Transcriber) submitPending(ctx context.Context) error {
	meta := t.Store.Meta()
	for _, rec := range meta.Transcription.Jobs {
		if rec.Handle != nil {
			continue
		}
		tk := meta.Track(rec.Track)
		if tk == nil || tk.SendFile == nil {
			continue
		}
		core.Console.Println(l10n.T(fmt.Sprintf("Sending %s (%s)…", tk.ID.DisplayName(), tk.ID), fmt.Sprintf("%s（%s）を送信しています…", tk.ID.DisplayName(), tk.ID)))
		h, err := t.Provider.Submit(ctx, t.audioTrack(*tk), t.options(tk.ID, t.Opts.Diarization))
		if err != nil {
			t.markFailed(tk.ID, err)
			return wrap(err)
		}
		if err := t.Store.Update(func(m *session.Metadata) {
			for i := range m.Transcription.Jobs {
				j := &m.Transcription.Jobs[i]
				if j.Track != tk.ID {
					continue
				}
				j.Handle = &h
				j.State = session.JobRunning
				j.SubmittedAt = session.Now()
				if tk.ID != tr.Mic {
					j.Diarization = session.Ptr(h.Info["diarization"] == "true")
					if n := h.Info["diarization_note"]; n != "" {
						j.Note = &n
					}
				}
			}
			m.Transcription.UpdatedAt = session.Now()
		}); err != nil {
			return err
		}
	}
	return nil
}

func (t *Transcriber) poll(ctx context.Context) error {
	delay := t.Opts.PollInitial
	started := time.Now()
	for {
		running := map[tr.TrackID]int{}
		for _, rec := range t.Store.Meta().Transcription.Jobs {
			if rec.State != session.JobRunning || rec.Handle == nil {
				continue
			}
			st, err := t.Provider.Status(ctx, *rec.Handle)
			if err != nil {
				t.markFailed(rec.Track, err)
				return wrap(err)
			}
			switch st.State {
			case session.JobPending, session.JobRunning:
				running[rec.Track] = st.Progress
			case session.JobDone:
				if err := t.Store.Update(func(m *session.Metadata) {
					for i := range m.Transcription.Jobs {
						if m.Transcription.Jobs[i].Track == rec.Track {
							m.Transcription.Jobs[i].State = session.JobDone
							m.Transcription.Jobs[i].CompletedAt = session.Now()
						}
					}
				}); err != nil {
					return err
				}
				core.Console.Println(l10n.T(fmt.Sprintf("Recognition of %s (%s) finished", rec.Track.DisplayName(), rec.Track), fmt.Sprintf("%s（%s）の認識が完了しました", rec.Track.DisplayName(), rec.Track)))
			case session.JobFailed:
				l := strings.ToLower(st.Message)
				if rec.Handle.Info["diarization"] == "true" && (strings.Contains(l, "diariz") || strings.Contains(l, "speaker")) {
					core.Console.Println(l10n.T("Speaker diarization is not available; sending again without it", "話者分離が使えなかったため、話者分離なしで再送信します"))
					if err := t.resubmitWithoutDiarization(ctx, rec); err != nil {
						t.markFailed(rec.Track, err)
						return wrap(err)
					}
					running[rec.Track] = -1
					continue
				}
				err := core.Service(l10n.T("Transcription of "+string(rec.Track)+" failed: "+st.Message, string(rec.Track)+" の文字起こしに失敗しました: "+st.Message))
				t.markFailed(rec.Track, err)
				return err
			}
		}
		if len(running) == 0 {
			core.Console.ClearStatus()
			return nil
		}
		var parts []string
		for _, id := range []tr.TrackID{tr.Mic, tr.Remote, tr.Mix} {
			if p, ok := running[id]; ok {
				if p >= 0 {
					parts = append(parts, fmt.Sprintf("%s %d%%", id, p))
				} else {
					parts = append(parts, string(id)+" …")
				}
			}
		}
		el := core.Elapsed(time.Since(started))
		core.Console.Status(l10n.T("Recognizing "+el+"  "+strings.Join(parts, "  "), "認識中 "+el+"  "+strings.Join(parts, "  ")))
		if err := t.Sleep(ctx, delay); err != nil {
			return err
		}
		delay = min(t.Opts.PollMax, time.Duration(float64(delay)*1.5))
	}
}

func (t *Transcriber) resubmitWithoutDiarization(ctx context.Context, rec session.TranscriptionJob) error {
	_ = t.Provider.Cleanup(ctx, *rec.Handle)
	meta := t.Store.Meta()
	tk := meta.Track(rec.Track)
	if tk == nil || tk.SendFile == nil {
		return nil
	}
	h, err := t.Provider.Submit(ctx, t.audioTrack(*tk), t.options(tk.ID, false))
	if err != nil {
		return err
	}
	return t.Store.Update(func(m *session.Metadata) {
		for i := range m.Transcription.Jobs {
			if m.Transcription.Jobs[i].Track == rec.Track {
				m.Transcription.Jobs[i].Handle = &h
				m.Transcription.Jobs[i].Diarization = session.Ptr(false)
				m.Transcription.Jobs[i].Note = session.Ptr(l10n.T("Ran without speaker diarization because the model does not support it", "モデルが話者分離に対応していないため、話者分離なしで実行しました"))
			}
		}
	})
}

func (t *Transcriber) collect(ctx context.Context) (tr.Document, error) {
	meta := t.Store.Meta()
	tx := meta.Transcription
	var per [][]tr.Segment
	diar := map[string]bool{}
	for _, rec := range tx.Jobs {
		if rec.Handle == nil {
			continue
		}
		segs, err := t.Provider.Result(ctx, *rec.Handle)
		if err != nil {
			t.markFailed(rec.Track, err)
			return tr.Document{}, wrap(err)
		}
		per = append(per, segs)
		if rec.Track != tr.Mic {
			diar[string(rec.Track)] = rec.Diarization != nil && *rec.Diarization
		}
	}
	var model *string
	if m := t.Provider.Model(); m != "" {
		model = &m
	}
	return tr.NewDocument(meta.ID, meta.Name, meta.StartedAt, t.Provider.Name(), model, tx.Language, tx.Mix, diar, tr.Merge(per)), nil
}

func (t *Transcriber) cleanup(ctx context.Context) {
	ok := true
	for _, rec := range t.Store.Meta().Transcription.Jobs {
		if rec.Handle == nil {
			continue
		}
		if err := t.Provider.Cleanup(ctx, *rec.Handle); err != nil {
			ok = false
			core.Log.Warn(l10n.T("Could not delete the files in the cloud (the lifecycle rule will delete them): "+err.Error(),
				"クラウド上のファイルを削除できませんでした（ライフサイクルルールで削除されます）: "+err.Error()))
		}
	}
	_ = t.Store.Update(func(m *session.Metadata) { m.Transcription.CleanedUp = &ok })
}

func (t *Transcriber) markFailed(id tr.TrackID, err error) {
	msg := err.Error()
	core.Log.Error("Transcription error track=" + string(id) + ": " + msg)
	_ = t.Store.Update(func(m *session.Metadata) {
		if m.Transcription == nil {
			return
		}
		for i := range m.Transcription.Jobs {
			if m.Transcription.Jobs[i].Track == id {
				m.Transcription.Jobs[i].State = session.JobFailed
				m.Transcription.Jobs[i].Error = &msg
			}
		}
		m.Transcription.State = session.JobFailed
		m.Transcription.Error = &msg
		m.Transcription.UpdatedAt = session.Now()
	})
}

func wrap(err error) error {
	if ce := (*core.Error)(nil); errors.As(err, &ce) {
		return err
	}
	e := core.Service(l10n.T("Transcription service error: "+err.Error(), "文字起こしサービスのエラー: "+err.Error()))
	if ae, ok := cloud.AsAPIError(err); ok {
		switch {
		case ae.Status == 401 || ae.Status == 403:
			e.Hint = l10n.T("Check the credentials and permissions (`cappy doctor`)", "認証情報と権限を確認してください（`cappy doctor`）")
		case ae.Status == 404:
			e.Hint = l10n.T("Check the endpoint, the region and the model", "エンドポイント・リージョン・モデルを確認してください")
		case ae.Status == 429:
			e.Hint = l10n.T("The quota may be exceeded", "クォータを超えている可能性があります")
		case ae.Transient():
			e.Hint = l10n.T("Wait a while and resume with the same command", "時間をおいて同じコマンドで再開してください")
		}
	}
	return e
}
