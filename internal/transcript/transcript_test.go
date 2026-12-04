package transcript

import (
	"strings"
	"testing"

	"github.com/yteraoka/wincappy/internal/l10n"
)

func seg(track TrackID, sp string, start int64, text string) Segment {
	return Segment{Track: track, Speaker: Str(sp), StartMs: start, EndMs: start + 1000, Text: text}
}

func TestNamingAndMarkdown(t *testing.T) {
	segs := Merge([][]Segment{
		{seg(Mic, "", 0, "こんにちは")},
		{seg(Remote, "A", 500, "はい"), seg(Remote, "B", 2000, "どうも"), seg(Remote, "A", 3000, "  ")},
	})
	if len(segs) != 3 {
		t.Fatal(len(segs))
	}
	name := "会議"
	doc := NewDocument("id", &name, nil, "gemini", nil, "ja-JP", false, nil, segs)
	doc.SpeakerNames = map[string]string{"remote:A": "田中"}
	md := Markdown(doc, nil)
	for _, want := range []string{"# 会議", "**[00:00:00] 自分**: こんにちは", "田中（相手 1）", "**[00:00:02] 相手 2**: どうも"} {
		if !strings.Contains(md, want) {
			t.Errorf("missing %q in\n%s", want, md)
		}
	}
	n := NewNaming(segs, l10n.EN, nil)
	sp := n.Speakers(segs)
	if len(sp) != 3 || sp[1].Key != "remote:A" || sp[2].Label != "Remote 2" {
		t.Fatalf("%+v", sp)
	}
	srt := SRTText(doc)
	if !strings.HasPrefix(srt, "1\n00:00:00,000 --> 00:00:01,000\n自分: こんにちは") {
		t.Fatal(srt)
	}
}

func TestGroups(t *testing.T) {
	var words []TimedWord
	for i := 0; i < 10; i++ {
		words = append(words, TimedWord{StartMs: int64(i) * 1000, EndMs: int64(i)*1000 + 900, Text: "w"})
	}
	words[6].Text = "end."
	g := Groups(words)
	if len(g) != 2 || g[0] != [2]int{0, 7} {
		t.Fatal(g)
	}
}

func TestParseFormats(t *testing.T) {
	f, err := ParseFormats("md, markdown,srt")
	if err != nil || len(f) != 2 {
		t.Fatal(f, err)
	}
	if _, err := ParseFormats("pdf"); err == nil {
		t.Fatal("pdf")
	}
}
