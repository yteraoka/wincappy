// Package transcribe runs and resumes the transcription of a session. Every state is kept in
// session.json, so an interrupted `wincappy transcribe` resumes where it stopped.
package transcribe

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/yteraoka/wincappy/internal/audio"
	"github.com/yteraoka/wincappy/internal/core"
	"github.com/yteraoka/wincappy/internal/l10n"
	"github.com/yteraoka/wincappy/internal/session"
	tr "github.com/yteraoka/wincappy/internal/transcript"
)

// Track is one file to send.
type Track struct {
	ID         tr.TrackID
	Path       string
	OffsetMs   int64
	DurationMs int64
	SessionID  string
}

// Options of one track.
type Options struct {
	Language       string
	Diarization    bool
	WordTimestamps bool
	MaxSpeakers    int
}

// Status of a job.
type Status struct {
	State    string // pending / running / done / failed
	Progress int    // -1 when unknown
	Message  string
}

// Provider is a transcription service.
type Provider interface {
	Name() string
	Model() string
	Submit(ctx context.Context, t Track, o Options) (session.JobHandle, error)
	Status(ctx context.Context, h session.JobHandle) (Status, error)
	Result(ctx context.Context, h session.JobHandle) ([]tr.Segment, error)
	Cleanup(ctx context.Context, h session.JobHandle) error
}

// chunkResult is the cached result of one part of a synchronous recognition.
type chunkResult struct {
	URI         string       `json:"uri,omitempty"`
	OffsetMs    int64        `json:"offsetMs"`
	Segments    []tr.Segment `json:"segments"`
	Diarization bool         `json:"diarization"`
}

// runChunks splits the track, recognizes the parts in parallel and caches each result in the
// session directory, so finished parts are not sent again after an interruption.
func runChunks(ctx context.Context, t Track, service string, chunkSeconds int, key string, concurrency int,
	recognize func(ctx context.Context, c audio.Chunk, workDir string) (chunkResult, error)) ([]chunkResult, error) {
	dir := filepath.Dir(t.Path)
	chunkDir := filepath.Join(dir, ".chunks-"+service+"-"+string(t.ID))
	cacheDir := filepath.Join(dir, "."+service+"-"+string(t.ID))
	chunks, err := audio.Split(t.Path, chunkSeconds, chunkDir)
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(chunkDir)
	key = fmt.Sprintf("%s|%d", key, len(chunks))
	keyFile := filepath.Join(cacheDir, "key")
	if old, err := os.ReadFile(keyFile); err != nil || string(old) != key {
		os.RemoveAll(cacheDir)
	}
	if err := core.CreatePrivateDir(cacheDir); err != nil {
		return nil, err
	}
	if err := core.WriteFileAtomic(keyFile, []byte(key)); err != nil {
		return nil, err
	}

	total := len(chunks)
	results := make([]chunkResult, total)
	sem := make(chan struct{}, max(1, concurrency))
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	var mu sync.Mutex
	var firstErr error
	done := 0
	for i, c := range chunks {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cacheFile := filepath.Join(cacheDir, fmt.Sprintf("%03d.json", i))
			if data, err := os.ReadFile(cacheFile); err == nil {
				var r chunkResult
				if json.Unmarshal(data, &r) == nil {
					results[i] = r
					mu.Lock()
					done++
					mu.Unlock()
					return
				}
			}
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			r, err := recognize(ctx, c, chunkDir)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if firstErr == nil {
					firstErr = err
					cancel()
				}
				return
			}
			data, _ := json.Marshal(r)
			if werr := core.WriteFileAtomic(cacheFile, data); werr != nil && firstErr == nil {
				firstErr = werr
			}
			results[i] = r
			done++
			core.Console.Status(l10n.T(fmt.Sprintf("Recognizing %s (%s) %d/%d", t.ID.DisplayName(), t.ID, done, total),
				fmt.Sprintf("%s（%s）を認識しています %d/%d", t.ID.DisplayName(), t.ID, done, total)))
		}()
	}
	wg.Wait()
	core.Console.ClearStatus()
	if firstErr != nil {
		return nil, firstErr
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	os.RemoveAll(cacheDir)
	return results, nil
}

// syncHandle stores the segments of a synchronous recognition in the job handle.
func syncHandle(provider string, t Track, o Options, results []chunkResult, extra map[string]string) (session.JobHandle, error) {
	diar := o.Diarization
	var segs []tr.Segment
	var uris []string
	for _, r := range results {
		diar = diar && r.Diarization
		segs = append(segs, r.Segments...)
		if r.URI != "" {
			uris = append(uris, r.URI)
		}
	}
	segs = tr.Merge([][]tr.Segment{segs})
	segJSON, err := json.Marshal(segs)
	if err != nil {
		return session.JobHandle{}, err
	}
	info := map[string]string{"segments": string(segJSON), "diarization": fmt.Sprint(diar), "language": o.Language}
	if len(uris) > 0 {
		u, _ := json.Marshal(uris)
		info["files"] = string(u)
	}
	if o.Diarization && !diar {
		info["diarization_note"] = l10n.T("Ran without speaker diarization because the model rejected it", "モデルが話者分離を受け付けなかったため、話者分離なしで実行しました")
	}
	for k, v := range extra {
		info[k] = v
	}
	return session.JobHandle{Provider: provider, Track: t.ID, ID: provider + ":" + t.SessionID + ":" + string(t.ID), Info: info}, nil
}

func syncStatus(h session.JobHandle) Status {
	if _, ok := h.Info["segments"]; !ok {
		return Status{State: session.JobFailed, Message: l10n.T("No recognition result (start over with --force)", "認識結果がありません（--force でやり直してください）")}
	}
	return Status{State: session.JobDone}
}

func syncResult(h session.JobHandle) ([]tr.Segment, error) {
	s, ok := h.Info["segments"]
	if !ok {
		return nil, core.Service(l10n.T("No recognition result", "認識結果がありません"), l10n.T("Start over with `wincappy transcribe --force`", "`wincappy transcribe --force` でやり直してください"))
	}
	var segs []tr.Segment
	if err := json.Unmarshal([]byte(s), &segs); err != nil {
		return nil, err
	}
	return segs, nil
}
