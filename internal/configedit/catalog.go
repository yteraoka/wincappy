package configedit

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"strings"

	sdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	awsc "github.com/yteraoka/wincappy/internal/cloud/aws"
	"github.com/yteraoka/wincappy/internal/cloud/google"
	"github.com/yteraoka/wincappy/internal/config"
	"github.com/yteraoka/wincappy/internal/core"
	"github.com/yteraoka/wincappy/internal/l10n"
	"github.com/yteraoka/wincappy/internal/summary"
)

// Choice is one value that can be chosen.
type Choice struct {
	// Value is written in the config file.
	Value string
	// Detail describes it (display name, region, ...).
	Detail string
}

// ListKind is what a ListRequest gets from a cloud API.
type ListKind int

const (
	// ListGoogleProjects lists the Google Cloud projects that ADC can see (Cloud Resource Manager).
	ListGoogleProjects ListKind = iota
	// ListGCSBuckets lists the Cloud Storage buckets of Project.
	ListGCSBuckets
	// ListGeminiModels lists the Gemini transcription models on Vertex AI.
	ListGeminiModels
	// ListS3Buckets lists the S3 buckets that the AWS profile can see.
	ListS3Buckets
	// ListSummaryModels lists the summary models of Profile.
	ListSummaryModels
)

// ListRequest is a list to get from a cloud API.
type ListRequest struct {
	Kind ListKind
	// Project is the Google Cloud project (buckets, and the quota project for the model list).
	Project string
	// AWSProfile and AWSRegion are aws.profile and aws.region as written.
	AWSProfile, AWSRegion string
	// Profile is the profile for ListSummaryModels.
	Profile config.Profile
}

// Key identifies the list (requests with the same key share the result).
func (r ListRequest) Key() string {
	switch r.Kind {
	case ListGoogleProjects:
		return "google-projects"
	case ListGCSBuckets:
		return "gcs|" + r.Project
	case ListGeminiModels:
		return "gemini|" + r.Project
	case ListS3Buckets:
		return "s3|" + r.AWSProfile + "|" + r.AWSRegion
	case ListSummaryModels:
		p := r.Profile
		switch p.SummaryProvider() {
		case "google":
			return "summary|google|" + p.SummaryProjectID() + "|" + p.Summary.Region
		case "aws":
			return "summary|aws|" + p.AWS.Profile + "|" + p.AWS.Region + "|" + p.Summary.Region
		case "local":
			return "summary|local|" + p.Summary.BaseURL
		}
		return "summary|" + p.SummaryProvider()
	}
	return ""
}

// Fetch gets the list.
func Fetch(ctx context.Context, r ListRequest) ([]Choice, error) {
	switch r.Kind {
	case ListGoogleProjects:
		auth, err := google.LoadADC(ctx, "")
		if err != nil {
			return nil, err
		}
		return googleProjects(ctx, auth)
	case ListGCSBuckets:
		auth, err := google.LoadADC(ctx, r.Project)
		if err != nil {
			return nil, err
		}
		return gcsBuckets(ctx, auth, r.Project)
	case ListGeminiModels:
		auth, err := google.LoadADC(ctx, r.Project)
		if err != nil {
			return nil, err
		}
		return geminiModels(ctx, auth)
	case ListS3Buckets:
		s, err := awsc.Load(ctx, r.AWSProfile, r.AWSRegion)
		if err != nil {
			return nil, err
		}
		region := s.Region()
		if region == "" {
			region = "us-east-1"
		}
		return s3Buckets(ctx, s, region)
	case ListSummaryModels:
		models, err := summary.ListModels(ctx, r.Profile)
		if err != nil {
			return nil, err
		}
		out := make([]Choice, len(models))
		for i, m := range models {
			detail := m.Name
			if !m.Verified {
				detail = strings.TrimPrefix(detail+", "+l10n.T("not verified", "未確認"), ", ")
			}
			out[i] = Choice{m.ID, detail}
		}
		return out, nil
	}
	return nil, nil
}

func invalidList() error {
	return core.Service(l10n.T("Invalid list response", "一覧の応答が不正です"))
}

func googleGET(ctx context.Context, auth *google.Auth, u string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, err
	}
	r, err := auth.Do(req)
	if err != nil {
		return nil, err
	}
	return r.Body, nil
}

// pages calls get with each page token (up to 20 pages).
func pages(get func(token string) ([]Choice, string, error)) ([]Choice, error) {
	var out []Choice
	token := ""
	for i := 0; i < 20; i++ {
		list, next, err := get(token)
		if err != nil {
			return nil, err
		}
		out = append(out, list...)
		if token = next; token == "" {
			break
		}
	}
	return out, nil
}

func sortByValue(list []Choice) []Choice {
	sort.SliceStable(list, func(i, j int) bool { return list[i].Value < list[j].Value })
	return list
}

func googleProjects(ctx context.Context, auth *google.Auth) ([]Choice, error) {
	list, err := pages(func(token string) ([]Choice, string, error) {
		q := url.Values{"filter": {"lifecycleState:ACTIVE"}, "pageSize": {"500"}}
		if token != "" {
			q.Set("pageToken", token)
		}
		data, err := googleGET(ctx, auth, "https://cloudresourcemanager.googleapis.com/v1/projects?"+q.Encode())
		if err != nil {
			return nil, "", err
		}
		return ParseProjects(data)
	})
	return sortByValue(list), err
}

// ParseProjects reads projects.list of Cloud Resource Manager v1.
func ParseProjects(data []byte) ([]Choice, string, error) {
	var obj struct {
		Projects []struct {
			ProjectID string `json:"projectId"`
			Name      string `json:"name"`
		} `json:"projects"`
		NextPageToken string `json:"nextPageToken"`
	}
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil, "", invalidList()
	}
	var out []Choice
	for _, p := range obj.Projects {
		if p.ProjectID == "" {
			continue
		}
		c := Choice{Value: p.ProjectID}
		if p.Name != p.ProjectID {
			c.Detail = p.Name
		}
		out = append(out, c)
	}
	return out, obj.NextPageToken, nil
}

func gcsBuckets(ctx context.Context, auth *google.Auth, project string) ([]Choice, error) {
	list, err := pages(func(token string) ([]Choice, string, error) {
		q := url.Values{"project": {project}, "maxResults": {"1000"}, "fields": {"items(name,location),nextPageToken"}}
		if token != "" {
			q.Set("pageToken", token)
		}
		data, err := googleGET(ctx, auth, "https://storage.googleapis.com/storage/v1/b?"+q.Encode())
		if err != nil {
			return nil, "", err
		}
		return ParseGCSBuckets(data)
	})
	return sortByValue(list), err
}

// ParseGCSBuckets reads buckets.list of Cloud Storage.
func ParseGCSBuckets(data []byte) ([]Choice, string, error) {
	var obj struct {
		Items []struct {
			Name     string `json:"name"`
			Location string `json:"location"`
		} `json:"items"`
		NextPageToken string `json:"nextPageToken"`
	}
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil, "", invalidList()
	}
	var out []Choice
	for _, b := range obj.Items {
		if b.Name != "" {
			out = append(out, Choice{b.Name, strings.ToLower(b.Location)})
		}
	}
	return out, obj.NextPageToken, nil
}

func geminiModels(ctx context.Context, auth *google.Auth) ([]Choice, error) {
	list, err := pages(func(token string) ([]Choice, string, error) {
		q := url.Values{"pageSize": {"100"}}
		if token != "" {
			q.Set("pageToken", token)
		}
		data, err := googleGET(ctx, auth, "https://"+google.VertexHost("global")+"/v1beta1/publishers/google/models?"+q.Encode())
		if err != nil {
			return nil, "", err
		}
		return ParseTranscribeModels(data)
	})
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []Choice
	for _, c := range list {
		if !seen[c.Value] {
			seen[c.Value] = true
			out = append(out, c)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return summary.NaturalLess(out[j].Value, out[i].Value) })
	return out, nil
}

// ParseTranscribeModels reads publishers.models.list and keeps the Gemini transcription models (not the live ones).
func ParseTranscribeModels(data []byte) ([]Choice, string, error) {
	var obj struct {
		PublisherModels []struct {
			Name        string `json:"name"`
			DisplayName string `json:"displayName"`
			LaunchStage string `json:"launchStage"`
		} `json:"publisherModels"`
		NextPageToken string `json:"nextPageToken"`
	}
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil, "", invalidList()
	}
	var out []Choice
	for _, m := range obj.PublisherModels {
		id := m.Name[strings.LastIndex(m.Name, "/")+1:]
		l := strings.ToLower(id)
		if !strings.HasPrefix(l, "gemini") || !strings.Contains(l, "transcribe") || strings.Contains(l, "live") {
			continue
		}
		if m.LaunchStage == "DEPRECATED" || m.LaunchStage == "LAUNCH_STAGE_UNSPECIFIED" {
			continue
		}
		out = append(out, Choice{id, m.DisplayName})
	}
	return out, obj.NextPageToken, nil
}

func s3Buckets(ctx context.Context, s *awsc.Session, region string) ([]Choice, error) {
	client := s3.NewFromConfig(s.Config, func(o *s3.Options) { o.Region = region })
	list, err := pages(func(token string) ([]Choice, string, error) {
		in := &s3.ListBucketsInput{MaxBuckets: sdk.Int32(1000)}
		if token != "" {
			in.ContinuationToken = sdk.String(token)
		}
		out, err := client.ListBuckets(ctx, in)
		if err != nil {
			return nil, "", core.Service(l10n.T("Cannot list the S3 buckets: "+err.Error(), "S3 のバケットを一覧できません: "+err.Error()))
		}
		var list []Choice
		for _, b := range out.Buckets {
			if n := sdk.ToString(b.Name); n != "" {
				list = append(list, Choice{n, sdk.ToString(b.BucketRegion)})
			}
		}
		return list, sdk.ToString(out.ContinuationToken), nil
	})
	return sortByValue(list), err
}

// Presets are the choices that need no cloud API.

var Languages = []Choice{
	{"ja-JP", "日本語"}, {"en-US", "English (US)"}, {"en-GB", "English (UK)"},
	{"zh-CN", "中文（简体）"}, {"zh-TW", "中文（繁體）"}, {"ko-KR", "한국어"},
	{"fr-FR", "Français"}, {"de-DE", "Deutsch"}, {"es-ES", "Español"},
}

// TranscribeProviders lists transcribe.provider.
func TranscribeProviders() []Choice {
	return []Choice{
		{"google", l10n.T("Google Cloud (Gemini on Vertex AI)", "Google Cloud（Vertex AI の Gemini）")},
		{"aws", l10n.T("AWS (Amazon Transcribe)", "AWS（Amazon Transcribe）")},
		{"azure", l10n.T("Azure (MAI-Transcribe on Azure Speech)", "Azure（Azure Speech の MAI-Transcribe）")},
		{"none", l10n.T("None: record only", "使わない: 録音だけ行う")},
	}
}

// SummaryProviders lists summary.provider.
func SummaryProviders() []Choice {
	return []Choice{
		{"google", l10n.T("Google Cloud (Claude / Gemini on Vertex AI)", "Google Cloud（Vertex AI の Claude / Gemini）")},
		{"aws", l10n.T("AWS (Claude and other models on Amazon Bedrock)", "AWS（Amazon Bedrock の Claude など）")},
		{"local", l10n.T("A local LLM server (Ollama, LM Studio, ...)", "手元の LLM サーバー（Ollama・LM Studio など）")},
		{"none", l10n.T("No summary", "要約しない")},
	}
}

// GeminiLocations are the locations for Gemini.
func GeminiLocations() []Choice {
	return []Choice{
		{"global", l10n.T("lowest latency and price", "遅延・料金とも最も小さい")},
		{"us", l10n.T("processed in the US only", "米国内だけで処理")},
		{"eu", l10n.T("processed in the EU only", "EU 内だけで処理")},
	}
}

// VertexSummaryRegions are the Vertex AI locations for summaries.
func VertexSummaryRegions() []Choice {
	return []Choice{
		{"global", l10n.T("processed anywhere", "処理する場所を限定しない")},
		{"us", l10n.T("processed in the US only, about 10% more expensive", "米国内だけで処理。約 10% 高い")},
		{"eu", l10n.T("processed in the EU only, about 10% more expensive", "EU 内だけで処理。約 10% 高い")},
	}
}

// BedrockScopes are the inference profile scopes.
func BedrockScopes() []Choice {
	return []Choice{
		{"global", l10n.T("global cross-Region inference", "グローバルのクロスリージョン推論")},
		{"jp", l10n.T("Japan", "日本")}, {"us", l10n.T("United States", "米国")}, {"eu", "EU"},
		{"au", l10n.T("Australia", "オーストラリア")}, {"apac", l10n.T("Asia Pacific", "アジアパシフィック")},
		{"ca", l10n.T("Canada", "カナダ")}, {"us-gov", "AWS GovCloud (US)"},
	}
}

// AWSRegions are common Regions.
var AWSRegions = func() []Choice {
	var out []Choice
	for _, r := range []string{"ap-northeast-1", "ap-northeast-3", "ap-northeast-2", "ap-southeast-1", "ap-southeast-2", "ap-south-1",
		"us-east-1", "us-east-2", "us-west-2", "ca-central-1", "eu-west-1", "eu-west-2", "eu-central-1", "sa-east-1"} {
		out = append(out, Choice{Value: r})
	}
	return out
}()

// AzureModels are the MAI-Transcribe models.
var AzureModels = []Choice{{config.DefaultAzureModel, ""}, {"MAI-Transcribe-2", ""}}

// LocalServers are the usual URLs of local LLM servers.
var LocalServers = []Choice{
	{config.DefaultLocalBaseURL, "Ollama"}, {"http://localhost:1234/v1", "LM Studio"}, {"http://localhost:8080/v1", "llama.cpp server"},
}
