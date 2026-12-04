package session

import (
	"testing"
	"time"
)

func TestStoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir, NewMetadata("abc", Ptr("weekly")))
	if err := s.Update(func(m *Metadata) { m.Markers = append(m.Markers, Marker{AtMs: 10}) }); err != nil {
		t.Fatal(err)
	}
	o, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	m := o.Meta()
	if m.ID != "abc" || len(m.Markers) != 1 || m.Recording.State != StateRecording {
		t.Fatalf("%+v", m)
	}
}

func TestMutes(t *testing.T) {
	var m []Mute
	m = ApplyMute(m, true, 100)
	m = ApplyMute(m, true, 200)
	m = ApplyMute(m, false, 300)
	if len(m) != 1 || *m[0].EndMs != 300 {
		t.Fatalf("%+v", m)
	}
}

func TestDirectoryName(t *testing.T) {
	d := time.Date(2026, 11, 11, 10, 0, 0, 0, time.Local)
	if got := DirectoryName(d, "weekly sync: A/B."); got != "2026-11-11T1000_weekly-sync--A-B" {
		t.Fatal(got)
	}
	if st, ok := StartFromDirectory("2026-11-11T1000_x"); !ok || !st.Equal(d) {
		t.Fatal(st)
	}
	if NameFromDirectory(`C:\x\2026-11-11T1000_weekly`) != "weekly" && NameFromDirectory("/x/2026-11-11T1000_weekly") != "weekly" {
		t.Fatal("name")
	}
}
