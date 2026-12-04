package summary

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/yteraoka/wincappy/internal/cloud"
	awsc "github.com/yteraoka/wincappy/internal/cloud/aws"
	"github.com/yteraoka/wincappy/internal/cloud/google"
	"github.com/yteraoka/wincappy/internal/config"
	"github.com/yteraoka/wincappy/internal/core"
	"github.com/yteraoka/wincappy/internal/l10n"
)

// Request is one request to a model.
type Request struct {
	System    string
	User      string
	MaxTokens int
	Effort    string
}

// Response of a model. StopReason uses Claude's words: end_turn / max_tokens / refusal.
type Response struct {
	Text            string
	Model           string
	StopReason      string
	RefusalCategory string
	InputTokens     *int
	OutputTokens    *int
}

// Client calls a summary model.
type Client interface {
	ProviderName() string
	Region() string
	Generate(ctx context.Context, r Request, model string) (Response, error)
	// CheckAccess checks without being billed that the model can be used (doctor).
	CheckAccess(ctx context.Context, model, effort string) error
}

// AnthropicVersion is the anthropic_version for Claude on Vertex AI and Bedrock.
const AnthropicVersion = "2026-10-21"

func messagesBody(r Request) map[string]any {
	return map[string]any{
		"max_tokens":    r.MaxTokens,
		"stream":        true,
		"system":        r.System,
		"messages":      []any{map[string]any{"role": "user", "content": r.User}},
		"thinking":      map[string]any{"type": "adaptive"},
		"output_config": map[string]any{"effort": r.Effort},
	}
}

func payload(line string) (string, bool) {
	p, ok := strings.CutPrefix(line, "data:")
	if !ok {
		return "", false
	}
	p = strings.TrimSpace(p)
	return p, p != ""
}

func intPtr(v any) *int {
	if f, ok := v.(float64); ok {
		n := int(f)
		return &n
	}
	return nil
}

// ClaudeStream assembles a Messages API stream.
type ClaudeStream struct {
	model             string
	text              strings.Builder
	textBlocks        map[int]bool
	stop, category    string
	in, out           *int
	sawEvent, stopped bool
}

// NewClaudeStream starts a parser.
func NewClaudeStream(model string) *ClaudeStream {
	return &ClaudeStream{model: model, textBlocks: map[int]bool{}}
}

func totalInput(u map[string]any) *int {
	i := intPtr(u["input_tokens"])
	if i == nil {
		return nil
	}
	n := *i
	for _, k := range []string{"cache_creation_input_tokens", "cache_read_input_tokens"} {
		if v := intPtr(u[k]); v != nil {
			n += *v
		}
	}
	return &n
}

// Feed handles one line.
func (c *ClaudeStream) Feed(line string) error {
	p, ok := payload(line)
	if !ok || p == "[DONE]" {
		return nil
	}
	var obj map[string]any
	if json.Unmarshal([]byte(p), &obj) != nil {
		return nil //nolint:nilerr // lines that are not JSON are skipped
	}
	typ, _ := obj["type"].(string)
	if typ == "" {
		return nil
	}
	c.sawEvent = true
	switch typ {
	case "message_start":
		if msg, ok := obj["message"].(map[string]any); ok {
			if m, _ := msg["model"].(string); m != "" {
				c.model = m
			}
			if u, ok := msg["usage"].(map[string]any); ok {
				c.in = totalInput(u)
				c.out = intPtr(u["output_tokens"])
			}
		}
	case "content_block_start":
		idx := intPtr(obj["index"])
		if b, ok := obj["content_block"].(map[string]any); ok && idx != nil && b["type"] == "text" {
			c.textBlocks[*idx] = true
			if t, _ := b["text"].(string); t != "" {
				c.text.WriteString(t)
			}
		}
	case "content_block_delta":
		idx := intPtr(obj["index"])
		if d, ok := obj["delta"].(map[string]any); ok && idx != nil && c.textBlocks[*idx] && d["type"] == "text_delta" {
			t, _ := d["text"].(string)
			c.text.WriteString(t)
		}
	case "message_delta":
		if d, ok := obj["delta"].(map[string]any); ok {
			if r, _ := d["stop_reason"].(string); r != "" {
				c.stop = r
			}
			if sd, ok := d["stop_details"].(map[string]any); ok {
				c.category, _ = sd["category"].(string)
			}
		}
		if u, ok := obj["usage"].(map[string]any); ok {
			if o := intPtr(u["output_tokens"]); o != nil {
				c.out = o
			}
			if i := totalInput(u); i != nil {
				c.in = i
			}
		}
	case "message_stop":
		c.stopped = true
	case "error":
		e, _ := obj["error"].(map[string]any)
		et, _ := e["type"].(string)
		msg, _ := e["message"].(string)
		status := map[string]int{"overloaded_error": 529, "rate_limit_error": 429, "api_error": 500, "timeout_error": 504}[et]
		if status == 0 {
			status = 400
		}
		return &cloud.APIError{Status: status, Code: et, Message: msg}
	}
	return nil
}

// Finish returns the response.
func (c *ClaudeStream) Finish() (Response, error) {
	if !c.sawEvent {
		return Response{}, core.Service(l10n.T("The summary response is empty", "要約の応答が空です"))
	}
	if !c.stopped && c.stop == "" {
		return Response{}, &cloud.APIError{Status: 503, Code: "incomplete_stream", Message: l10n.T("The response was cut off", "応答が途中で切れました")}
	}
	return Response{Text: strings.TrimSpace(c.text.String()), Model: c.model, StopReason: c.stop, RefusalCategory: c.category, InputTokens: c.in, OutputTokens: c.out}, nil
}

// GeminiStream assembles a streamGenerateContent?alt=sse stream.
type GeminiStream struct {
	model         string
	text          strings.Builder
	finish, block string
	in, out       *int
	sawEvent      bool
}

// NewGeminiStream starts a parser.
func NewGeminiStream(model string) *GeminiStream { return &GeminiStream{model: model} }

var blockedReasons = map[string]bool{"SAFETY": true, "RECITATION": true, "BLOCKLIST": true, "PROHIBITED_CONTENT": true, "SPII": true, "IMAGE_SAFETY": true, "MODEL_ARMOR": true}

// Feed handles one line.
func (g *GeminiStream) Feed(line string) error {
	p, ok := payload(line)
	if !ok {
		return nil
	}
	var obj map[string]any
	if json.Unmarshal([]byte(p), &obj) != nil {
		return nil //nolint:nilerr // lines that are not JSON are skipped
	}
	if e, ok := obj["error"].(map[string]any); ok {
		code := 500
		if c := intPtr(e["code"]); c != nil {
			code = *c
		}
		st, _ := e["status"].(string)
		msg, _ := e["message"].(string)
		return &cloud.APIError{Status: code, Code: st, Message: msg}
	}
	g.sawEvent = true
	if v, _ := obj["modelVersion"].(string); v != "" {
		g.model = v
	}
	if fb, ok := obj["promptFeedback"].(map[string]any); ok {
		if r, _ := fb["blockReason"].(string); r != "" {
			g.block = r
		}
	}
	if cands, ok := obj["candidates"].([]any); ok && len(cands) > 0 {
		c, _ := cands[0].(map[string]any)
		if content, ok := c["content"].(map[string]any); ok {
			parts, _ := content["parts"].([]any)
			for _, x := range parts {
				part, _ := x.(map[string]any)
				if th, _ := part["thought"].(bool); th {
					continue
				}
				t, _ := part["text"].(string)
				g.text.WriteString(t)
			}
		}
		if r, _ := c["finishReason"].(string); r != "" && r != "FINISH_REASON_UNSPECIFIED" {
			g.finish = r
		}
	}
	if u, ok := obj["usageMetadata"].(map[string]any); ok {
		if i := intPtr(u["promptTokenCount"]); i != nil {
			g.in = i
		}
		n := 0
		for _, k := range []string{"candidatesTokenCount", "thoughtsTokenCount"} {
			if v := intPtr(u[k]); v != nil {
				n += *v
			}
		}
		if n > 0 {
			g.out = &n
		}
	}
	return nil
}

// Finish returns the response.
func (g *GeminiStream) Finish() (Response, error) {
	if !g.sawEvent {
		return Response{}, core.Service(l10n.T("The summary response is empty", "要約の応答が空です"))
	}
	r := Response{Text: strings.TrimSpace(g.text.String()), Model: g.model, InputTokens: g.in, OutputTokens: g.out}
	switch {
	case g.block != "":
		r.StopReason, r.RefusalCategory = "refusal", strings.ToLower(g.block)
	case g.finish == "STOP":
		r.StopReason = "end_turn"
	case g.finish == "MAX_TOKENS":
		r.StopReason = "max_tokens"
	case blockedReasons[g.finish]:
		r.StopReason, r.RefusalCategory = "refusal", strings.ToLower(g.finish)
	case g.finish != "":
		r.StopReason = strings.ToLower(g.finish)
	default:
		return Response{}, &cloud.APIError{Status: 503, Code: "incomplete_stream", Message: l10n.T("The response was cut off", "応答が途中で切れました")}
	}
	return r, nil
}

// ChatStream assembles an OpenAI-compatible Chat Completions stream (Bedrock, local servers).
type ChatStream struct {
	model          string
	text, refusal  strings.Builder
	finish         string
	in, out        *int
	sawChunk, done bool
}

// NewChatStream starts a parser.
func NewChatStream(model string) *ChatStream { return &ChatStream{model: model} }

// Feed handles one line.
func (c *ChatStream) Feed(line string) error {
	p, ok := payload(line)
	if !ok {
		return nil
	}
	if p == "[DONE]" {
		c.done = true
		return nil
	}
	var obj map[string]any
	if json.Unmarshal([]byte(p), &obj) != nil {
		return nil //nolint:nilerr // lines that are not JSON are skipped
	}
	if e, ok := obj["error"].(map[string]any); ok {
		typ, _ := e["type"].(string)
		if typ == "" {
			typ, _ = e["code"].(string)
		}
		msg, _ := e["message"].(string)
		status := map[string]int{"rate_limit_error": 429, "overloaded_error": 529, "server_error": 500, "api_error": 500}[typ]
		if status == 0 {
			status = 400
		}
		return &cloud.APIError{Status: status, Code: typ, Message: msg}
	}
	c.sawChunk = true
	if m, _ := obj["model"].(string); m != "" {
		c.model = m
	}
	if u, ok := obj["usage"].(map[string]any); ok {
		if i := intPtr(u["prompt_tokens"]); i != nil {
			c.in = i
		}
		if o := intPtr(u["completion_tokens"]); o != nil {
			c.out = o
		}
	}
	choices, _ := obj["choices"].([]any)
	for _, x := range choices {
		ch, _ := x.(map[string]any)
		if d, ok := ch["delta"].(map[string]any); ok {
			t, _ := d["content"].(string)
			c.text.WriteString(t)
			r, _ := d["refusal"].(string)
			c.refusal.WriteString(r)
		}
		if f, _ := ch["finish_reason"].(string); f != "" {
			c.finish = f
		}
	}
	return nil
}

// Finish returns the response.
func (c *ChatStream) Finish() (Response, error) {
	if !c.sawChunk {
		return Response{}, core.Service(l10n.T("The summary response is empty", "要約の応答が空です"))
	}
	if !c.done && c.finish == "" {
		return Response{}, &cloud.APIError{Status: 503, Code: "incomplete_stream", Message: l10n.T("The response was cut off", "応答が途中で切れました")}
	}
	text := strings.TrimSpace(c.text.String())
	r := Response{Text: text, Model: c.model, InputTokens: c.in, OutputTokens: c.out}
	refused := c.refusal.Len() > 0 && text == ""
	switch {
	case refused:
		r.StopReason, r.RefusalCategory = "refusal", c.refusal.String()
	case c.finish == "stop":
		r.StopReason = "end_turn"
	case c.finish == "length":
		r.StopReason = "max_tokens"
	case c.finish == "content_filter":
		r.StopReason = "refusal"
	default:
		r.StopReason = c.finish
	}
	return r, nil
}

type parser interface {
	Feed(string) error
	Finish() (Response, error)
}

// Vertex calls Claude and Gemini on Vertex AI.
type Vertex struct {
	ProjectID string
	Location  string
	Auth      *google.Auth
	Retry     cloud.Retry
}

func (v *Vertex) ProviderName() string { return "vertex" }
func (v *Vertex) Region() string       { return v.Location }

func (v *Vertex) endpoint(publisher, model, method string) string {
	return fmt.Sprintf("https://%s/v1/projects/%s/locations/%s/publishers/%s/models/%s:%s",
		google.VertexHost(v.Location), v.ProjectID, v.Location, publisher, model, method)
}

func (v *Vertex) stream(ctx context.Context, url string, body []byte, model string, newParser func() parser) (Response, error) {
	return cloud.Do(ctx, v.Retry, l10n.T("Summary ("+model+")", "要約（"+model+"）"), func() (Response, error) {
		req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
		if err != nil {
			return Response{}, err
		}
		req.Header.Set("Content-Type", "application/json")
		if err := v.Auth.Authorize(req); err != nil {
			return Response{}, err
		}
		p := newParser()
		status, head, err := cloud.StreamLines(v.Auth.Client(), req, p.Feed)
		if err != nil {
			return Response{}, err
		}
		if status != 200 {
			return Response{}, cloud.ErrorFrom(status, head)
		}
		return p.Finish()
	})
}

// UsesThinkingLevel: Gemini 3 and later take thinkingLevel; 2.5 and earlier are left to dynamic thinking.
func UsesThinkingLevel(model string) bool {
	rest := strings.TrimPrefix(strings.ToLower(model), "gemini-")
	i := 0
	for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
		i++
	}
	if i == 0 {
		return true
	}
	major := 0
	_, _ = fmt.Sscanf(rest[:i], "%d", &major)
	return major >= 3
}

// ThinkingLevel maps the effort to Gemini's thinkingLevel.
func ThinkingLevel(effort string) string {
	switch effort {
	case "low":
		return "LOW"
	case "medium":
		return "MEDIUM"
	}
	return "HIGH"
}

func geminiBody(r Request, model string, thinking bool) []byte {
	gen := map[string]any{"maxOutputTokens": r.MaxTokens}
	if thinking && UsesThinkingLevel(model) {
		gen["thinkingConfig"] = map[string]any{"thinkingLevel": ThinkingLevel(r.Effort)}
	}
	data, _ := json.Marshal(map[string]any{
		"systemInstruction": map[string]any{"parts": []any{map[string]any{"text": r.System}}},
		"contents":          []any{map[string]any{"role": "user", "parts": []any{map[string]any{"text": r.User}}}},
		"generationConfig":  gen,
	})
	return data
}

func (v *Vertex) Generate(ctx context.Context, r Request, model string) (Response, error) {
	switch config.FamilyOf(model) {
	case config.FamilyClaude:
		b := messagesBody(r)
		b["anthropic_version"] = AnthropicVersion
		data, _ := json.Marshal(b)
		return v.stream(ctx, v.endpoint("anthropic", model, "streamRawPredict"), data, model, func() parser { return NewClaudeStream(model) })
	case config.FamilyGemini:
		url := v.endpoint("google", model, "streamGenerateContent") + "?alt=sse"
		resp, err := v.stream(ctx, url, geminiBody(r, model, true), model, func() parser { return NewGeminiStream(model) })
		if e, ok := cloud.AsAPIError(err); ok && e.Status == 400 && strings.Contains(strings.ToLower(e.Message), "thinking") {
			core.Log.Warn(l10n.T(model+" rejected the thinking settings. Retrying with the defaults: "+e.Message, model+" が思考の設定を受け付けませんでした。既定の設定で再試行します: "+e.Message))
			return v.stream(ctx, url, geminiBody(r, model, false), model, func() parser { return NewGeminiStream(model) })
		}
		return resp, err
	}
	return Response{}, core.Usage(l10n.T("Invalid summary model name: "+model+" (a Vertex AI model ID starting with claude- or gemini-)", "要約のモデル名が不正です: "+model+"（claude- または gemini- で始まる Vertex AI のモデル ID）"))
}

func (v *Vertex) CheckAccess(ctx context.Context, model, effort string) error {
	switch config.FamilyOf(model) {
	case config.FamilyClaude:
		// わざと不正な本文（max_tokens = 0）を送る。権限は本文の検証より先に確かめられるので、400 なら使える
		data, _ := json.Marshal(map[string]any{"anthropic_version": AnthropicVersion, "max_tokens": 0, "messages": []any{map[string]any{"role": "user", "content": "ping"}}})
		req, err := http.NewRequestWithContext(ctx, "POST", v.endpoint("anthropic", model, "rawPredict"), bytes.NewReader(data))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		_, err = v.Auth.Do(req)
		if e, ok := cloud.AsAPIError(err); ok && e.Status == 400 {
			return nil
		}
		return err
	case config.FamilyGemini:
		data, _ := json.Marshal(map[string]any{"contents": []any{map[string]any{"role": "user", "parts": []any{map[string]any{"text": "ping"}}}}})
		req, err := http.NewRequestWithContext(ctx, "POST", v.endpoint("google", model, "countTokens"), bytes.NewReader(data))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		_, err = v.Auth.Do(req)
		return err
	}
	return core.Usage(l10n.T("Invalid summary model name: "+model, "要約のモデル名が不正です: "+model))
}

// Bedrock calls Claude (Messages API) and other models (Chat Completions) on Amazon Bedrock.
type Bedrock struct {
	Session        *awsc.Session
	EndpointRegion string
	Routing        string
	Retry          cloud.Retry
}

// NewBedrock uses the Region of routing when it is a Region name, otherwise awsRegion.
func NewBedrock(s *awsc.Session, awsRegion, routing string) *Bedrock {
	ep := awsRegion
	if config.IsAWSRegion(routing) {
		ep = routing
	}
	return &Bedrock{Session: s, EndpointRegion: ep, Routing: routing, Retry: cloud.DefaultRetry}
}

func (b *Bedrock) ProviderName() string { return "bedrock" }
func (b *Bedrock) Region() string       { return b.Routing }

func (b *Bedrock) post(ctx context.Context, path string, body []byte, stream bool, newParser func() parser, label string) (Response, error) {
	url := "https://bedrock-runtime." + b.EndpointRegion + ".amazonaws.com" + path
	h := map[string]string{"Content-Type": "application/json", "anthropic-version": AnthropicVersion}
	if stream {
		h["Accept"] = "text/event-stream"
	}
	return cloud.Do(ctx, b.Retry, label, func() (Response, error) {
		p := newParser()
		var onLine func(string) error
		if stream {
			onLine = p.Feed
		}
		if _, err := b.Session.SignedDo(ctx, "POST", url, "bedrock", b.EndpointRegion, body, h, onLine); err != nil {
			return Response{}, err
		}
		if !stream {
			return Response{}, nil
		}
		return p.Finish()
	})
}

func (b *Bedrock) Generate(ctx context.Context, r Request, model string) (Response, error) {
	id := config.BedrockModelID(model, b.Routing)
	label := l10n.T("Summary ("+id+")", "要約（"+id+"）")
	switch config.FamilyOf(model) {
	case config.FamilyClaude:
		body := messagesBody(r)
		body["model"] = id
		data, _ := json.Marshal(body)
		return b.post(ctx, "/anthropic/v1/messages", data, true, func() parser { return NewClaudeStream(model) }, label)
	case config.FamilyBedrockChat:
		data, _ := json.Marshal(map[string]any{
			"model": id, "max_tokens": r.MaxTokens, "stream": true, "stream_options": map[string]any{"include_usage": true},
			"reasoning_effort": r.Effort,
			"messages":         []any{map[string]any{"role": "system", "content": r.System}, map[string]any{"role": "user", "content": r.User}},
		})
		return b.post(ctx, "/openai/v1/chat/completions", data, true, func() parser { return NewChatStream(id) }, label)
	}
	return Response{}, core.Usage(l10n.T("This model cannot be used on Bedrock: "+model+" (use a model starting with claude-, or a Bedrock model ID such as moonshotai.kimi-k3.1)",
		"Bedrock では使えないモデルです: "+model+"（claude- で始まるモデル、または moonshotai.kimi-k3.1 のような Bedrock のモデル ID）"))
}

// IsModelIdentifierError reports an invalid model ID or inference profile.
func IsModelIdentifierError(e *cloud.APIError) bool {
	m := strings.ToLower(e.Message)
	return strings.Contains(m, "model identifier") || strings.Contains(m, "model id") || strings.Contains(m, "inference profile")
}

func (b *Bedrock) CheckAccess(ctx context.Context, model, effort string) error {
	id := config.BedrockModelID(model, b.Routing)
	path := "/anthropic/v1/messages"
	if config.FamilyOf(model) == config.FamilyBedrockChat {
		path = "/openai/v1/chat/completions"
	}
	data, _ := json.Marshal(map[string]any{"model": id, "max_tokens": 0, "messages": []any{map[string]any{"role": "user", "content": "ping"}}})
	_, err := b.post(ctx, path, data, false, func() parser { return NewChatStream(id) }, "check")
	if e, ok := cloud.AsAPIError(err); ok && e.Status == 400 && !IsModelIdentifierError(e) {
		return nil
	}
	return err
}

// Local calls an OpenAI-compatible server (Ollama, LM Studio, llama.cpp, ...).
type Local struct {
	BaseURL string
	client  *http.Client
}

// NewLocal creates the client.
func NewLocal(baseURL string) *Local {
	return &Local{BaseURL: strings.TrimRight(baseURL, "/"), client: cloud.HTTPClient()}
}

func (l *Local) ProviderName() string { return "local" }
func (l *Local) Region() string       { return l.BaseURL }

// NoModelError is returned when summary.model is empty with provider = local.
func NoModelError() error {
	return core.Usage(l10n.T(`summary.model is not set for provider = "local"`, `provider = "local" の summary.model が設定されていません`),
		l10n.T(`Set the model name on the local server, e.g. model = "qwen3:30b" in [profiles.<name>.summary]`, `[profiles.<name>.summary] に、手元のサーバーのモデル名を model = "qwen3:30b" のように書いてください`))
}

func (l *Local) connErr(err error) error {
	return core.Service(l10n.T("Cannot connect to the local LLM server ("+l.BaseURL+"): "+err.Error(), "手元の LLM サーバー（"+l.BaseURL+"）につながりません: "+err.Error()),
		l10n.T("Start the server (e.g. `ollama serve`, or the server in LM Studio) and check summary.base_url", "サーバー（`ollama serve` や LM Studio のサーバーなど）を起動し、summary.base_url を確認してください"))
}

func (l *Local) Generate(ctx context.Context, r Request, model string) (Response, error) {
	if model == "" {
		return Response{}, NoModelError()
	}
	data, _ := json.Marshal(map[string]any{
		"model": model, "max_tokens": r.MaxTokens, "stream": true, "stream_options": map[string]any{"include_usage": true},
		"messages": []any{map[string]any{"role": "system", "content": r.System}, map[string]any{"role": "user", "content": r.User}},
	})
	return cloud.Do(ctx, cloud.Retry{Attempts: 2, Initial: 2e9, Max: 2e9}, l10n.T("Summary ("+model+")", "要約（"+model+"）"), func() (Response, error) {
		req, err := http.NewRequestWithContext(ctx, "POST", l.BaseURL+"/chat/completions", bytes.NewReader(data))
		if err != nil {
			return Response{}, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")
		p := NewChatStream(model)
		status, head, err := cloud.StreamLines(l.client, req, p.Feed)
		if err != nil {
			if ae := (*cloud.APIError)(nil); errors.As(err, &ae) {
				return Response{}, err
			}
			return Response{}, l.connErr(err)
		}
		if status != 200 {
			e := cloud.ErrorFrom(status, head)
			if e.Transient() {
				return Response{}, e
			}
			ce := core.Service(l10n.T(fmt.Sprintf("The local LLM server returned an error (HTTP %d, %s): %s", status, l.BaseURL, e.Message),
				fmt.Sprintf("手元の LLM サーバーがエラーを返しました（HTTP %d、%s）: %s", status, l.BaseURL, e.Message)))
			if status == 404 {
				ce.Hint = l10n.T("Check that the model "+model+" is on the server (for Ollama, `ollama pull "+model+"`) and that summary.base_url ends with /v1",
					"サーバーにモデル "+model+" があるか（Ollama なら `ollama pull "+model+"`）と、summary.base_url が /v1 で終わっているかを確認してください")
			}
			return Response{}, ce
		}
		return p.Finish()
	})
}

// Models lists the model IDs on the server.
func (l *Local) Models(ctx context.Context) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", l.BaseURL+"/models", nil)
	if err != nil {
		return nil, err
	}
	r, err := cloud.Send(l.client, req)
	if err != nil {
		return nil, l.connErr(err)
	}
	if r.Status != 200 {
		return nil, cloud.ErrorFrom(r.Status, r.Body)
	}
	var obj struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(r.Body, &obj)
	var ids []string
	for _, d := range obj.Data {
		ids = append(ids, d.ID)
	}
	return ids, nil
}

func (l *Local) CheckAccess(ctx context.Context, model, effort string) error {
	if model == "" {
		return NoModelError()
	}
	ids, err := l.Models(ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if id == model {
			return nil
		}
	}
	if len(ids) == 0 {
		return nil
	}
	if len(ids) > 10 {
		ids = ids[:10]
	}
	return core.Usage(l10n.T("The local server does not have the model "+model+" (available: "+strings.Join(ids, ", ")+")", "手元のサーバーにモデル "+model+" がありません（あるもの: "+strings.Join(ids, ", ")+"）"),
		l10n.T("For Ollama, run `ollama pull "+model+"`", "Ollama なら `ollama pull "+model+"` で入れてください"))
}

// NewClient creates the client for the profile.
func NewClient(ctx context.Context, p config.Profile) (Client, error) {
	switch p.SummaryProvider() {
	case "google":
		project := p.SummaryProjectID()
		if project == "" {
			return nil, core.Usage(l10n.T("The Google Cloud project for summaries is not set", "要約に使う Google Cloud プロジェクトが設定されていません"),
				l10n.T("Set project_id in [profiles."+p.Name+".google] or [profiles."+p.Name+".summary]", "[profiles."+p.Name+".google] の project_id、または [profiles."+p.Name+".summary] の project_id を設定してください"))
		}
		auth, err := google.LoadADC(ctx, project)
		if err != nil {
			return nil, err
		}
		return &Vertex{ProjectID: project, Location: p.Summary.Region, Auth: auth, Retry: cloud.DefaultRetry}, nil
	case "aws":
		s, err := awsc.Load(ctx, p.AWS.Profile, p.AWS.Region)
		if err != nil {
			return nil, err
		}
		region := s.Region()
		if config.IsAWSRegion(p.Summary.Region) {
			region = p.Summary.Region
		}
		if region == "" {
			return nil, core.Usage(l10n.T("The AWS region for Bedrock is not set", "Bedrock を呼び出す AWS のリージョンが設定されていません"),
				l10n.T("Set region in [profiles."+p.Name+".aws], AWS_REGION, or region in the AWS profile", "[profiles."+p.Name+".aws] の region、AWS_REGION、AWS のプロファイルの region のいずれかを設定してください"))
		}
		return NewBedrock(s, region, p.Summary.Region), nil
	case "local":
		return NewLocal(p.Summary.BaseURL), nil
	case "none":
		return nil, core.Usage(l10n.T("Summary provider is none, so no summary", "要約のプロバイダが none のため、要約は行いません"))
	}
	return nil, core.Usage(l10n.T("Unsupported summary provider: "+p.SummaryProvider()+" (google / aws / local / none)", "未対応の要約プロバイダです: "+p.SummaryProvider()+"（google / aws / local / none）"))
}
