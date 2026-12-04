package summary

import "testing"

func feed(t *testing.T, s interface {
	Feed(string) error
	Finish() (Response, error)
}, lines ...string) Response {
	t.Helper()
	for _, l := range lines {
		if err := s.Feed(l); err != nil {
			t.Fatal(err)
		}
	}
	r, err := s.Finish()
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestClaudeStream(t *testing.T) {
	r := feed(t, NewClaudeStream("claude-x"),
		`event: message_start`,
		`data: {"type":"message_start","message":{"model":"claude-x-1","usage":{"input_tokens":10,"output_tokens":1}}}`,
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"hmm"}}`,
		`data: {"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
		`data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Hello "}}`,
		`data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"world"}}`,
		`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}`,
		`data: {"type":"message_stop"}`)
	if r.Text != "Hello world" || r.StopReason != "end_turn" || r.Model != "claude-x-1" {
		t.Fatalf("%+v", r)
	}
}

func TestGeminiStream(t *testing.T) {
	r := feed(t, NewGeminiStream("gemini-x"),
		`data: {"candidates":[{"content":{"parts":[{"text":"thinking","thought":true},{"text":"Hi"}]}}]}`,
		`data: {"candidates":[{"content":{"parts":[{"text":" there"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":2}}`)
	if r.Text != "Hi there" || r.StopReason != "end_turn" {
		t.Fatalf("%+v", r)
	}
}

func TestChatStream(t *testing.T) {
	r := feed(t, NewChatStream("kimi"),
		`data: {"choices":[{"delta":{"content":"A"}}]}`,
		`data: {"choices":[{"delta":{"content":"B"},"finish_reason":"length"}]}`,
		`data: [DONE]`)
	if r.Text != "AB" || r.StopReason != "max_tokens" {
		t.Fatalf("%+v", r)
	}
}
