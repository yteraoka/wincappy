package configedit

import (
	"strings"
	"unicode/utf8"

	"github.com/yteraoka/wincappy/internal/core"
)

// Style is how a part of a line is drawn.
type Style int

const (
	StyleNormal Style = iota
	StyleTitle
	StyleDim
	StyleHeading
	StyleSelected
	// StyleBox is the frame and the options of a menu box.
	StyleBox
)

// Segment is a part of a line in one style.
type Segment struct {
	Text  string
	Style Style
}

// Line is one line of the screen (already fitted to the width).
type Line struct {
	Segments []Segment
}

func newLine(text string, style Style) Line { return Line{Segments: []Segment{{text, style}}} }

// Text is the line without styles.
func (l Line) Text() string {
	var b strings.Builder
	for _, s := range l.Segments {
		b.WriteString(s.Text)
	}
	return b.String()
}

// Width is the number of terminal columns.
func Width(s string) int { return core.DisplayWidth(s) }

// Fit cuts s to w columns (ending with … when cut) and pads it with spaces.
func Fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if Width(s) <= w {
		return s + strings.Repeat(" ", w-Width(s))
	}
	out := Cut(s, 0, w-1)
	out = strings.TrimRight(out, " ")
	return out + "…" + strings.Repeat(" ", max(0, w-1-Width(out)))
}

// Cut returns the columns [from, to) of s. A wide character that crosses an edge becomes a space.
func Cut(s string, from, to int) string {
	var b strings.Builder
	col := 0
	for _, r := range s {
		rw := Width(string(r))
		switch {
		case col >= to:
		case col >= from && col+rw <= to:
			b.WriteRune(r)
		case col < from && col+rw > from:
			b.WriteString(strings.Repeat(" ", min(col+rw, to)-from))
		case col >= from && col+rw > to:
			b.WriteString(strings.Repeat(" ", to-col))
		}
		col += rw
	}
	if col < to && col >= from {
		b.WriteString(strings.Repeat(" ", to-col))
	} else if col < from {
		b.WriteString(strings.Repeat(" ", to-from))
	}
	return b.String()
}

// Wrap breaks s into lines of at most w columns.
func Wrap(s string, w int) []string {
	if w < 4 {
		w = 4
	}
	var out []string
	for _, para := range strings.Split(s, "\n") {
		line := ""
		for _, r := range para {
			if Width(line)+Width(string(r)) > w {
				// Break at the last space when there is one.
				if i := strings.LastIndexByte(line, ' '); i > 0 && r != ' ' {
					out = append(out, line[:i])
					line = line[i+1:]
				} else {
					out = append(out, line)
					line = ""
				}
			}
			line += string(r)
		}
		out = append(out, line)
	}
	return out
}

// overlayMenu draws a box with options below the row belowRow (above it when there is no room).
func overlayMenu(lines []Line, options []string, current, selected, belowRow, textColumn int, title string, width, height int) {
	if len(options) == 0 {
		return
	}
	inner := Width(title)
	for _, o := range options {
		inner = max(inner, Width(o)+2)
	}
	inner = min(inner+2, max(10, width-4))
	boxW := inner + 2
	left := max(0, min(textColumn-2, width-boxW))
	// Room for the options: the box goes below the row, or above it when it does not fit.
	below := height - 3 - (belowRow + 1) - 2
	above := belowRow - 2 - 2
	visible := len(options)
	top := belowRow + 1
	if visible > below && above > below {
		visible = min(visible, max(1, above))
		top = belowRow - visible - 2
	} else {
		visible = min(visible, max(1, below))
	}
	if top < 0 {
		top = 0
	}
	first := 0
	if selected >= visible {
		first = selected - visible + 1
	}
	if first > 0 && len(options) > visible {
		first = min(first, len(options)-visible)
	}
	put := func(row int, segs []Segment) {
		if row < 0 || row >= len(lines) {
			return
		}
		base := lines[row].Text()
		style := StyleNormal
		if len(lines[row].Segments) > 0 {
			style = lines[row].Segments[0].Style
		}
		out := []Segment{{Cut(base, 0, left), style}}
		out = append(out, segs...)
		out = append(out, Segment{Cut(base, left+boxW, width), style})
		lines[row] = Line{Segments: out}
	}
	t := " " + title + " "
	if Width(t) > inner {
		t = Fit(t, inner)
	}
	put(top, []Segment{{"┌" + t + strings.Repeat("─", inner-Width(t)) + "┐", StyleBox}})
	for i := 0; i < visible; i++ {
		idx := first + i
		mark := "  "
		if idx == current {
			mark = "✓ "
		}
		text := Fit(mark+options[idx], inner)
		if i == 0 && first > 0 {
			text = Fit(mark+options[idx], inner-1) + "↑"
		} else if i == visible-1 && idx < len(options)-1 {
			text = Fit(mark+options[idx], inner-1) + "↓"
		}
		style := StyleBox
		if idx == selected {
			style = StyleSelected
		}
		put(top+1+i, []Segment{{"│", StyleBox}, {text, style}, {"│", StyleBox}})
	}
	put(top+1+visible, []Segment{{"└" + strings.Repeat("─", inner) + "┘", StyleBox}})
}

// InputKind is a key.
type InputKind int

const (
	InChar InputKind = iota
	InUp
	InDown
	InLeft
	InRight
	InEnter
	InEscape
	InTab
	InBackTab
	InHome
	InEnd
	InPageUp
	InPageDown
	InBackspace
	InClearLine
	InInterrupt
)

// Input is one key press.
type Input struct {
	Kind InputKind
	Rune rune
}

// Char is a typed character.
func Char(r rune) Input { return Input{Kind: InChar, Rune: r} }

func (in Input) is(runes ...rune) bool {
	if in.Kind != InChar {
		return false
	}
	for _, r := range runes {
		if in.Rune == r {
			return true
		}
	}
	return false
}

var csiKeys = map[string]InputKind{
	"A": InUp, "B": InDown, "C": InRight, "D": InLeft, "H": InHome, "F": InEnd, "Z": InBackTab,
	"1~": InHome, "7~": InHome, "4~": InEnd, "8~": InEnd, "5~": InPageUp, "6~": InPageDown, "3~": InBackspace,
}

// ParseInput reads the keys in buf. An incomplete sequence at the end is returned as rest, unless final is set
// (then a lone ESC is the Escape key).
func ParseInput(buf []byte, final bool) (keys []Input, rest []byte) {
	for len(buf) > 0 {
		c := buf[0]
		if c == 0x1b {
			if len(buf) == 1 {
				if final {
					keys = append(keys, Input{Kind: InEscape})
					return keys, nil
				}
				return keys, buf
			}
			if buf[1] == '[' || buf[1] == 'O' {
				end := 2
				for end < len(buf) && (buf[end] < 0x40 || buf[end] > 0x7e) {
					end++
				}
				if end >= len(buf) {
					if final {
						keys = append(keys, Input{Kind: InEscape})
						return keys, nil
					}
					return keys, buf
				}
				seq := string(buf[2 : end+1])
				// Modifiers (ESC [ 1 ; 5 A) are ignored.
				if i := strings.LastIndexByte(seq, ';'); i >= 0 {
					seq = seq[len(seq)-1:]
				}
				if k, ok := csiKeys[seq]; ok {
					keys = append(keys, Input{Kind: k})
				}
				buf = buf[end+1:]
				continue
			}
			// ESC followed by another key (Alt+key) is Escape.
			keys = append(keys, Input{Kind: InEscape})
			buf = buf[1:]
			continue
		}
		switch c {
		case '\r', '\n':
			keys = append(keys, Input{Kind: InEnter})
			// \r\n is one Enter.
			if c == '\r' && len(buf) > 1 && buf[1] == '\n' {
				buf = buf[1:]
			}
			buf = buf[1:]
			continue
		case 0x7f, 0x08:
			keys = append(keys, Input{Kind: InBackspace})
		case 0x15:
			keys = append(keys, Input{Kind: InClearLine})
		case 0x03:
			keys = append(keys, Input{Kind: InInterrupt})
		case '\t':
			keys = append(keys, Input{Kind: InTab})
		}
		if c < 0x20 || c == 0x7f {
			buf = buf[1:]
			continue
		}
		if !utf8.FullRune(buf) {
			if final {
				return keys, nil
			}
			return keys, buf
		}
		r, size := utf8.DecodeRune(buf)
		buf = buf[size:]
		if r != utf8.RuneError {
			keys = append(keys, Char(r))
		}
	}
	return keys, nil
}
