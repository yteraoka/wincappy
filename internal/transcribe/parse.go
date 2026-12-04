package transcribe

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode"

	tr "github.com/yteraoka/wincappy/internal/transcript"
)

// field returns obj[camel] or obj[snake_case].
func field(obj map[string]any, camel string) any {
	if v, ok := obj[camel]; ok {
		return v
	}
	var b strings.Builder
	for _, r := range camel {
		if unicode.IsUpper(r) {
			b.WriteByte('_')
			b.WriteRune(unicode.ToLower(r))
		} else {
			b.WriteRune(r)
		}
	}
	return obj[b.String()]
}

// durationMs parses "1.500s", {"seconds": "1", "nanos": 500000000} or a number of seconds.
func durationMs(v any) (int64, bool) {
	switch x := v.(type) {
	case string:
		f, err := strconv.ParseFloat(strings.TrimSuffix(x, "s"), 64)
		if err != nil {
			return 0, false
		}
		return int64(math.Round(f * 1000)), true
	case map[string]any:
		var secs float64
		switch s := x["seconds"].(type) {
		case string:
			secs, _ = strconv.ParseFloat(s, 64)
		case float64:
			secs = s
		}
		nanos, _ := x["nanos"].(float64)
		return int64(math.Round(secs*1000 + nanos/1e6)), true
	case float64:
		return int64(math.Round(x * 1000)), true
	}
	return 0, false
}

func number(v any) (int64, bool) {
	switch x := v.(type) {
	case float64:
		return int64(x), true
	case string:
		n, err := strconv.ParseInt(x, 10, 64)
		return n, err == nil
	}
	return 0, false
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case string:
		f, err := strconv.ParseFloat(x, 64)
		return f, err == nil
	}
	return 0, false
}

func label(v any) string {
	switch x := v.(type) {
	case float64:
		return strconv.FormatInt(int64(x), 10)
	case string:
		return x
	}
	return ""
}

type word struct {
	text       string
	start, end int64
	timed      bool
	speaker    string
	conf       float64
	hasConf    bool
}

func timedWords(ws []word) []tr.TimedWord {
	out := make([]tr.TimedWord, len(ws))
	for i, w := range ws {
		out[i] = tr.TimedWord{StartMs: w.start, EndMs: w.end, Text: w.text}
	}
	return out
}

// splitWords splits words into segments at length, sentence ends and pauses.
func splitWords(ws []word, track tr.TrackID, speaker string, offset int64, sep string, conf *float64) []tr.Segment {
	var out []tr.Segment
	for _, g := range tr.Groups(timedWords(ws)) {
		group := ws[g[0]:g[1]]
		parts := make([]string, len(group))
		var sum float64
		n := 0
		for i, w := range group {
			parts[i] = w.text
			if w.hasConf {
				sum += w.conf
				n++
			}
		}
		text := strings.TrimSpace(strings.Join(parts, sep))
		if text == "" {
			continue
		}
		c := conf
		if n > 0 {
			avg := sum / float64(n)
			c = &avg
		}
		out = append(out, tr.Segment{Track: track, Speaker: tr.Str(speaker), StartMs: offset + group[0].start,
			EndMs: offset + group[len(group)-1].end, Text: text, Confidence: c})
	}
	return out
}

// spreadUntimed places utterances without times in the chunk by the share of characters.
func spreadUntimed(untimed [][2]string, track tr.TrackID, offset, chunkMs int64) []tr.Segment {
	total := 0
	for _, u := range untimed {
		total += len([]rune(u[0]))
	}
	total = max(1, total)
	var out []tr.Segment
	var cursor int64
	for _, u := range untimed {
		l := int64(float64(chunkMs) * float64(len([]rune(u[0]))) / float64(total))
		out = append(out, tr.Segment{Track: track, Speaker: tr.Str(u[1]), StartMs: offset + cursor, EndMs: offset + cursor + l, Text: u[0]})
		cursor += l
	}
	return out
}

func sortSegments(s []tr.Segment) []tr.Segment {
	sort.SliceStable(s, func(i, j int) bool { return s[i].StartMs < s[j].StartMs })
	if s == nil {
		return []tr.Segment{}
	}
	return s
}
