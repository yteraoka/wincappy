package summary

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/yteraoka/wincappy/internal/l10n"
	"github.com/yteraoka/wincappy/internal/session"
	tr "github.com/yteraoka/wincappy/internal/transcript"
)

type fakeClient struct {
	replies []Response
	calls   []string
}

func (f *fakeClient) ProviderName() string { return "vertex" }
func (f *fakeClient) Region() string       { return "global" }
func (f *fakeClient) Generate(_ context.Context, r Request, model string) (Response, error) {
	f.calls = append(f.calls, model)
	resp := f.replies[0]
	f.replies = f.replies[1:]
	if resp.Model == "" {
		resp.Model = model
	}
	return resp, nil
}
func (f *fakeClient) CheckAccess(context.Context, string, string) error { return nil }

func newSession(t *testing.T) *session.Store {
	t.Helper()
	l10n.SetCurrent(l10n.EN)
	dir := t.TempDir()
	meta := session.NewMetadata("sid", session.Ptr("weekly"))
	meta.StartedAt = session.Ptr("2026-11-11T01:00:00Z")
	s := session.NewStore(dir, meta)
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	segs := []tr.Segment{
		{Track: tr.Mic, StartMs: 0, EndMs: 1000, Text: "Tanaka, what do you think?"},
		{Track: tr.Remote, Speaker: tr.Str("spk_0"), StartMs: 1000, EndMs: 3000, Text: "This is Tanaka. I agree."},
		{Track: tr.Remote, Speaker: tr.Str("spk_1"), StartMs: 3000, EndMs: 5000, Text: "Me too."},
	}
	doc := tr.NewDocument("sid", session.Ptr("weekly"), meta.StartedAt, "gemini", nil, "en-US", false, nil, segs)
	if _, err := tr.Write(doc, []tr.Format{tr.JSON, tr.MD}, dir, "transcript"); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSummarizerRefusalFallbackAndUpToDate(t *testing.T) {
	s := newSession(t)
	c := &fakeClient{replies: []Response{{StopReason: "refusal"}, {Text: "## Overview\nok", StopReason: "end_turn"}}}
	sm := &Summarizer{Store: s, Client: c, Opts: Options{Model: "claude-a", FallbackModel: "claude-b", Language: "en-US", Template: Builtin}}
	out, err := sm.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(c.calls, ",") != "claude-a,claude-b" {
		t.Fatal(c.calls)
	}
	data, _ := os.ReadFile(out.Path)
	md := string(data)
	if !strings.Contains(md, "# weekly summary") || !strings.Contains(md, "claude-b (Vertex AI)") || !strings.Contains(md, "refused") || !strings.Contains(md, "## Overview") {
		t.Fatal(md)
	}
	if st := s.Meta().Summary; st.State != session.JobDone || st.Model != "claude-b" {
		t.Fatalf("%+v", st)
	}
	out, err = sm.Run(context.Background())
	if err != nil || !out.UpToDate {
		t.Fatal(out, err)
	}
}

func TestSpeakers(t *testing.T) {
	s := newSession(t)
	c := &fakeClient{replies: []Response{{Text: "```json\n{\"speakers\": [{\"label\": \"Remote 1\", \"name\": \"Tanaka-san\", \"confidence\": \"high\", \"evidence\": \"self intro\"}," +
		"{\"label\": \"Remote 2\", \"name\": \"Tanaka\", \"confidence\": \"low\"}, {\"label\": \"Me\", \"name\": null}]}\n```"}}}
	out, err := InferSpeakers(context.Background(), s, c, SpeakerOptions{Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Guesses) != 3 {
		t.Fatalf("%+v", out.Guesses)
	}
	names, err := ApplyNames(s, "Sato")
	if err != nil {
		t.Fatal(err)
	}
	if names["remote:spk_0"] != "Tanaka-san" || names["mic"] != "Sato" || len(names) != 2 {
		t.Fatalf("%v", names)
	}
	if err := SetManual(s, []Assignment{{Label: "Remote 2", Name: session.Ptr("Suzuki")}, {Label: "Tanaka-san", Name: session.Ptr("Taro")}}); err != nil {
		t.Fatal(err)
	}
	names, _ = ApplyNames(s, "Sato")
	if names["remote:spk_1"] != "Suzuki" || names["remote:spk_0"] != "Taro" {
		t.Fatalf("%v", names)
	}
	md, _ := os.ReadFile(s.Path("transcript.md"))
	if !strings.Contains(string(md), "Suzuki") {
		t.Fatal(string(md))
	}
	if err := SetManual(s, []Assignment{{Label: "Nobody", Name: session.Ptr("x")}}); err == nil {
		t.Fatal("expected an error")
	}
	// inferred again only with --force
	out, err = InferSpeakers(context.Background(), s, c, SpeakerOptions{Model: "m"})
	if err != nil || !out.UpToDate {
		t.Fatal(out, err)
	}
}

func TestParseSpeakersDuplicates(t *testing.T) {
	sp := []tr.Speaker{{Key: "a", Label: "Remote 1"}, {Key: "b", Label: "Remote 2"}}
	g, err := ParseSpeakers(`{"speakers":[{"label":"Remote 1","name":"X","confidence":"low"},{"label":"Remote 2","name":"x","confidence":"high"}]}`, sp)
	if err != nil {
		t.Fatal(err)
	}
	if g[0].Name != nil || g[1].Name == nil || *g[1].Name != "x" {
		t.Fatalf("%+v", g)
	}
	if _, err := ParseSpeakers("no json", sp); err == nil {
		t.Fatal("expected an error")
	}
}
