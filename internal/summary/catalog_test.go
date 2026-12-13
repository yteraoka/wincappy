package summary

import (
	"context"
	"errors"
	"testing"

	"github.com/yteraoka/wincappy/internal/cloud"
)

func TestParseVertexModels(t *testing.T) {
	models, next, err := ParseVertexModels([]byte(`{"publisherModels":[
		{"name":"publishers/google/models/gemini-4-hydrogen","displayName":"Gemini 4"},
		{"name":"publishers/google/models/gemini-embedding-2"},
		{"name":"publishers/anthropic/models/claude-opus-5-5"},
		{"name":"publishers/google/models/gemini-1.5-pro","launchStage":"DEPRECATED"}],"nextPageToken":"n"}`))
	if err != nil || next != "n" || len(models) != 2 || models[0].Name != "Gemini 4" || models[1].ID != "claude-opus-5-5" {
		t.Fatal(models, next, err)
	}
}

func TestParseBedrockLists(t *testing.T) {
	fm, err := ParseFoundationModels([]byte(`{"modelSummaries":[
		{"modelId":"anthropic.claude-opus-5-5","providerName":"Anthropic","modelName":"Claude Opus 5.5","outputModalities":["TEXT"],"inferenceTypesSupported":["INFERENCE_PROFILE"]},
		{"modelId":"amazon.titan-embed","outputModalities":["EMBEDDING"]},
		{"modelId":"moonshotai.kimi-k3.1","outputModalities":["TEXT"],"inferenceTypesSupported":["ON_DEMAND"],"modelLifecycle":{"status":"ACTIVE"}},
		{"modelId":"anthropic.claude-2","outputModalities":["TEXT"],"modelLifecycle":{"status":"LEGACY"}}]}`))
	if err != nil || len(fm) != 2 || fm[0].Name != "Anthropic Claude Opus 5.5" || fm[0].OnDemand || !fm[1].OnDemand {
		t.Fatal(fm, err)
	}
	ids, next, err := ParseInferenceProfiles([]byte(`{"inferenceProfileSummaries":[{"inferenceProfileId":"jp.anthropic.claude-opus-5-5","status":"ACTIVE"},{"inferenceProfileId":"us.x","status":"DISABLED"}]}`))
	if err != nil || len(ids) != 1 || next != "" {
		t.Fatal(ids, next, err)
	}
	if o, ok := bedrockOption("anthropic.claude-opus-5-5", "x"); !ok || o.ID != "claude-opus-5-5" {
		t.Fatal(o, ok)
	}
}

func TestSortAndCheck(t *testing.T) {
	list := sortModels([]ModelOption{{ID: "moonshotai.kimi-k3.1"}, {ID: "claude-opus-4-9"}, {ID: "claude-opus-4-10"}, {ID: "gemini-3-pro"}})
	want := []string{"gemini-3-pro", "claude-opus-4-10", "claude-opus-4-9", "moonshotai.kimi-k3.1"}
	for i, w := range want {
		if list[i].ID != w {
			t.Fatalf("%d: %v", i, list)
		}
	}
	got, err := checkAvailable(context.Background(), list, func(id string) error {
		switch id {
		case "claude-opus-4-9":
			return &cloud.APIError{Status: 404}
		case "claude-opus-4-10":
			return &cloud.APIError{Status: 503}
		}
		return nil
	})
	if err != nil || len(got) != 3 || got[1].Verified {
		t.Fatal(got, err)
	}
	if _, err := checkAvailable(context.Background(), list, func(string) error { return &cloud.APIError{Status: 401} }); err == nil {
		t.Fatal("401 fails the list")
	}
	if _, err := checkAvailable(context.Background(), list, func(string) error { return errors.New("net") }); err != nil {
		t.Fatal(err)
	}
}
