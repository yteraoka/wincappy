package control

import (
	"testing"
	"time"
)

func TestServeAndSend(t *testing.T) {
	t.Setenv("WINCAPPY_RUNTIME_DIR", t.TempDir())
	muted := false
	s, err := Serve(Info{Dir: "x", StartedAt: "2026-01-01T00:00:00Z", Mic: true}, func(c Command) Reply {
		if c.Cmd == "mic" && c.Arg == "off" {
			muted = true
		}
		return Reply{OK: true, Muted: muted}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	info, err := Find(0)
	if err != nil || info.Dir != "x" {
		t.Fatal(info, err)
	}
	r, err := Send(info, Command{Cmd: "mic", Arg: "off"}, 3*time.Second)
	if err != nil || !r.OK || !r.Muted {
		t.Fatal(r, err)
	}
}
