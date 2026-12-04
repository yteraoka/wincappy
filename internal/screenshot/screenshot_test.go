package screenshot

import (
	"errors"
	"testing"
)

func TestChoose(t *testing.T) {
	ws := []Window{{1, 5, "Terminal"}, {2, 10, "Chat | Microsoft Teams"}, {3, 10, "Meeting with A | Microsoft Teams"}, {4, 10, "Other"}}
	pats, _ := Compile([]string{"^Meeting"})
	pids := map[int32]bool{10: true}
	w, fb, err := Choose(ws, pids, pats, 0)
	if err != nil || w.Handle != 3 || fb {
		t.Fatal(w, fb, err)
	}
	if w, _, _ := Choose(ws, pids, pats, 4); w.Handle != 4 {
		t.Fatal(w)
	}
	pats, _ = Compile([]string{"zzz"})
	if w, fb, _ := Choose(ws, pids, pats, 0); w.Handle != 2 || !fb {
		t.Fatal(w, fb)
	}
	if _, _, err := Choose(ws, map[int32]bool{99: true}, nil, 0); !errors.Is(err, ErrNoWindow) {
		t.Fatal(err)
	}
	if FileName(1, 3723000) != "001_01-02-03.png" {
		t.Fatal(FileName(1, 3723000))
	}
}
