package transcribe

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/yteraoka/wincappy/internal/audio"
	"github.com/yteraoka/wincappy/internal/cloud"
	"github.com/yteraoka/wincappy/internal/cloud/google"
	"github.com/yteraoka/wincappy/internal/core"
	"github.com/yteraoka/wincappy/internal/l10n"
	"github.com/yteraoka/wincappy/internal/session"
	tr "github.com/yteraoka/wincappy/internal/transcript"
)

// Gemini transcribes with Gemini on Vertex AI (generateContent with audioTranscriptionConfig).
// generateContent is synchronous, so Submit splits, uploads and recognizes, and keeps the result in the job.
type Gemini struct {
	ModelName        string
	Location         string
	ProjectID        string
	Bucket           string
	ChunkMinutes     int
	CustomVocabulary []string
	Auth             *google.Auth
	Concurrency      int
}

// NewGemini checks the settings.
func NewGemini(model, location, project, bucket string, chunkMinutes int, vocab []string, auth *google.Auth) (*Gemini, error) {
	if project == "" {
		return nil, core.Usage(l10n.T("project_id for Gemini transcription is not set", "Gemini の文字起こしに使う project_id が設定されていません"),
			l10n.T("Set project_id in [profiles.<name>.google] of the config file", "設定ファイルの [profiles.<name>.google] に project_id を書いてください"))
	}
	if bucket == "" {
		return nil, core.Usage(l10n.T("The bucket for the audio is not set", "音声を置く bucket が設定されていません"),
			l10n.T("Set bucket in [profiles.<name>.google] of the config file", "設定ファイルの [profiles.<name>.google] に bucket を書いてください"))
	}
	return &Gemini{ModelName: model, Location: location, ProjectID: project, Bucket: bucket, ChunkMinutes: max(1, chunkMinutes),
		CustomVocabulary: vocab, Auth: auth, Concurrency: 3}, nil
}

func (g *Gemini) Name() string  { return "gemini" }
func (g *Gemini) Model() string { return g.ModelName }

func (g *Gemini) endpoint(method string) string {
	return fmt.Sprintf("https://%s/v1beta1/projects/%s/locations/%s/publishers/google/models/%s:%s",
		google.VertexHost(g.Location), g.ProjectID, g.Location, g.ModelName, method)
}

func (g *Gemini) objectName(t Track, i, n int) string {
	base := "wincappy/" + t.SessionID + "/gemini/" + string(t.ID)
	if n == 1 {
		return base + ".wav"
	}
	return fmt.Sprintf("%s-%03d.wav", base, i)
}

func (g *Gemini) Submit(ctx context.Context, t Track, o Options) (session.JobHandle, error) {
	key := strings.Join([]string{g.ModelName, o.Language, fmt.Sprint(o.Diarization), fmt.Sprint(o.WordTimestamps),
		fmt.Sprint(g.ChunkMinutes), strings.Join(g.CustomVocabulary, ",")}, "|")
	var count int
	if info, err := audio.ReadInfo(t.Path); err == nil {
		per := int64(g.ChunkMinutes * 60 * info.SampleRate)
		count = int((info.Frames + per - 1) / per)
	}
	results, err := runChunks(ctx, t, "gemini", g.ChunkMinutes*60, key, g.Concurrency, func(ctx context.Context, c audio.Chunk, _ string) (chunkResult, error) {
		i := int(c.OffsetMs / int64(g.ChunkMinutes*60*1000))
		obj := google.Object{Bucket: g.Bucket, Name: g.objectName(t, i, max(1, count))}
		if err := g.Auth.Upload(ctx, c.Path, obj, "audio/wav"); err != nil {
			e := core.Service(l10n.T("Upload to Cloud Storage failed: "+err.Error(), "Cloud Storage へのアップロードに失敗しました: "+err.Error()))
			if ae, ok := cloud.AsAPIError(err); ok && ae.Status == 403 {
				e.Hint = l10n.T("Check the write permission on bucket "+g.Bucket+" (`wincappy doctor`)", "バケット "+g.Bucket+" への書き込み権限を確認してください（`wincappy doctor`）")
			}
			return chunkResult{}, e
		}
		return g.recognize(ctx, obj.URI(), c, t, o)
	})
	if err != nil {
		return session.JobHandle{}, err
	}
	core.Log.Info(fmt.Sprintf("Recognized with Gemini track=%s chunks=%d", t.ID, len(results)))
	return syncHandle(g.Name(), t, o, results, nil)
}

func (g *Gemini) recognize(ctx context.Context, uri string, c audio.Chunk, t Track, o Options) (chunkResult, error) {
	run := func(diar bool) (chunkResult, error) {
		body := g.requestBody(uri, o, diar)
		resp, err := cloud.Do(ctx, cloud.DefaultRetry, l10n.T("Transcription with Gemini", "Gemini による文字起こし"), func() (*cloud.Response, error) {
			req, err := http.NewRequestWithContext(ctx, "POST", g.endpoint("generateContent"), bytes.NewReader(body))
			if err != nil {
				return nil, err
			}
			req.Header.Set("Content-Type", "application/json")
			return g.Auth.Do(req)
		})
		if err != nil {
			return chunkResult{}, err
		}
		var obj map[string]any
		if err := json.Unmarshal(resp.Body, &obj); err != nil {
			return chunkResult{}, core.Service(l10n.T("Invalid Gemini response", "Gemini の応答が不正です"))
		}
		segs, err := ParseGemini(obj, t.ID, t.OffsetMs+c.OffsetMs, c.DurationMs, o.Language)
		if err != nil {
			return chunkResult{}, err
		}
		return chunkResult{URI: uri, OffsetMs: c.OffsetMs, Segments: segs, Diarization: diar}, nil
	}
	r, err := run(o.Diarization)
	if err != nil && o.Diarization && isDiarizationError(err) {
		core.Log.Warn(l10n.T(string(t.ID)+": disabled speaker diarization because it is not supported: "+err.Error(),
			string(t.ID)+": 話者分離に対応していないため無効にしました: "+err.Error()))
		return run(false)
	}
	return r, err
}

func isDiarizationError(err error) bool {
	e, ok := cloud.AsAPIError(err)
	if !ok || (e.Status != 400 && e.Status != 422) {
		return false
	}
	m := strings.ToLower(e.Message)
	return strings.Contains(m, "diariz") || strings.Contains(m, "speaker")
}

func (g *Gemini) requestBody(uri string, o Options, diar bool) []byte {
	cfg := map[string]any{"languageCodes": []string{o.Language}}
	if o.WordTimestamps {
		cfg["wordTimestamp"] = true
	}
	if diar {
		cfg["diarization"] = true
	}
	if len(g.CustomVocabulary) > 0 {
		cfg["customVocabulary"] = g.CustomVocabulary
	}
	body := map[string]any{
		"contents":         []any{map[string]any{"role": "user", "parts": []any{map[string]any{"fileData": map[string]any{"fileUri": uri, "mimeType": "audio/wav"}}}}},
		"generationConfig": map[string]any{"audioTranscriptionConfig": cfg},
	}
	data, _ := json.Marshal(body)
	return data
}

func (g *Gemini) Status(_ context.Context, h session.JobHandle) (Status, error) {
	return syncStatus(h), nil
}
func (g *Gemini) Result(_ context.Context, h session.JobHandle) ([]tr.Segment, error) {
	return syncResult(h)
}

func (g *Gemini) Cleanup(ctx context.Context, h session.JobHandle) error {
	var uris []string
	_ = json.Unmarshal([]byte(h.Info["files"]), &uris)
	for _, u := range uris {
		if obj, ok := google.ParseObject(u); ok {
			if err := g.Auth.Delete(ctx, obj); err != nil {
				return err
			}
		}
	}
	return nil
}

// CheckModel checks that the model is visible (doctor).
func (g *Gemini) CheckModel(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("https://%s/v1beta1/publishers/google/models/%s", google.VertexHost(g.Location), g.ModelName), nil)
	if err != nil {
		return err
	}
	_, err = g.Auth.Do(req)
	return err
}

// ParseGemini turns a generateContent response into segments.
func ParseGemini(obj map[string]any, track tr.TrackID, offset, chunkMs int64, language string) ([]tr.Segment, error) {
	if fb, ok := obj["promptFeedback"].(map[string]any); ok {
		if r, ok := fb["blockReason"].(string); ok {
			return nil, core.Service(l10n.T("Gemini refused to process the audio ("+r+")", "Gemini が音声の処理を拒否しました（"+r+"）"))
		}
	}
	cands, _ := obj["candidates"].([]any)
	if len(cands) == 0 {
		return []tr.Segment{}, nil
	}
	cand, _ := cands[0].(map[string]any)
	if r, ok := cand["finishReason"].(string); ok && r != "STOP" && r != "MAX_TOKENS" && r != "FINISH_REASON_UNSPECIFIED" {
		return nil, core.Service(l10n.T("Gemini transcription stopped ("+r+")", "Gemini の文字起こしが止まりました（"+r+"）"))
	}
	content, _ := cand["content"].(map[string]any)
	parts, _ := content["parts"].([]any)
	sep := tr.Joiner(language)
	var out []tr.Segment
	var untimed [][2]string
	for _, p := range parts {
		part, _ := p.(map[string]any)
		if th, _ := part["thought"].(bool); th {
			continue
		}
		tx, _ := field(part, "audioTranscription").(map[string]any)
		text, _ := part["text"].(string)
		if text == "" && tx != nil {
			text, _ = tx["text"].(string)
		}
		text = strings.TrimSpace(text)
		speaker := ""
		if tx != nil {
			speaker, _ = field(tx, "speakerLabel").(string)
		}
		var ws []word
		if tx != nil {
			list, _ := tx["words"].([]any)
			for _, x := range list {
				w, _ := x.(map[string]any)
				s, ok1 := durationMs(field(w, "startOffset"))
				e, ok2 := durationMs(field(w, "endOffset"))
				t, _ := w["word"].(string)
				ws = append(ws, word{text: t, start: s, end: e, timed: ok1 && ok2})
			}
		}
		if text == "" && len(ws) == 0 {
			continue
		}
		start, hasStart := int64(0), false
		end, hasEnd := int64(0), false
		if tx != nil {
			start, hasStart = durationMs(field(tx, "startOffset"))
			end, hasEnd = durationMs(field(tx, "endOffset"))
		}
		if !hasStart {
			for _, w := range ws {
				if w.timed {
					start, hasStart = w.start, true
					break
				}
			}
		}
		if !hasEnd {
			for i := len(ws) - 1; i >= 0; i-- {
				if ws[i].timed {
					end, hasEnd = ws[i].end, true
					break
				}
			}
		}
		if text == "" {
			parts := make([]string, len(ws))
			for i, w := range ws {
				parts[i] = w.text
			}
			text = strings.Join(parts, sep)
		}
		if !hasStart {
			untimed = append(untimed, [2]string{text, speaker})
			continue
		}
		if !hasEnd || end < start {
			end = start
		}
		allTimed := len(ws) > 1
		for _, w := range ws {
			allTimed = allTimed && w.timed
		}
		if end-start > tr.MaxSegmentMs && allTimed {
			out = append(out, splitWords(ws, track, speaker, offset, sep, nil)...)
		} else {
			out = append(out, tr.Segment{Track: track, Speaker: tr.Str(speaker), StartMs: offset + start, EndMs: offset + end, Text: text})
		}
	}
	if len(untimed) > 0 {
		out = append(out, spreadUntimed(untimed, track, offset, chunkMs)...)
	}
	return sortSegments(out), nil
}
