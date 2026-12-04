// Package control lets `wincappy mic` and `wincappy shot` talk to a running recording.
//
// A recording writes <runtime>/<pid>.json and refreshes it every second. Another process sends a
// command by writing <pid>-<nonce>.cmd; the recording runs it and answers in <pid>-<nonce>.res.
package control

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yteraoka/wincappy/internal/core"
	"github.com/yteraoka/wincappy/internal/l10n"
)

// Dir is the runtime directory (WINCAPPY_RUNTIME_DIR, or wincappy in the temp directory).
func Dir() string {
	if d := os.Getenv("WINCAPPY_RUNTIME_DIR"); d != "" {
		return core.ExpandHome(d)
	}
	return filepath.Join(os.TempDir(), "wincappy")
}

// Info describes a running recording.
type Info struct {
	PID       int    `json:"pid"`
	Dir       string `json:"dir"`
	Name      string `json:"name,omitempty"`
	StartedAt string `json:"started_at"`
	UpdatedAt string `json:"updated_at"`
	Muted     bool   `json:"muted"`
	Mic       bool   `json:"mic"`
}

// Command sent to a recording.
type Command struct {
	Cmd string `json:"cmd"` // mic, shot
	Arg string `json:"arg,omitempty"`
}

// Reply from a recording.
type Reply struct {
	OK      bool   `json:"ok"`
	Message string `json:"message,omitempty"`
	Muted   bool   `json:"muted"`
}

// staleAfter: a recording that has not refreshed its file for this long is gone.
const staleAfter = 10 * time.Second

// Server is the recording's side.
type Server struct {
	dir     string
	path    string
	mu      sync.Mutex
	info    Info
	handler func(Command) Reply
	stop    chan struct{}
	done    chan struct{}
}

// Serve publishes the recording and runs handler for each command (in the server's goroutine).
func Serve(info Info, handler func(Command) Reply) (*Server, error) {
	dir := Dir()
	if err := core.CreatePrivateDir(dir); err != nil {
		return nil, err
	}
	info.PID = os.Getpid()
	s := &Server{dir: dir, path: filepath.Join(dir, strconv.Itoa(info.PID)+".json"), info: info, handler: handler,
		stop: make(chan struct{}), done: make(chan struct{})}
	if err := s.write(); err != nil {
		return nil, err
	}
	go s.loop()
	return s, nil
}

func (s *Server) write() error {
	s.mu.Lock()
	s.info.UpdatedAt = core.ISO8601(time.Now())
	data, _ := json.Marshal(s.info)
	s.mu.Unlock()
	return core.WriteFileAtomic(s.path, data)
}

// SetMuted updates the published mute state.
func (s *Server) SetMuted(m bool) {
	s.mu.Lock()
	s.info.Muted = m
	s.mu.Unlock()
	_ = s.write()
}

func (s *Server) loop() {
	defer close(s.done)
	poll := time.NewTicker(150 * time.Millisecond)
	defer poll.Stop()
	last := time.Now()
	prefix := strconv.Itoa(s.info.PID) + "-"
	for {
		select {
		case <-s.stop:
			return
		case <-poll.C:
		}
		if time.Since(last) > time.Second {
			_ = s.write()
			last = time.Now()
		}
		entries, _ := os.ReadDir(s.dir)
		for _, e := range entries {
			name := e.Name()
			if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, ".cmd") {
				continue
			}
			p := filepath.Join(s.dir, name)
			data, err := os.ReadFile(p)
			_ = os.Remove(p)
			if err != nil {
				continue
			}
			var c Command
			reply := Reply{Message: "invalid command"}
			if json.Unmarshal(data, &c) == nil {
				reply = s.handler(c)
			}
			out, _ := json.Marshal(reply)
			_ = core.WriteFileAtomic(strings.TrimSuffix(p, ".cmd")+".res", out)
		}
	}
}

// Close removes the published file.
func (s *Server) Close() {
	close(s.stop)
	<-s.done
	_ = os.Remove(s.path)
}

// List returns the running recordings (and removes the files of recordings that are gone).
func List() []Info {
	dir := Dir()
	entries, _ := os.ReadDir(dir)
	var out []Info
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		p := filepath.Join(dir, e.Name())
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var i Info
		if json.Unmarshal(data, &i) != nil {
			continue
		}
		if t, ok := core.ParseISO8601(i.UpdatedAt); !ok || time.Since(t) > staleAfter {
			_ = os.Remove(p)
			continue
		}
		out = append(out, i)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].StartedAt < out[b].StartedAt })
	return out
}

// Find picks the recording (pid 0 = the only one).
func Find(pid int) (Info, error) {
	all := List()
	if pid != 0 {
		for _, i := range all {
			if i.PID == pid {
				return i, nil
			}
		}
		return Info{}, core.TargetMissing(l10n.T(fmt.Sprintf("No recording with PID %d is running", pid), fmt.Sprintf("PID %d の録音は動いていません", pid)))
	}
	switch len(all) {
	case 0:
		return Info{}, core.TargetMissing(l10n.T("No recording is running", "録音中の wincappy がありません"),
			l10n.T("Start one with `wincappy record`", "`wincappy record` で録音を始めてください"))
	case 1:
		return all[0], nil
	}
	var lines []string
	for _, i := range all {
		lines = append(lines, fmt.Sprintf("  --pid %d  %s", i.PID, i.Dir))
	}
	return Info{}, core.Usage(l10n.T("Several recordings are running. Choose one with --pid:", "複数の録音が動いています。--pid で選んでください:") + "\n" + strings.Join(lines, "\n"))
}

// ErrTimeout means the recording did not answer.
var ErrTimeout = errors.New("the recording did not answer")

// Send sends a command and waits for the reply.
func Send(info Info, c Command, timeout time.Duration) (Reply, error) {
	dir := Dir()
	base := filepath.Join(dir, fmt.Sprintf("%d-%d", info.PID, time.Now().UnixNano()))
	data, _ := json.Marshal(c)
	if err := core.WriteFileAtomic(base+".cmd", data); err != nil {
		return Reply{}, err
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(base + ".res"); err == nil {
			_ = os.Remove(base + ".res")
			var r Reply
			if err := json.Unmarshal(data, &r); err != nil {
				return Reply{}, err
			}
			return r, nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = os.Remove(base + ".cmd")
	return Reply{}, core.TargetMissing(l10n.T("The recording (PID "+strconv.Itoa(info.PID)+") did not answer", "録音（PID "+strconv.Itoa(info.PID)+"）から応答がありません"))
}
