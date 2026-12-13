package summary

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"

	"github.com/yteraoka/wincappy/internal/cloud"
	awsc "github.com/yteraoka/wincappy/internal/cloud/aws"
	"github.com/yteraoka/wincappy/internal/cloud/google"
	"github.com/yteraoka/wincappy/internal/config"
	"github.com/yteraoka/wincappy/internal/core"
	"github.com/yteraoka/wincappy/internal/l10n"
)

// ModelOption is a model that can be written in summary.model.
type ModelOption struct {
	ID   string
	Name string
	// Verified is false when a temporary error kept the model from being checked.
	Verified bool
}

// ListModels lists the summary models available to the profile.
//
//   - Vertex AI: publishers/{google,anthropic}/models in Model Garden.
//   - Bedrock: ListFoundationModels (text output) and ListInferenceProfiles (system defined). With a scope such as
//     global or jp in summary.region, the models with an inference profile of that scope; with a Region name,
//     the models that can be called on demand there.
//
// The lists include models that are not enabled for the account (Anthropic's models need to be enabled), so each
// model is called in a way that is not charged (CheckAccess) and only the ones that answer are returned.
func ListModels(ctx context.Context, p config.Profile) ([]ModelOption, error) {
	switch p.SummaryProvider() {
	case "google":
		c, err := NewClient(ctx, p)
		if err != nil {
			return nil, err
		}
		v := c.(*Vertex)
		v.Retry = cloud.NoRetry
		models, err := listVertex(ctx, v.Auth)
		if err != nil {
			return nil, err
		}
		return checkAvailable(ctx, models, func(m string) error { return v.CheckAccess(ctx, m, p.Summary.Effort) })
	case "aws":
		c, err := NewClient(ctx, p)
		if err != nil {
			return nil, err
		}
		b := c.(*Bedrock)
		b.Retry = cloud.NoRetry
		models, err := listBedrock(ctx, b.Session, b.EndpointRegion, b.Routing)
		if err != nil {
			return nil, err
		}
		return checkAvailable(ctx, models, func(m string) error { return b.CheckAccess(ctx, m, p.Summary.Effort) })
	case "local":
		ids, err := NewLocal(p.Summary.BaseURL).Models(ctx)
		if err != nil {
			return nil, err
		}
		sort.Strings(ids)
		out := make([]ModelOption, len(ids))
		for i, id := range ids {
			out[i] = ModelOption{ID: id, Verified: true}
		}
		return out, nil
	}
	return nil, nil
}

func invalidList() error {
	return core.Service(l10n.T("Invalid model list response", "モデル一覧の応答が不正です"))
}

func listVertex(ctx context.Context, auth *google.Auth) ([]ModelOption, error) {
	var out []ModelOption
	for _, publisher := range []string{"google", "anthropic"} {
		token := ""
		for page := 0; page < 20; page++ {
			q := url.Values{"pageSize": {"100"}}
			if token != "" {
				q.Set("pageToken", token)
			}
			// The list does not depend on the location, so the global endpoint is used.
			u := "https://" + google.VertexHost("global") + "/v1beta1/publishers/" + publisher + "/models?" + q.Encode()
			req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
			if err != nil {
				return nil, err
			}
			r, err := auth.Do(req)
			if err != nil {
				return nil, err
			}
			models, next, err := ParseVertexModels(r.Body)
			if err != nil {
				return nil, err
			}
			out = append(out, models...)
			if token = next; token == "" {
				break
			}
		}
	}
	return sortModels(dedup(out)), nil
}

// ParseVertexModels reads publishers.models.list and keeps the models that can write a summary.
func ParseVertexModels(data []byte) ([]ModelOption, string, error) {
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
	var out []ModelOption
	for _, m := range obj.PublisherModels {
		id := m.Name[strings.LastIndex(m.Name, "/")+1:]
		if id == "" || !isVertexTextModel(id) || m.LaunchStage == "DEPRECATED" || m.LaunchStage == "LAUNCH_STAGE_UNSPECIFIED" {
			continue
		}
		out = append(out, ModelOption{ID: id, Name: m.DisplayName, Verified: true})
	}
	return out, obj.NextPageToken, nil
}

// isVertexTextModel keeps Gemini and Claude models that generate text.
func isVertexTextModel(id string) bool {
	m := strings.ToLower(id)
	f := config.FamilyOf(m)
	if f != config.FamilyGemini && f != config.FamilyClaude {
		return false
	}
	for _, x := range []string{"embedding", "image", "tts", "live", "audio", "transcribe", "native", "computer-use", "veo", "imagen"} {
		if strings.Contains(m, x) {
			return false
		}
	}
	return true
}

func bedrockGET(ctx context.Context, s *awsc.Session, region, u string) ([]byte, error) {
	r, err := s.SignedDo(ctx, "GET", u, "bedrock", region, nil, map[string]string{"Accept": "application/json"}, nil)
	if err != nil {
		return nil, err
	}
	return r.Body, nil
}

func listBedrock(ctx context.Context, s *awsc.Session, region, routing string) ([]ModelOption, error) {
	host := "https://bedrock." + region + ".amazonaws.com"
	data, err := bedrockGET(ctx, s, region, host+"/foundation-models?byOutputModality=TEXT")
	if err != nil {
		return nil, err
	}
	models, err := ParseFoundationModels(data)
	if err != nil {
		return nil, err
	}
	var out []ModelOption
	if config.IsAWSRegion(routing) {
		for _, m := range models {
			if o, ok := bedrockOption(m.ID, m.Name); ok && m.OnDemand {
				out = append(out, o)
			}
		}
		return sortModels(dedup(out)), nil
	}
	var profiles []string
	token := ""
	for page := 0; page < 20; page++ {
		q := url.Values{"typeEquals": {"SYSTEM_DEFINED"}, "maxResults": {"1000"}}
		if token != "" {
			q.Set("nextToken", token)
		}
		data, err := bedrockGET(ctx, s, region, host+"/inference-profiles?"+q.Encode())
		if err != nil {
			return nil, err
		}
		ids, next, err := ParseInferenceProfiles(data)
		if err != nil {
			return nil, err
		}
		profiles = append(profiles, ids...)
		if token = next; token == "" {
			break
		}
	}
	names := map[string]string{}
	for _, m := range models {
		names[m.ID] = m.Name
	}
	for _, id := range profiles {
		base, ok := strings.CutPrefix(id, routing+".")
		if !ok {
			continue
		}
		// Only the foundation models with text output (no embeddings or images).
		name, ok := names[base]
		if !ok {
			continue
		}
		if o, ok := bedrockOption(base, name); ok {
			out = append(out, o)
		}
	}
	return sortModels(dedup(out)), nil
}

// FoundationModel is a model in ListFoundationModels.
type FoundationModel struct {
	ID, Name string
	OnDemand bool
}

// ParseFoundationModels reads ListFoundationModels (models that are not ACTIVE are left out).
func ParseFoundationModels(data []byte) ([]FoundationModel, error) {
	var obj struct {
		ModelSummaries []struct {
			ModelID                 string   `json:"modelId"`
			ModelName               string   `json:"modelName"`
			ProviderName            string   `json:"providerName"`
			OutputModalities        []string `json:"outputModalities"`
			InferenceTypesSupported []string `json:"inferenceTypesSupported"`
			ModelLifecycle          *struct {
				Status string `json:"status"`
			} `json:"modelLifecycle"`
		} `json:"modelSummaries"`
	}
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil, invalidList()
	}
	var out []FoundationModel
	for _, m := range obj.ModelSummaries {
		if m.ModelID == "" {
			continue
		}
		if m.OutputModalities != nil && !contains(m.OutputModalities, "TEXT") {
			continue
		}
		if m.ModelLifecycle != nil && m.ModelLifecycle.Status != "" && m.ModelLifecycle.Status != "ACTIVE" {
			continue
		}
		name := strings.TrimSpace(m.ProviderName + " " + m.ModelName)
		out = append(out, FoundationModel{ID: m.ModelID, Name: name, OnDemand: contains(m.InferenceTypesSupported, "ON_DEMAND")})
	}
	return out, nil
}

// ParseInferenceProfiles reads ListInferenceProfiles (the IDs of the ACTIVE profiles).
func ParseInferenceProfiles(data []byte) ([]string, string, error) {
	var obj struct {
		Summaries []struct {
			ID     string `json:"inferenceProfileId"`
			Status string `json:"status"`
		} `json:"inferenceProfileSummaries"`
		NextToken string `json:"nextToken"`
	}
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil, "", invalidList()
	}
	var ids []string
	for _, p := range obj.Summaries {
		if p.ID != "" && (p.Status == "" || p.Status == "ACTIVE") {
			ids = append(ids, p.ID)
		}
	}
	return ids, obj.NextToken, nil
}

// bedrockOption turns a Bedrock model ID (without scope) into the value of summary.model:
// claude-… for Anthropic's models, the Bedrock ID for the others.
func bedrockOption(id, name string) (ModelOption, bool) {
	m := strings.TrimPrefix(id, "anthropic.")
	f := config.FamilyOf(m)
	if f == config.FamilyNone || f == config.FamilyGemini {
		return ModelOption{}, false
	}
	return ModelOption{ID: m, Name: name, Verified: true}, true
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

type availability int

const (
	unavailable availability = iota
	available
	unknown
)

// classify sorts the result of a check. 401 is the same for every model, so it fails the whole list.
func classify(err error) (availability, error) {
	if err == nil {
		return available, nil
	}
	if e, ok := cloud.AsAPIError(err); ok {
		switch e.Status {
		case 401:
			return unavailable, err
		case 400, 403, 404:
			return unavailable, nil
		}
		return unknown, nil
	}
	var ce *core.Error
	if errors.As(err, &ce) {
		return unavailable, nil
	}
	return unknown, nil
}

// checkAvailable checks the models (8 at a time) and keeps the ones that can be used, in order.
// Models that could not be checked are kept with Verified = false.
func checkAvailable(ctx context.Context, models []ModelOption, check func(string) error) ([]ModelOption, error) {
	results := make([]availability, len(models))
	errs := make([]error, len(models))
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i, m := range models {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, id string) {
			defer wg.Done()
			defer func() { <-sem }()
			results[i], errs[i] = classify(check(id))
		}(i, m.ID)
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var out []ModelOption
	for i, m := range models {
		if errs[i] != nil {
			return nil, errs[i]
		}
		switch results[i] {
		case available:
			out = append(out, m)
		case unknown:
			m.Verified = false
			out = append(out, m)
		}
	}
	return out, nil
}

func dedup(list []ModelOption) []ModelOption {
	seen := map[string]bool{}
	var out []ModelOption
	for _, m := range list {
		if !seen[m.ID] {
			seen[m.ID] = true
			out = append(out, m)
		}
	}
	return out
}

// sortModels puts Gemini, then Claude, then the others, each newest (descending ID) first.
func sortModels(list []ModelOption) []ModelOption {
	rank := func(id string) int {
		switch config.FamilyOf(id) {
		case config.FamilyGemini:
			return 0
		case config.FamilyClaude:
			return 1
		}
		return 2
	}
	sort.SliceStable(list, func(i, j int) bool {
		ri, rj := rank(list[i].ID), rank(list[j].ID)
		if ri != rj {
			return ri < rj
		}
		return NaturalLess(list[j].ID, list[i].ID)
	})
	return list
}

// NaturalLess compares strings with the numbers in them compared as numbers (claude-opus-4-10 > claude-opus-4-9).
func NaturalLess(a, b string) bool {
	for a != "" && b != "" {
		da, db := digits(a), digits(b)
		if da > 0 && db > 0 {
			na, nb := strings.TrimLeft(a[:da], "0"), strings.TrimLeft(b[:db], "0")
			if len(na) != len(nb) {
				return len(na) < len(nb)
			}
			if na != nb {
				return na < nb
			}
			a, b = a[da:], b[db:]
			continue
		}
		if a[0] != b[0] {
			return a[0] < b[0]
		}
		a, b = a[1:], b[1:]
	}
	return len(a) < len(b)
}

func digits(s string) int {
	n := 0
	for n < len(s) && s[n] >= '0' && s[n] <= '9' {
		n++
	}
	return n
}
