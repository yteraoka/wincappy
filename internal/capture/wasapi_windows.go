package capture

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// client is an initialized IAudioClient with its IAudioCaptureClient.
type client struct {
	audio   comObj
	capture comObj
	event   windows.Handle
}

func newClient(ac comObj, flags uint32) (*client, error) {
	c := &client{audio: ac}
	// a 1 s buffer: the recorder polls every 10 ms, so it never overflows
	const bufferHns = 10_000_000
	if err := hr(ac.call(3, audclntShared, uintptr(flags|audclntEventCallback), bufferHns, 0, uintptr(unsafe.Pointer(pcmFormat())), 0)); err != nil {
		ac.Release()
		return nil, fmt.Errorf("IAudioClient::Initialize: %w", err)
	}
	ev, err := windows.CreateEvent(nil, 0, 0, nil)
	if err != nil {
		ac.Release()
		return nil, err
	}
	c.event = ev
	if err := hr(ac.call(13, uintptr(ev))); err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("IAudioClient::SetEventHandle: %w", err)
	}
	if err := hr(ac.call(14, uintptr(unsafe.Pointer(&iidIAudioCaptureClient)), uintptr(unsafe.Pointer(&c.capture)))); err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("IAudioClient::GetService: %w", err)
	}
	if err := hr(ac.call(10)); err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("IAudioClient::Start: %w", err)
	}
	return c, nil
}

// Read drains the captured packets.
func (c *client) Read() ([]Packet, error) {
	var out []Packet
	for {
		var n uint32
		if err := hr(c.capture.call(5, uintptr(unsafe.Pointer(&n)))); err != nil {
			return out, err
		}
		if n == 0 {
			return out, nil
		}
		var data *byte
		var frames, flags uint32
		var devPos, qpc uint64
		r := c.capture.call(3, uintptr(unsafe.Pointer(&data)), uintptr(unsafe.Pointer(&frames)), uintptr(unsafe.Pointer(&flags)),
			uintptr(unsafe.Pointer(&devPos)), uintptr(unsafe.Pointer(&qpc)))
		if uint32(r) == audclntSBufferEmpty {
			return out, nil
		}
		if err := hr(r); err != nil {
			return out, err
		}
		p := Packet{Frames: int(frames), At: int64(qpc) * 100}
		if flags&bufferFlagSilent == 0 && data != nil && frames > 0 {
			src := unsafe.Slice((*int16)(unsafe.Pointer(data)), int(frames)*Format.Channels)
			p.Samples = append([]int16(nil), src...)
		}
		c.capture.call(4, uintptr(frames))
		if frames > 0 {
			out = append(out, p)
		}
	}
}

func (c *client) Close() error {
	if c.audio != nil {
		c.audio.call(11)
	}
	c.capture.Release()
	c.audio.Release()
	c.capture, c.audio = nil, nil
	if c.event != 0 {
		_ = windows.CloseHandle(c.event)
		c.event = 0
	}
	return nil
}

// --- process loopback ---

// completionHandler implements IActivateAudioInterfaceCompletionHandler (and IAgileObject).
type completionHandler struct {
	vtbl  *[4]uintptr
	event windows.Handle
}

var handlerVtbl = [4]uintptr{
	syscall.NewCallback(func(this *completionHandler, riid *windows.GUID, ppv **completionHandler) uintptr {
		if *riid == iidIUnknown || *riid == iidCompletionHandler || *riid == iidIAgileObject {
			*ppv = this
			return sOK
		}
		*ppv = nil
		return eNoInterface
	}),
	syscall.NewCallback(func(this *completionHandler) uintptr { return 1 }),
	syscall.NewCallback(func(this *completionHandler) uintptr { return 1 }),
	syscall.NewCallback(func(this *completionHandler, op uintptr) uintptr {
		_ = windows.SetEvent(this.event)
		return sOK
	}),
}

type activationParams struct {
	ActivationType uint32 // AUDIOCLIENT_ACTIVATION_TYPE_PROCESS_LOOPBACK = 1
	TargetPID      uint32
	Mode           uint32 // 0 = include target process tree, 1 = exclude
}

type blobPropVariant struct {
	VT   uint16
	_    [3]uint16
	Size uint32
	_    uint32
	Data *activationParams
	_    uintptr
}

// OpenLoopback captures the audio of pid's process tree (exclude = everything except that tree).
func OpenLoopback(pid int32, exclude bool) (Stream, error) {
	Init()
	if err := procActivate.Find(); err != nil {
		return nil, ErrLoopbackUnsupported
	}
	ev, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = windows.CloseHandle(ev) }()
	h := &completionHandler{vtbl: &handlerVtbl, event: ev}
	params := &activationParams{ActivationType: 1, TargetPID: uint32(pid)}
	if exclude {
		params.Mode = 1
	}
	pv := &blobPropVariant{VT: vtBlob, Size: uint32(unsafe.Sizeof(*params)), Data: params}
	path, _ := windows.UTF16PtrFromString(`VAD\Process_Loopback`)
	var op comObj
	r, _, _ := procActivate.Call(uintptr(unsafe.Pointer(path)), uintptr(unsafe.Pointer(&iidIAudioClient)), uintptr(unsafe.Pointer(pv)),
		uintptr(unsafe.Pointer(h)), uintptr(unsafe.Pointer(&op)))
	if err := hr(r); err != nil {
		return nil, fmt.Errorf("ActivateAudioInterfaceAsync: %w", err)
	}
	defer op.Release()
	if ev, _ := windows.WaitForSingleObject(ev, 10_000); ev != windows.WAIT_OBJECT_0 {
		return nil, errors.New("process loopback activation timed out")
	}
	runtime.KeepAlive(h)
	runtime.KeepAlive(pv)
	var result uint32
	var unk comObj
	if err := hr(op.call(3, uintptr(unsafe.Pointer(&result)), uintptr(unsafe.Pointer(&unk)))); err != nil {
		return nil, fmt.Errorf("GetActivateResult: %w", err)
	}
	if err := hr(uintptr(result)); err != nil {
		unk.Release()
		return nil, fmt.Errorf("process loopback activation: %w", err)
	}
	ac, err := unk.query(&iidIAudioClient)
	unk.Release()
	if err != nil {
		return nil, err
	}
	// the process loopback device accepts the format it is given (like Microsoft's ApplicationLoopback sample)
	return newClient(ac, audclntLoopback)
}

// --- microphone ---

// micStream captures an input device. With the default device it follows changes of the default.
type micStream struct {
	*client
	follow    bool
	defaultID string
	checkAt   time.Time
}

// Mic is the opened microphone.
type Mic struct {
	Stream Stream
	ID     string
	Name   string
}

// resolveDevice finds an input device by ID or (part of) its name ("" = the default device).
func resolveDevice(want string) (Device, error) {
	devs, err := Devices(true)
	if err != nil {
		return Device{}, err
	}
	for _, d := range devs {
		if (want == "" && d.Default) || (want != "" && d.ID == want) {
			return d, nil
		}
	}
	if want == "" {
		return Device{}, errors.New("no default input device")
	}
	var hits []Device
	for _, d := range devs {
		if strings.Contains(strings.ToLower(d.Name), strings.ToLower(want)) {
			hits = append(hits, d)
		}
	}
	switch len(hits) {
	case 1:
		return hits[0], nil
	case 0:
		return Device{}, fmt.Errorf("no input device matches %q (see `cappy devices`)", want)
	}
	return Device{}, fmt.Errorf("several input devices match %q (use the ID from `cappy devices`)", want)
}

func openDevice(id string) (*client, error) {
	e, err := deviceEnumerator()
	if err != nil {
		return nil, err
	}
	defer e.Release()
	p, _ := windows.UTF16PtrFromString(id)
	var d comObj
	if err := hr(e.call(5, uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&d)))); err != nil {
		return nil, fmt.Errorf("IMMDeviceEnumerator::GetDevice: %w", err)
	}
	defer d.Release()
	ac, err := activate(d, &iidIAudioClient)
	if err != nil {
		return nil, fmt.Errorf("IMMDevice::Activate: %w", err)
	}
	return newClient(ac, audclntAutoConvertPCM|audclntSrcDefaultQuality)
}

// OpenMic opens an input device ("" = the default input, following changes).
func OpenMic(want string) (*Mic, error) {
	d, err := resolveDevice(want)
	if err != nil {
		return nil, err
	}
	c, err := openDevice(d.ID)
	if err != nil {
		return nil, err
	}
	return &Mic{Stream: &micStream{client: c, follow: want == "", defaultID: d.ID, checkAt: time.Now().Add(2 * time.Second)}, ID: d.ID, Name: d.Name}, nil
}

func (m *micStream) Read() ([]Packet, error) {
	pkts, err := m.client.Read()
	if err != nil || !m.follow || time.Now().Before(m.checkAt) {
		return pkts, err
	}
	m.checkAt = time.Now().Add(2 * time.Second)
	d, derr := resolveDevice("")
	if derr != nil || d.ID == m.defaultID {
		return pkts, nil //nolint:nilerr // keep the current device when the default cannot be read
	}
	c, cerr := openDevice(d.ID)
	if cerr != nil {
		return pkts, nil //nolint:nilerr // keep the current device when the new default cannot be opened
	}
	_ = m.client.Close() //nolint:staticcheck // name the field to show which client is closed
	m.client = c
	m.defaultID = d.ID
	return pkts, nil
}

// --- audio sessions and processes ---

// Processes lists the running processes.
func Processes() ([]Process, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = windows.CloseHandle(snap) }()
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	var out []Process
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		out = append(out, Process{PID: int32(e.ProcessID), Parent: int32(e.ParentProcessID), Exe: windows.UTF16ToString(e.ExeFile[:])})
	}
	return out, nil
}

// Sessions lists the audio sessions of every output device (one per process).
func Sessions() ([]Session, error) {
	e, err := deviceEnumerator()
	if err != nil {
		return nil, err
	}
	defer e.Release()
	var coll comObj
	if err := hr(e.call(3, eRender, deviceActive, uintptr(unsafe.Pointer(&coll)))); err != nil {
		return nil, err
	}
	defer coll.Release()
	var n uint32
	coll.call(3, uintptr(unsafe.Pointer(&n)))
	byPID := map[int32]*Session{}
	for i := uint32(0); i < n; i++ {
		var dev comObj
		if hr(coll.call(4, uintptr(i), uintptr(unsafe.Pointer(&dev)))) != nil {
			continue
		}
		mgr, err := activate(dev, &iidIAudioSessionMgr2)
		dev.Release()
		if err != nil {
			continue
		}
		var en comObj
		if hr(mgr.call(5, uintptr(unsafe.Pointer(&en)))) == nil {
			var count int32
			en.call(3, uintptr(unsafe.Pointer(&count)))
			for j := int32(0); j < count; j++ {
				var ctl comObj
				if hr(en.call(4, uintptr(j), uintptr(unsafe.Pointer(&ctl)))) != nil {
					continue
				}
				if ctl2, err := ctl.query(&iidIAudioSessionCtl2); err == nil {
					var pid, state uint32
					ctl2.call(14, uintptr(unsafe.Pointer(&pid)))
					ctl2.call(3, uintptr(unsafe.Pointer(&state)))
					if pid != 0 {
						s := byPID[int32(pid)]
						if s == nil {
							s = &Session{PID: int32(pid)}
							byPID[int32(pid)] = s
						}
						s.Playing = s.Playing || state == 1
					}
					ctl2.Release()
				}
				ctl.Release()
			}
			en.Release()
		}
		mgr.Release()
	}
	procs, _ := Processes()
	exe := map[int32]string{}
	for _, p := range procs {
		exe[p.PID] = p.Exe
	}
	var out []Session
	for _, s := range byPID {
		s.Exe = exe[s.PID]
		out = append(out, *s)
	}
	return out, nil
}
