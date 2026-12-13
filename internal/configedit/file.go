// Package configedit edits config.toml for `cappy config edit` and shows it for `cappy config show`.
//
// The file is rewritten line by line: only the keys that changed are replaced, added or removed,
// and the other settings, profiles and comments are kept as they are.
package configedit

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// File is the config file as lines.
type File struct {
	Lines []string
}

// NewFile splits the text into lines.
func NewFile(text string) *File {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return &File{Lines: lines}
}

// Text joins the lines (trailing blank lines are dropped, one newline at the end).
func (f *File) Text() string {
	out := f.Lines
	for len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == "" {
		out = out[:len(out)-1]
	}
	return strings.Join(out, "\n") + "\n"
}

type section struct {
	path   []string
	header int // line of the [header]
	end    int // line of the next header (or len(lines))
}

func (f *File) sections() []section {
	var out []section
	for i, line := range f.Lines {
		p, ok := HeaderPath(line)
		if !ok {
			continue
		}
		if len(out) > 0 {
			out[len(out)-1].end = i
		}
		out = append(out, section{path: p, header: i, end: len(f.Lines)})
	}
	return out
}

func samePath(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Set sets key in the [section] to value (a TOML value as written, such as "\"x\"" or "true").
// An empty value removes the key. A missing section is created after the last section of the same
// profile (profiles.<name>), or at the end of the file.
func (f *File) Set(sec []string, key, value string) {
	secs := f.sections()
	for _, s := range secs {
		if !samePath(s.path, sec) {
			continue
		}
		for i := s.header + 1; i < s.end; i++ {
			if KeyName(f.Lines[i]) != key {
				continue
			}
			if value == "" {
				f.Lines = append(f.Lines[:i], f.Lines[i+1:]...)
				f.removeIfEmpty(sec)
			} else {
				f.Lines[i] = leadingSpace(f.Lines[i]) + QuoteKey(key) + " = " + value + trailingComment(f.Lines[i])
			}
			return
		}
		if value == "" {
			return
		}
		// After the last key of the section (or right after the header).
		at := s.header
		for i := s.header + 1; i < s.end; i++ {
			if KeyName(f.Lines[i]) != "" {
				at = i
			}
		}
		f.insert(at+1, QuoteKey(key)+" = "+value)
		return
	}
	if value == "" {
		return
	}
	parts := make([]string, len(sec))
	for i, p := range sec {
		parts[i] = QuoteKey(p)
	}
	block := []string{"[" + strings.Join(parts, ".") + "]", QuoteKey(key) + " = " + value}
	if len(sec) >= 2 {
		last := -1
		for i, s := range secs {
			if len(s.path) >= 2 && samePath(s.path[:2], sec[:2]) {
				last = i
			}
		}
		if last >= 0 {
			s := secs[last]
			end := s.end
			// Comments and blank lines at the end of a section usually describe the next one.
			for end > s.header+1 && isBlankOrComment(f.Lines[end-1]) {
				end--
			}
			f.insert(end, append([]string{""}, block...)...)
			return
		}
	}
	for len(f.Lines) > 0 && strings.TrimSpace(f.Lines[len(f.Lines)-1]) == "" {
		f.Lines = f.Lines[:len(f.Lines)-1]
	}
	if len(f.Lines) > 0 {
		f.Lines = append(f.Lines, "")
	}
	f.Lines = append(f.Lines, block...)
}

func (f *File) insert(at int, lines ...string) {
	out := make([]string, 0, len(f.Lines)+len(lines))
	out = append(out, f.Lines[:at]...)
	out = append(out, lines...)
	f.Lines = append(out, f.Lines[at:]...)
}

// removeIfEmpty removes a section that has no keys left. Comments right before the next header are kept
// (they usually describe the next section).
func (f *File) removeIfEmpty(sec []string) {
	for _, s := range f.sections() {
		if !samePath(s.path, sec) {
			continue
		}
		for i := s.header + 1; i < s.end; i++ {
			if !isBlankOrComment(f.Lines[i]) {
				return
			}
		}
		keepFrom := s.end
		for keepFrom > s.header+1 && strings.TrimSpace(f.Lines[keepFrom-1]) != "" {
			keepFrom--
		}
		if keepFrom < s.end && keepFrom == s.header+1 {
			// A comment right under the header: it is about the removed keys.
			keepFrom = s.end
		}
		f.Lines = append(f.Lines[:s.header], f.Lines[keepFrom:]...)
		// Two blank lines where the section was become one.
		if at := s.header; at > 0 && at < len(f.Lines) && strings.TrimSpace(f.Lines[at-1]) == "" && strings.TrimSpace(f.Lines[at]) == "" {
			f.Lines = append(f.Lines[:at], f.Lines[at+1:]...)
		} else if at == len(f.Lines) && at > 0 && strings.TrimSpace(f.Lines[at-1]) == "" {
			f.Lines = f.Lines[:at-1]
		}
		return
	}
}

// RemoveProfile removes [profiles.<name>] and [profiles.<name>.*]. Comments and blank lines at the end of a
// removed section are kept when the next section is kept (they usually describe it).
func RemoveProfile(name, text string) string {
	var kept, pending []string
	skipping := false
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if p, ok := HeaderPath(line); ok {
			ours := len(p) >= 2 && p[0] == "profiles" && p[1] == name
			if skipping && !ours {
				kept = append(kept, pending...)
			}
			pending = nil
			skipping = ours
		} else if skipping {
			if isBlankOrComment(line) {
				pending = append(pending, line)
			} else {
				pending = nil
			}
			continue
		}
		if !skipping {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}

// HeaderPath returns the keys of a [a.b] (or [[a.b]]) header line. Quoted keys ("a.b") are kept whole.
func HeaderPath(line string) ([]string, bool) {
	s := strings.TrimSpace(line)
	open := 1
	if strings.HasPrefix(s, "[[") {
		open = 2
	} else if !strings.HasPrefix(s, "[") {
		return nil, false
	}
	var out []string
	var cur strings.Builder
	quoted := false
	i := open
	for i < len(s) {
		c := s[i]
		switch c {
		case '"', '\'':
			end := strings.IndexByte(s[i+1:], c)
			if end < 0 {
				return nil, false
			}
			raw := s[i+1 : i+1+end]
			if c == '"' {
				raw = strings.ReplaceAll(strings.ReplaceAll(raw, `\"`, `"`), `\\`, `\`)
			}
			cur.WriteString(raw)
			quoted = true
			i += end + 2
			continue
		case '.':
			out = append(out, strings.TrimSpace(cur.String()))
			cur.Reset()
			quoted = false
		case ']':
			if strings.TrimSpace(cur.String()) == "" && !quoted {
				return nil, false
			}
			out = append(out, strings.TrimSpace(cur.String()))
			rest := s[i:]
			if !strings.HasPrefix(rest, strings.Repeat("]", open)) {
				return nil, false
			}
			rest = strings.TrimSpace(rest[open:])
			if rest != "" && !strings.HasPrefix(rest, "#") {
				return nil, false
			}
			return out, true
		default:
			cur.WriteByte(c)
		}
		i++
	}
	return nil, false
}

func isBlankOrComment(line string) bool {
	t := strings.TrimSpace(line)
	return t == "" || strings.HasPrefix(t, "#")
}

// KeyName is the key of a "key = value" line ("" for other lines and dotted keys).
func KeyName(line string) string {
	t := strings.TrimSpace(line)
	if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "[") {
		return ""
	}
	eq := strings.IndexByte(t, '=')
	if eq < 0 {
		return ""
	}
	raw := strings.TrimSpace(t[:eq])
	if len(raw) >= 2 && (raw[0] == '"' || raw[0] == '\'') && raw[len(raw)-1] == raw[0] {
		return raw[1 : len(raw)-1]
	}
	if raw == "" || strings.Contains(raw, ".") {
		return ""
	}
	return raw
}

func leadingSpace(line string) string {
	return line[:len(line)-len(strings.TrimLeft(line, " \t"))]
}

// trailingComment is the comment after the value ("  # ..."); # inside strings is not a comment.
func trailingComment(line string) string {
	eq := strings.IndexByte(line, '=')
	if eq < 0 {
		return ""
	}
	var quote rune
	escaped := false
	for i, c := range line[eq+1:] {
		pos := eq + 1 + i
		switch {
		case quote != 0:
			if escaped {
				escaped = false
			} else if c == '\\' && quote == '"' {
				escaped = true
			} else if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '#':
			start := pos
			for start > eq+1 && (line[start-1] == ' ' || line[start-1] == '\t') {
				start--
			}
			return line[start:]
		}
	}
	return ""
}

var bareKey = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// QuoteKey quotes a key that is not a bare key.
func QuoteKey(k string) string {
	if bareKey.MatchString(k) {
		return k
	}
	return Quote(k)
}

// Quote writes a TOML basic string.
func Quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '\\':
			b.WriteString(`\\`)
		case r == '"':
			b.WriteString(`\"`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\t':
			b.WriteString(`\t`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\u%04X`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// Render writes a value decoded from TOML.
func Render(v any) string {
	switch x := v.(type) {
	case string:
		return Quote(x)
	case bool:
		if x {
			return "true"
		}
		return "false"
	case int64:
		return fmt.Sprint(x)
	case float64:
		return fmt.Sprint(x)
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = Render(e)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	return fmt.Sprint(v)
}

// Lookup reads the value at section + key from the decoded document (nil when missing).
func Lookup(doc map[string]any, sec []string, key string) any {
	t := doc
	for _, p := range sec {
		next, ok := t[p].(map[string]any)
		if !ok {
			return nil
		}
		t = next
	}
	return t[key]
}

// Decode decodes the text.
func Decode(text string) (map[string]any, error) {
	var doc map[string]any
	if _, err := toml.Decode(text, &doc); err != nil {
		return nil, err
	}
	return doc, nil
}

// NewFileHeader is the comment at the top of a new config file.
func NewFileHeader(now time.Time) string {
	return "# wincappy config (created by `cappy config edit` on " + now.Format("2006-01-02") + ")\n" +
		"# All settings are described in config.example.toml: https://github.com/yteraoka/wincappy\n" +
		"# Do not write credentials here (Google uses Application Default Credentials, AWS uses ~/.aws profiles,\n" +
		"# Azure uses AZURE_SPEECH_KEY, the Windows Credential Manager or the Azure CLI)\n\n"
}
