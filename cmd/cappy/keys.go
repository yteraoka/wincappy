package main

import (
	"os"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	"golang.org/x/term"

	"github.com/yteraoka/wincappy/internal/core"
	"github.com/yteraoka/wincappy/internal/recorder"
)

// keyReader reads the terminal one key at a time while recording.
type keyReader struct {
	fd      int
	state   *term.State
	stopped atomic.Bool
}

func (k *keyReader) restore() {
	if !k.stopped.Swap(true) {
		_ = term.Restore(k.fd, k.state)
	}
	core.Console.SetRaw(false)
}

// startKeys puts the terminal in raw mode and handles Enter / Space / s / Ctrl-C (nil without a terminal).
func startKeys(r *recorder.Recording, input *atomic.Value) *keyReader {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return nil
	}
	st, err := term.MakeRaw(fd)
	if err != nil {
		return nil
	}
	k := &keyReader{fd: fd, state: st}
	core.Console.SetRaw(true)
	input.Store("")
	go func() {
		buf := make([]byte, 64)
		var pending []byte
		text := ""
		for {
			n, err := os.Stdin.Read(buf)
			if err != nil || k.stopped.Load() {
				return
			}
			pending = append(pending, buf[:n]...)
			for len(pending) > 0 {
				c, size := utf8.DecodeRune(pending)
				if c == utf8.RuneError && !utf8.FullRune(pending) {
					break
				}
				pending = pending[size:]
				switch {
				case c == 3: // Ctrl-C
					r.Stop("interrupt")
				case c == '\r' || c == '\n':
					go r.AddMarker(text)
					text = ""
				case c == 0x7f || c == 8:
					if text != "" {
						_, sz := utf8.DecodeLastRuneInString(text)
						text = text[:len(text)-sz]
					}
				case c == 0x15: // Ctrl-U
					text = ""
				case text == "" && (c == ' ' || c == '　'):
					go r.ToggleMute()
				case text == "" && (c == 's' || c == 'ｓ' || c == 'S'):
					go func() { _, _ = r.Screenshot() }()
				case c == 0x1b: // escape sequences (arrow keys ...) are ignored
					pending = nil
				case c >= ' ':
					text += string(c)
				}
				input.Store(strings.TrimLeft(text, " "))
			}
		}
	}()
	return k
}
