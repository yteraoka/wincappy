package config

import "testing"

const sample = `
[profiles.default]
language = "en-US"

[profiles.default.google]
project_id = "p"
bucket = "b"

[profiles.default.transcribe]
provider = "google"
chunk_minutes = 10
custom_vocabulary = ["cappy"]

[profiles.aws.aws]
region = "ap-northeast-1"
bucket = "bb"

[profiles.aws.transcribe]
provider = "aws"
max_speakers = 4

[profiles.aws.summary]
region = "jp"

[profiles.az.azure]
endpoint = "https://x.cognitiveservices.azure.com"

[profiles.az.transcribe]
provider = "azure"
`

func TestParse(t *testing.T) {
	c, err := Parse(sample, "x")
	if err != nil {
		t.Fatal(err)
	}
	d, _ := c.Profile("")
	if d.Language != "en-US" || d.Service() != ServiceGemini || d.ChunkMinutes(ServiceGemini) != 10 || d.TranscribeModel() != DefaultGeminiModel {
		t.Fatalf("%+v", d)
	}
	a, _ := c.Profile("aws")
	if a.Service() != ServiceAmazon || a.SummaryProvider() != "aws" || a.Summary.Model != DefaultBedrockModel {
		t.Fatalf("%+v", a)
	}
	z, _ := c.Profile("az")
	if z.SummaryProvider() != "none" || z.TranscribeModel() != DefaultAzureModel {
		t.Fatalf("%+v", z)
	}
	if _, err := c.Profile("nope"); err == nil {
		t.Fatal("unknown profile")
	}
}

func TestInvalid(t *testing.T) {
	for _, s := range []string{
		"[profiles.x.transcribe]\nprovider = \"local\"",
		"[profiles.x.transcribe]\nprovider = \"aws\"\nmax_speakers = 1",
		"[profiles.x.summary]\neffort = \"huge\"",
		"[profiles.x.summary]\nmodel = \"gpt-5\"",
	} {
		if _, err := Parse(s, "x"); err == nil {
			t.Errorf("expected error for %q", s)
		}
	}
}

func TestModels(t *testing.T) {
	if FamilyOf("jp.anthropic.claude-opus-5-5") != FamilyClaude || FamilyOf("gemini-4-hydrogen") != FamilyGemini ||
		FamilyOf("moonshotai.kimi-k3.1") != FamilyBedrockChat || FamilyOf("gpt-5") != FamilyNone {
		t.Fatal("family")
	}
	if BedrockModelID("claude-opus-5-5", "jp") != "jp.anthropic.claude-opus-5-5" ||
		BedrockModelID("claude-opus-5-5", "ap-northeast-1") != "anthropic.claude-opus-5-5" ||
		BedrockModelID("global.zai.glm-5.3", "jp") != "global.zai.glm-5.3" {
		t.Fatal("bedrock id")
	}
}
