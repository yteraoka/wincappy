package transcribe

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	sdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/transcribe"
	"github.com/aws/aws-sdk-go-v2/service/transcribe/types"

	"github.com/yteraoka/wincappy/internal/cloud"
	awsc "github.com/yteraoka/wincappy/internal/cloud/aws"
	"github.com/yteraoka/wincappy/internal/core"
	"github.com/yteraoka/wincappy/internal/l10n"
	"github.com/yteraoka/wincappy/internal/session"
	tr "github.com/yteraoka/wincappy/internal/transcript"
)

// Amazon transcribes with Amazon Transcribe (StartTranscriptionJob through S3). A file can be
// 8 hours long, so it is not split.
type Amazon struct {
	Session        *awsc.Session
	Bucket         string
	MaxSpeakers    int
	VocabularyName string
	LanguageModel  string
	client         *transcribe.Client
}

// NewAmazon checks the settings.
func NewAmazon(s *awsc.Session, bucket string, maxSpeakers int, vocabulary, languageModel string) (*Amazon, error) {
	if bucket == "" {
		return nil, core.Usage(l10n.T("The S3 bucket for the audio is not set", "音声を置く S3 の bucket が設定されていません"),
			l10n.T("Set bucket in [profiles.<name>.aws] of the config file", "設定ファイルの [profiles.<name>.aws] に bucket を書いてください"))
	}
	if maxSpeakers == 0 {
		maxSpeakers = 10
	}
	return &Amazon{Session: s, Bucket: bucket, MaxSpeakers: maxSpeakers, VocabularyName: vocabulary, LanguageModel: languageModel,
		client: transcribe.NewFromConfig(s.Config)}, nil
}

// Name is "transcribe" (the name cappy records in session.json).
func (a *Amazon) Name() string  { return "transcribe" }
func (a *Amazon) Model() string { return "" }

var unsafeJob = regexp.MustCompile(`[^0-9A-Za-z._-]`)

func (a *Amazon) Submit(ctx context.Context, t Track, o Options) (session.JobHandle, error) {
	if t.DurationMs > 8*3600*1000 {
		return session.JobHandle{}, core.Service(l10n.T("The audio is too long (Amazon Transcribe accepts up to 8 hours per file)", "音声が長すぎます（Amazon Transcribe は 1 ファイル 8 時間まで）"))
	}
	obj := awsc.Object{Bucket: a.Bucket, Key: "wincappy/" + t.SessionID + "/transcribe/" + string(t.ID) + ".wav"}
	core.Log.Info("Upload started " + obj.URI())
	if err := a.Session.Upload(ctx, t.Path, obj, "audio/wav"); err != nil {
		return session.JobHandle{}, core.Service(l10n.T("Upload to S3 failed: "+err.Error(), "S3 へのアップロードに失敗しました: "+err.Error()),
			l10n.T("Check the write permission (s3:PutObject) on bucket "+a.Bucket+" (`wincappy doctor`)", "バケット "+a.Bucket+" への書き込み権限（s3:PutObject）を確認してください（`wincappy doctor`）"))
	}
	diar := o.Diarization
	var note string
	job, err := a.start(ctx, t, obj, o, diar)
	if err != nil && diar {
		if _, msg, ok := awsc.ErrorCode(err); ok && (strings.Contains(strings.ToLower(msg), "speaker") || strings.Contains(strings.ToLower(msg), "diariz")) {
			note = l10n.T("Disabled speaker diarization because it is not supported: "+msg, "話者分離に対応していないため無効にしました: "+msg)
			core.Log.Warn(string(t.ID) + ": " + note)
			diar = false
			job, err = a.start(ctx, t, obj, o, false)
		}
	}
	if err != nil {
		return session.JobHandle{}, core.Service(l10n.T("Cannot start the Amazon Transcribe job: "+err.Error(), "Amazon Transcribe のジョブを開始できません: "+err.Error()), a.hint(err))
	}
	info := map[string]string{"object": obj.URI(), "language": o.Language, "diarization": fmt.Sprint(diar),
		"track_offset_ms": strconv.FormatInt(t.OffsetMs, 10), "region": a.Session.Region()}
	if note != "" {
		info["diarization_note"] = note
	}
	return session.JobHandle{Provider: a.Name(), Track: t.ID, ID: job, Info: info}, nil
}

func (a *Amazon) start(ctx context.Context, t Track, obj awsc.Object, o Options, diar bool) (string, error) {
	name := fmt.Sprintf("wincappy-%s-%s-%d", unsafeJob.ReplaceAllString(t.SessionID, "-"), t.ID, time.Now().Unix()%100000000)
	if len(name) > 200 {
		name = name[:200]
	}
	in := &transcribe.StartTranscriptionJobInput{
		TranscriptionJobName: sdk.String(name),
		LanguageCode:         types.LanguageCode(o.Language),
		Media:                &types.Media{MediaFileUri: sdk.String(obj.URI())},
		MediaFormat:          types.MediaFormatWav,
	}
	settings := &types.Settings{}
	set := false
	if diar {
		n := int32(min(30, max(2, a.MaxSpeakers)))
		if o.MaxSpeakers >= 2 {
			n = int32(min(30, o.MaxSpeakers))
		}
		settings.ShowSpeakerLabels = sdk.Bool(true)
		settings.MaxSpeakerLabels = sdk.Int32(n)
		set = true
	}
	if a.VocabularyName != "" {
		settings.VocabularyName = sdk.String(a.VocabularyName)
		set = true
	}
	if set {
		in.Settings = settings
	}
	if a.LanguageModel != "" {
		in.ModelSettings = &types.ModelSettings{LanguageModelName: sdk.String(a.LanguageModel)}
	}
	if _, err := a.client.StartTranscriptionJob(ctx, in); err != nil {
		return "", err
	}
	core.Log.Info(fmt.Sprintf("Amazon Transcribe job started job=%s diarization=%v", name, diar))
	return name, nil
}

func (a *Amazon) hint(err error) string {
	code, msg, _ := awsc.ErrorCode(err)
	switch {
	case code == "BadRequestException" && strings.Contains(strings.ToLower(msg), "vocabulary"):
		return l10n.T("Check that custom vocabulary "+a.VocabularyName+" is in the same Region and language and is READY",
			"カスタム語彙 "+a.VocabularyName+" が同じリージョン・言語にあり、READY になっているか確認してください")
	case code == "AccessDeniedException":
		return l10n.T("Check that IAM allows transcribe:StartTranscriptionJob and others, and s3:GetObject on the audio (`wincappy doctor`)",
			"IAM で transcribe:StartTranscriptionJob などと、音声への s3:GetObject が許可されているか確認してください（`wincappy doctor`）")
	case code == "LimitExceededException":
		return l10n.T("A limit such as the number of concurrent jobs is exceeded. Run again later", "同時に実行できるジョブ数などの上限を超えています。時間をおいて再実行してください")
	}
	return ""
}

func (a *Amazon) get(ctx context.Context, h session.JobHandle) (*types.TranscriptionJob, error) {
	out, err := a.client.GetTranscriptionJob(ctx, &transcribe.GetTranscriptionJobInput{TranscriptionJobName: sdk.String(h.ID)})
	if err != nil {
		return nil, err
	}
	return out.TranscriptionJob, nil
}

func (a *Amazon) Status(ctx context.Context, h session.JobHandle) (Status, error) {
	j, err := a.get(ctx, h)
	if err != nil {
		if _, msg, ok := awsc.ErrorCode(err); ok && strings.Contains(strings.ToLower(msg), "couldn't be found") {
			return Status{State: session.JobFailed, Message: l10n.T("Job "+h.ID+" not found (start over with --force)", "ジョブ "+h.ID+" が見つかりません（--force でやり直してください）")}, nil
		}
		return Status{}, err
	}
	switch j.TranscriptionJobStatus {
	case types.TranscriptionJobStatusCompleted:
		return Status{State: session.JobDone}, nil
	case types.TranscriptionJobStatusFailed:
		return Status{State: session.JobFailed, Message: sdk.ToString(j.FailureReason)}, nil
	case types.TranscriptionJobStatusQueued:
		return Status{State: session.JobPending, Progress: -1}, nil
	}
	return Status{State: session.JobRunning, Progress: -1}, nil
}

func (a *Amazon) Result(ctx context.Context, h session.JobHandle) ([]tr.Segment, error) {
	j, err := a.get(ctx, h)
	if err != nil {
		return nil, err
	}
	if j.Transcript == nil || j.Transcript.TranscriptFileUri == nil {
		return nil, core.Service(l10n.T("The result file location of "+h.ID+" is unknown", h.ID+" の結果ファイルの場所がわかりません"))
	}
	uri := *j.Transcript.TranscriptFileUri
	body, err := cloud.Do(ctx, cloud.DefaultRetry, l10n.T("Getting the result", "結果の取得"), func() ([]byte, error) {
		req, err := http.NewRequestWithContext(ctx, "GET", uri, nil)
		if err != nil {
			return nil, err
		}
		resp, err := a.Session.HTTPClient().Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != 200 {
			return nil, cloud.ErrorFrom(resp.StatusCode, b)
		}
		return b, nil
	})
	if err != nil {
		return nil, err
	}
	offset, _ := strconv.ParseInt(h.Info["track_offset_ms"], 10, 64)
	lang := h.Info["language"]
	if lang == "" {
		lang = "ja-JP"
	}
	return ParseAmazon(body, h.Track, offset, lang)
}

func (a *Amazon) Cleanup(ctx context.Context, h session.JobHandle) error {
	if obj, ok := awsc.ParseObject(h.Info["object"]); ok {
		if err := a.Session.Delete(ctx, obj); err != nil {
			return err
		}
	}
	_, err := a.client.DeleteTranscriptionJob(ctx, &transcribe.DeleteTranscriptionJobInput{TranscriptionJobName: sdk.String(h.ID)})
	if err != nil {
		if _, msg, ok := awsc.ErrorCode(err); ok && strings.Contains(strings.ToLower(msg), "couldn't be found") {
			return nil
		}
	}
	return err
}

// CheckAPI calls ListTranscriptionJobs (doctor).
func (a *Amazon) CheckAPI(ctx context.Context) error {
	_, err := a.client.ListTranscriptionJobs(ctx, &transcribe.ListTranscriptionJobsInput{MaxResults: sdk.Int32(1)})
	return err
}

// ParseAmazon turns an Amazon Transcribe result (results.items) into segments, split where the
// speaker changes and at sentence ends, pauses and length.
func ParseAmazon(data []byte, track tr.TrackID, offset int64, language string) ([]tr.Segment, error) {
	var obj map[string]any
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil, core.Service(l10n.T("Invalid Amazon Transcribe result", "Amazon Transcribe の結果が不正です"))
	}
	results, ok := obj["results"].(map[string]any)
	if !ok {
		return nil, core.Service(l10n.T("Invalid Amazon Transcribe result", "Amazon Transcribe の結果が不正です"))
	}
	// 古い形式では speaker_labels.segments から時刻で話者を引く
	type span struct {
		s, e  int64
		label string
	}
	var spans []span
	if sl, ok := results["speaker_labels"].(map[string]any); ok {
		segs, _ := sl["segments"].([]any)
		for _, x := range segs {
			m, _ := x.(map[string]any)
			s, ok1 := toFloat(m["start_time"])
			e, ok2 := toFloat(m["end_time"])
			l, ok3 := m["speaker_label"].(string)
			if ok1 && ok2 && ok3 {
				spans = append(spans, span{int64(s * 1000), int64(e * 1000), l})
			}
		}
	}
	speakerAt := func(t int64) string {
		for _, s := range spans {
			if t >= s.s && t < s.e {
				return s.label
			}
		}
		for i := len(spans) - 1; i >= 0; i-- {
			if t >= spans[i].s {
				return spans[i].label
			}
		}
		return ""
	}
	sep := tr.Joiner(language)
	var words []word
	items, _ := results["items"].([]any)
	for _, x := range items {
		item, _ := x.(map[string]any)
		alts, _ := item["alternatives"].([]any)
		var alt map[string]any
		if len(alts) > 0 {
			alt, _ = alts[0].(map[string]any)
		}
		content, _ := alt["content"].(string)
		if item["type"] == "punctuation" {
			if len(words) > 0 {
				words[len(words)-1].text += content
			}
			continue
		}
		s, ok1 := toFloat(item["start_time"])
		e, ok2 := toFloat(item["end_time"])
		if !ok1 || !ok2 || content == "" {
			continue
		}
		w := word{text: content, start: int64(s*1000 + 0.5), end: int64(e*1000 + 0.5), timed: true}
		w.end = max(w.start, w.end)
		if sp, ok := item["speaker_label"].(string); ok {
			w.speaker = sp
		} else {
			w.speaker = speakerAt(w.start)
		}
		if c, ok := toFloat(alt["confidence"]); ok {
			w.conf, w.hasConf = c, true
		}
		words = append(words, w)
	}
	var out []tr.Segment
	start := 0
	for i := 1; i <= len(words); i++ {
		if i == len(words) || words[i].speaker != words[i-1].speaker {
			if start < i {
				out = append(out, splitWords(words[start:i], track, words[start].speaker, offset, sep, nil)...)
			}
			start = i
		}
	}
	return sortSegments(out), nil
}
