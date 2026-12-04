package config

import (
	"regexp"
	"strings"
)

// Family is where a summary model is called.
type Family int

const (
	FamilyNone Family = iota
	FamilyClaude
	FamilyGemini
	// FamilyBedrockChat is a non-Anthropic model on Bedrock (moonshotai.kimi-k3.1, ...).
	FamilyBedrockChat
)

var (
	anthropicPrefix = regexp.MustCompile(`^([a-z-]+\.)?anthropic\.`)
	bedrockChatID   = regexp.MustCompile(`^[a-z0-9-]+(\.[a-z0-9-]+)?\.[a-z0-9][a-z0-9._:-]*$`)
	awsRegion       = regexp.MustCompile(`^[a-z]{2}(-gov|-iso[a-z]*)?-[a-z]+-[0-9]+$`)
)

// RoutingPrefixes are the Bedrock inference profile scopes.
var RoutingPrefixes = map[string]bool{"global": true, "us": true, "eu": true, "jp": true, "au": true, "apac": true, "ca": true, "in": true, "us-gov": true}

// FamilyOf chooses the family by model name.
func FamilyOf(model string) Family {
	m := strings.ToLower(model)
	if loc := anthropicPrefix.FindStringIndex(m); loc != nil {
		m = m[loc[1]:]
	}
	switch {
	case strings.HasPrefix(m, "claude-"):
		return FamilyClaude
	case strings.HasPrefix(m, "gemini-"):
		return FamilyGemini
	case IsBedrockChatModel(model):
		return FamilyBedrockChat
	}
	return FamilyNone
}

// IsBedrockChatModel reports a Bedrock model ID that is not Anthropic's (moonshotai.kimi-k3.1, global.zai.glm-5.3).
func IsBedrockChatModel(model string) bool {
	m := strings.ToLower(model)
	if !bedrockChatID.MatchString(m) {
		return false
	}
	return !strings.Contains(m, "anthropic.") && !strings.HasPrefix(m, "claude-") && !strings.HasPrefix(m, "gemini-")
}

// IsAWSRegion reports a Region name such as ap-northeast-1 (not a scope such as jp).
func IsAWSRegion(s string) bool { return awsRegion.MatchString(s) }

func hasRoutingPrefix(model string) bool {
	parts := strings.Split(model, ".")
	return len(parts) >= 3 && RoutingPrefixes[parts[0]]
}

// BedrockModelID turns claude-opus-5-5 into jp.anthropic.claude-opus-5-5 (or anthropic.… for a Region name).
func BedrockModelID(model, routing string) string {
	if strings.Contains(model, "anthropic.") || hasRoutingPrefix(model) {
		return model
	}
	inRegion := IsAWSRegion(routing)
	if strings.HasPrefix(strings.ToLower(model), "claude-") {
		if inRegion {
			return "anthropic." + model
		}
		return routing + ".anthropic." + model
	}
	if inRegion {
		return model
	}
	return routing + "." + model
}
