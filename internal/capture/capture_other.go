//go:build !windows

package capture

import "time"

// Mic is the opened microphone.
type Mic struct {
	Stream Stream
	ID     string
	Name   string
}

// Init does nothing outside Windows.
func Init() {}

var epoch = time.Now()

// Clock returns a monotonic time in ns.
func Clock() int64 { return int64(time.Since(epoch)) }

// OpenLoopback is only available on Windows.
func OpenLoopback(pid int32, exclude bool) (Stream, error) { return nil, ErrUnsupported }

// OpenMic is only available on Windows.
func OpenMic(want string) (*Mic, error) { return nil, ErrUnsupported }

// Devices is only available on Windows.
func Devices(capture bool) ([]Device, error) { return nil, ErrUnsupported }

// Processes is only available on Windows.
func Processes() ([]Process, error) { return nil, ErrUnsupported }

// Sessions is only available on Windows.
func Sessions() ([]Session, error) { return nil, ErrUnsupported }
