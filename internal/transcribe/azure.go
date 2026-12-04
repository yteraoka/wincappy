package transcribe

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/yteraoka/wincappy/internal/audio"
	"github.com/yteraoka/wincappy/internal/cloud"
	"github.com/yteraoka/wincappy/internal/cloud/azure"
	"github.com/yteraoka/wincappy/internal/core"
	"github.com/yteraoka/wincappy/internal/l10n"
	"github.com/yteraoka/wincappy/internal/session"
	tr "github.com/yteraoka/wincappy/internal/transcript"
)

// AzureAPIVersion is the api-version of transcriptions:transcribe.
const AzureAPIVersion = "2025-10-15"

// Azure transcribes with MAI-Transcribe on Azure Speech (transcriptions:transcribe with enhancedMode).
// The audio is sent in the request, so no bucket is used.
type Azure struct {
	ModelName    string
	Endpoint     string
	ChunkMinutes int
	MaxSpeakers  int
	Phrases      []string
	Style        string
	Credential   *azure.Credential
	Concurrency  int
	client       *http.Client
}

// NewAzure creates the provider.
func NewAzure(model, endpoint string, chunkMinutes, maxSpeakers int, phrases []string, style string, cred *azure.Credential) *Azure {
	return &Azure{ModelName: model, Endpoint: endpoint, ChunkMinutes: max(1, chunkMinutes), MaxSpeakers: maxSpeakers,
		Phrases: phrases, Style: style, Credential: cred, Concurrency: 2, client: cloud.HTTPClient()}
}

func (a *Azure) Name() string  { return "azure" }
func (a *Azure) Model() string { return a.ModelName }

func (a *Azure) url() string {
	return a.Endpoint + "/speechtotext/transcriptions:transcribe?api-version=" + AzureAPIVersion
}

func (a *Azure) Submit(ctx context.Context, t Track, o Options) (session.JobHandle, error) {
	key := strings.Join([]string{a.ModelName, o.Language, fmt.Sprint(o.Diarization), fmt.Sprint(o.WordTimestamps),
		fmt.Sprint(a.ChunkMinutes), fmt.Sprint(a.MaxSpeakers), a.Style, strings.Join(a.Phrases, ",")}, "|")
	results, err := runChunks(ctx, t, "azure", a.ChunkMinutes*60, key, a.Concurrency, func(ctx context.Context, c audio.Chunk, workDir string) (chunkResult, error) {
		run := func(diar bool) (chunkResult, error) {
			resp, err := a.call(ctx, c.Path, a.definition(o, diar), workDir)
			if err != nil {
				return chunkResult{}, err
			}
			var obj map[string]any
			if err := json.Unmarshal(resp.Body, &obj); err != nil {
				return chunkResult{}, core.Service(l10n.T("Invalid response from Azure Speech", "Azure Speech の応答が不正です"))
			}
			return chunkResult{OffsetMs: c.OffsetMs, Segments: ParseAzure(obj, t.ID, t.OffsetMs+c.OffsetMs, c.DurationMs, o.Language, diar), Diarization: diar}, nil
		}
		r, err := run(o.Diarization)
		if err != nil && o.Diarization && isDiarizationError(err) {
			core.Log.Warn(l10n.T(string(t.ID)+": disabled speaker diarization because it is not supported: "+err.Error(),
				string(t.ID)+": 話者分離に対応していないため無効にしました: "+err.Error()))
			return run(false)
		}
		return r, err
	})
	if err != nil {
		return session.JobHandle{}, err
	}
	core.Log.Info(fmt.Sprintf("Recognized with %s track=%s chunks=%d", a.ModelName, t.ID, len(results)))
	return syncHandle(a.Name(), t, o, results, map[string]string{"endpoint": a.Endpoint})
}

func (a *Azure) definition(o Options, diar bool) []byte {
	enhanced := map[string]any{"enabled": true, "model": a.ModelName}
	mo := map[string]any{}
	if o.WordTimestamps {
		mo["timestamps"] = "word"
	}
	if a.Style != "" {
		mo["transcribeStyle"] = a.Style
	}
	if len(mo) > 0 {
		enhanced["modelOptions"] = mo
	}
	def := map[string]any{"enhancedMode": enhanced}
	if o.Language != "" && strings.ToLower(o.Language) != "auto" {
		def["locales"] = []string{o.Language}
	}
	if diar {
		d := map[string]any{"enabled": true}
		n := a.MaxSpeakers
		if o.MaxSpeakers > 0 {
			n = o.MaxSpeakers
		}
		if n > 0 {
			d["maxSpeakers"] = n
		}
		def["diarization"] = d
	}
	if len(a.Phrases) > 0 {
		def["phraseList"] = map[string]any{"phrases": a.Phrases}
	}
	data, _ := json.Marshal(def)
	return data
}

const azureMaxRequestBytes = 300 << 20

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// call sends the audio and the definition as multipart/form-data (the body is built in a file first).
func (a *Azure) call(ctx context.Context, audioPath string, def []byte, workDir string) (*cloud.Response, error) {
	boundary := "wincappy-" + randomHex(12)
	if err := core.CreatePrivateDir(workDir); err != nil {
		return nil, err
	}
	bodyPath := filepath.Join(workDir, "request-"+randomHex(4)+".multipart")
	if err := writeMultipart(audioPath, def, boundary, bodyPath); err != nil {
		return nil, err
	}
	defer os.Remove(bodyPath)
	st, err := os.Stat(bodyPath)
	if err != nil {
		return nil, err
	}
	if st.Size() > azureMaxRequestBytes {
		return nil, core.Service(l10n.T(fmt.Sprintf("The audio is too large for one request (%d MB, up to 300 MB)", st.Size()>>20), fmt.Sprintf("1 回のリクエストに入る音声の大きさを超えています（%d MB、上限 300 MB）", st.Size()>>20)),
			l10n.T("Lower transcribe.chunk_minutes", "transcribe.chunk_minutes を小さくしてください"))
	}
	return cloud.Do(ctx, cloud.DefaultRetry, l10n.T("Transcription with "+a.ModelName, a.ModelName+" による文字起こし"), func() (*cloud.Response, error) {
		f, err := os.Open(bodyPath)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		req, err := http.NewRequestWithContext(ctx, "POST", a.url(), f)
		if err != nil {
			return nil, err
		}
		req.ContentLength = st.Size()
		req.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
		req.Header.Set("Accept", "application/json")
		h, err := a.Credential.Headers(ctx)
		if err != nil {
			return nil, err
		}
		for k, v := range h {
			req.Header.Set(k, v)
		}
		r, err := cloud.Send(a.client, req)
		if err != nil {
			return nil, err
		}
		if r.Status != 200 {
			return nil, cloud.ErrorFrom(r.Status, r.Body)
		}
		return r, nil
	})
}

func writeMultipart(audioPath string, def []byte, boundary, out string) error {
	f, err := os.OpenFile(out, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := fmt.Fprintf(f, "--%s\r\nContent-Disposition: form-data; name=\"audio\"; filename=\"audio.wav\"\r\nContent-Type: audio/wav\r\n\r\n", boundary); err != nil {
		return err
	}
	in, err := os.Open(audioPath)
	if err != nil {
		return err
	}
	defer in.Close()
	if _, err := io.Copy(f, in); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(f, "\r\n--%s\r\nContent-Disposition: form-data; name=\"definition\"\r\nContent-Type: application/json\r\n\r\n", boundary); err != nil {
		return err
	}
	if _, err := f.Write(def); err != nil {
		return err
	}
	_, err = fmt.Fprintf(f, "\r\n--%s--\r\n", boundary)
	return err
}

func (a *Azure) Status(_ context.Context, h session.JobHandle) (Status, error) {
	return syncStatus(h), nil
}
func (a *Azure) Result(_ context.Context, h session.JobHandle) ([]tr.Segment, error) {
	return syncResult(h)
}

// Cleanup has nothing to delete (nothing is left in the cloud).
func (a *Azure) Cleanup(context.Context, session.JobHandle) error { return nil }

// CheckAPI sends 1 second of silence to check the endpoint, the credentials and the model (doctor).
func (a *Azure) CheckAPI(ctx context.Context) error {
	dir, err := os.MkdirTemp("", "wincappy-doctor-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	wav := filepath.Join(dir, "silence.wav")
	if err := os.WriteFile(wav, audio.SilenceWAV(1), 0o600); err != nil {
		return err
	}
	_, err = a.call(ctx, wav, a.definition(Options{Language: "en-US"}, false), dir)
	return err
}

// ParseAzure turns a transcriptions:transcribe response (phrases) into segments.
func ParseAzure(obj map[string]any, track tr.TrackID, offset, chunkMs int64, language string, diar bool) []tr.Segment {
	sep := tr.Joiner(language)
	var out []tr.Segment
	var untimed [][2]string
	phrases, _ := obj["phrases"].([]any)
	for _, x := range phrases {
		p, _ := x.(map[string]any)
		text, _ := p["text"].(string)
		text = strings.TrimSpace(text)
		speaker := ""
		if diar {
			speaker = label(p["speaker"])
		}
		var conf *float64
		if c, ok := p["confidence"].(float64); ok && c != 0 {
			conf = &c
		}
		var ws []word
		list, _ := p["words"].([]any)
		for _, y := range list {
			w, _ := y.(map[string]any)
			t, _ := w["text"].(string)
			if t == "" {
				t, _ = w["word"].(string)
			}
			t = strings.TrimSpace(t)
			if t == "" {
				continue
			}
			s, ok1 := number(w["offsetMilliseconds"])
			d, ok2 := number(w["durationMilliseconds"])
			ww := word{text: t, start: s, end: s + d, timed: ok1 && ok2}
			if diar {
				ww.speaker = label(w["speaker"])
				if ww.speaker == "" {
					ww.speaker = speaker
				}
			}
			ws = append(ws, ww)
		}
		if text == "" && len(ws) == 0 {
			continue
		}
		joined := func() string {
			parts := make([]string, len(ws))
			for i, w := range ws {
				parts[i] = w.text
			}
			return strings.Join(parts, sep)
		}
		start, ok := number(p["offsetMilliseconds"])
		if !ok {
			for _, w := range ws {
				if w.timed {
					start, ok = w.start, true
					break
				}
			}
		}
		if !ok {
			if text == "" {
				text = joined()
			}
			untimed = append(untimed, [2]string{text, speaker})
			continue
		}
		end := start
		if d, ok := number(p["durationMilliseconds"]); ok {
			end = start + d
		} else {
			for i := len(ws) - 1; i >= 0; i-- {
				if ws[i].timed {
					end = ws[i].end
					break
				}
			}
		}
		end = max(start, end)
		timed := len(ws) > 1
		speakers := map[string]bool{}
		for _, w := range ws {
			timed = timed && w.timed
			speakers[w.speaker] = true
		}
		if timed && (end-start > tr.MaxSegmentMs || len(speakers) > 1) {
			begin := 0
			for i := 1; i <= len(ws); i++ {
				if i == len(ws) || ws[i].speaker != ws[i-1].speaker {
					out = append(out, splitWords(ws[begin:i], track, ws[begin].speaker, offset, sep, conf)...)
					begin = i
				}
			}
			continue
		}
		if speaker == "" && len(ws) > 0 {
			speaker = ws[0].speaker
		}
		if text == "" {
			text = joined()
		}
		out = append(out, tr.Segment{Track: track, Speaker: tr.Str(speaker), StartMs: offset + start, EndMs: offset + end, Text: text, Confidence: conf})
	}
	if len(phrases) == 0 {
		combined, _ := obj["combinedPhrases"].([]any)
		for _, x := range combined {
			c, _ := x.(map[string]any)
			if t, _ := c["text"].(string); strings.TrimSpace(t) != "" {
				untimed = append(untimed, [2]string{strings.TrimSpace(t), ""})
			}
		}
	}
	if len(untimed) > 0 {
		out = append(out, spreadUntimed(untimed, track, offset, chunkMs)...)
	}
	return sortSegments(out)
}
