package capture

import (
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	ole32          = windows.NewLazySystemDLL("ole32.dll")
	mmdevapi       = windows.NewLazySystemDLL("mmdevapi.dll")
	procCoInit     = ole32.NewProc("CoInitializeEx")
	procCoCreate   = ole32.NewProc("CoCreateInstance")
	procCoTaskFree = ole32.NewProc("CoTaskMemFree")
	procPVClear    = ole32.NewProc("PropVariantClear")
	procActivate   = mmdevapi.NewProc("ActivateAudioInterfaceAsync")
	kernel32       = windows.NewLazySystemDLL("kernel32.dll")
	procQPC        = kernel32.NewProc("QueryPerformanceCounter")
	procQPF        = kernel32.NewProc("QueryPerformanceFrequency")
)

func guid(s string) windows.GUID {
	g, err := windows.GUIDFromString(s)
	if err != nil {
		panic(err)
	}
	return g
}

var (
	clsidMMDeviceEnumerator = guid("{BCDE0395-E52F-467C-8E3D-C4579291692E}")
	iidIMMDeviceEnumerator  = guid("{A95664D2-9614-4F35-A746-DE8DB63617E6}")
	iidIAudioClient         = guid("{1CB9AD4C-DBFA-4C32-B178-C2F568A703B2}")
	iidIAudioCaptureClient  = guid("{C8ADBD64-E71E-48A0-A4DE-185C395CD317}")
	iidIAudioSessionMgr2    = guid("{77AA99A0-1BD6-484F-8BC7-2C654C9A9B6F}")
	iidIAudioSessionCtl2    = guid("{BFB7FF88-7239-4FC9-8FA2-07C950BE9C6D}")
	iidCompletionHandler    = guid("{41D949AB-9862-444A-80F6-C261334DA5EB}")
	iidIAgileObject         = guid("{94EA2B94-E9CC-49E0-C0FF-EE64CA8F5B90}")
	iidIUnknown             = guid("{00000000-0000-0000-C000-000000000046}")
	pkeyFriendlyName        = propertyKey{guid("{A45C254E-DF1C-4EFD-8020-67D146A850E0}"), 14}
)

type propertyKey struct {
	Fmtid windows.GUID
	Pid   uint32
}

// propVariant is PROPVARIANT (24 bytes on 64-bit Windows).
type propVariant struct {
	VT   uint16
	_    [3]uint16
	Val  unsafe.Pointer
	Val2 uintptr
}

const (
	sOK            = 0
	sFalse         = 1
	eNoInterface   = 0x80004002
	clsctxAll      = 0x17
	coinitMTA      = 0x0
	rpcEChanged    = 0x80010106
	vtLPWSTR       = 31
	vtBlob         = 65
	stgmRead       = 0
	eRender        = 0
	eCapture       = 1
	eConsole       = 0
	eCommunication = 2
	deviceActive   = 1

	audclntShared             = 0
	audclntLoopback           = 0x00020000
	audclntEventCallback      = 0x00040000
	audclntAutoConvertPCM     = 0x80000000
	audclntSrcDefaultQuality  = 0x08000000
	bufferFlagSilent          = 0x2
	audclntEDeviceInvalidated = 0x88890004
	audclntSBufferEmpty       = 0x08890001
)

// HRESULT is a COM error.
type HRESULT uint32

func (h HRESULT) Error() string {
	switch uint32(h) {
	case audclntEDeviceInvalidated:
		return "the audio device was removed or changed (AUDCLNT_E_DEVICE_INVALIDATED)"
	case 0x80070005:
		return "access denied (E_ACCESSDENIED)"
	case 0x80070490:
		return "element not found (E_NOTFOUND)"
	}
	return fmt.Sprintf("HRESULT 0x%08X", uint32(h))
}

func hr(r uintptr) error {
	if int32(r) < 0 {
		return HRESULT(uint32(r))
	}
	return nil
}

// comInterface is the memory a COM interface pointer points to.
type comInterface struct {
	vtbl *[64]uintptr
}

// comObj is a COM interface pointer.
type comObj = *comInterface

func (o *comInterface) call(index int, args ...uintptr) uintptr {
	r, _, _ := syscall.SyscallN(o.vtbl[index], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return r
}

func (o *comInterface) Release() {
	if o != nil {
		o.call(2)
	}
}

func (o *comInterface) query(iid *windows.GUID) (comObj, error) {
	var out comObj
	if err := hr(o.call(0, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))); err != nil {
		return nil, err
	}
	return out, nil
}

var initOnce sync.Once

// Init joins the process to the COM multithreaded apartment: a locked thread initializes the MTA
// and stays alive, so every other thread is implicitly in the MTA too.
func Init() {
	initOnce.Do(func() {
		ready := make(chan struct{})
		go func() {
			runtime.LockOSThread()
			procCoInit.Call(0, coinitMTA)
			close(ready)
			select {}
		}()
		<-ready
	})
}

var qpcFreq int64

// Clock returns the performance counter in ns (the clock of WASAPI's QPC positions).
func Clock() int64 {
	if qpcFreq == 0 {
		procQPF.Call(uintptr(unsafe.Pointer(&qpcFreq)))
	}
	var c int64
	procQPC.Call(uintptr(unsafe.Pointer(&c)))
	sec := c / qpcFreq
	return sec*1e9 + (c%qpcFreq)*1e9/qpcFreq
}

func coString(p *uint16) string {
	if p == nil {
		return ""
	}
	s := windows.UTF16PtrToString(p)
	procCoTaskFree.Call(uintptr(unsafe.Pointer(p)))
	return s
}

func deviceEnumerator() (comObj, error) {
	Init()
	var e comObj
	r, _, _ := procCoCreate.Call(uintptr(unsafe.Pointer(&clsidMMDeviceEnumerator)), 0, clsctxAll,
		uintptr(unsafe.Pointer(&iidIMMDeviceEnumerator)), uintptr(unsafe.Pointer(&e)))
	if err := hr(r); err != nil {
		return nil, fmt.Errorf("MMDeviceEnumerator: %w", err)
	}
	return e, nil
}

// IMMDevice helpers.
func deviceID(d comObj) string {
	var p *uint16
	if hr(d.call(5, uintptr(unsafe.Pointer(&p)))) != nil {
		return ""
	}
	return coString(p)
}

func deviceName(d comObj) string {
	var store comObj
	if hr(d.call(4, stgmRead, uintptr(unsafe.Pointer(&store)))) != nil {
		return ""
	}
	defer store.Release()
	var pv propVariant
	if hr(store.call(5, uintptr(unsafe.Pointer(&pkeyFriendlyName)), uintptr(unsafe.Pointer(&pv)))) != nil {
		return ""
	}
	defer procPVClear.Call(uintptr(unsafe.Pointer(&pv)))
	if pv.VT != vtLPWSTR || pv.Val == nil {
		return ""
	}
	return windows.UTF16PtrToString((*uint16)(pv.Val))
}

func activate(d comObj, iid *windows.GUID) (comObj, error) {
	var out comObj
	if err := hr(d.call(3, uintptr(unsafe.Pointer(iid)), clsctxAll, 0, uintptr(unsafe.Pointer(&out)))); err != nil {
		return nil, err
	}
	return out, nil
}

// Devices lists the active endpoints (capture = microphones, otherwise outputs).
func Devices(capture bool) ([]Device, error) {
	e, err := deviceEnumerator()
	if err != nil {
		return nil, err
	}
	defer e.Release()
	flow := uintptr(eRender)
	if capture {
		flow = eCapture
	}
	def := ""
	var d comObj
	if hr(e.call(4, flow, eConsole, uintptr(unsafe.Pointer(&d)))) == nil {
		def = deviceID(d)
		d.Release()
	}
	var coll comObj
	if err := hr(e.call(3, flow, deviceActive, uintptr(unsafe.Pointer(&coll)))); err != nil {
		return nil, err
	}
	defer coll.Release()
	var n uint32
	coll.call(3, uintptr(unsafe.Pointer(&n)))
	var out []Device
	for i := uint32(0); i < n; i++ {
		var dev comObj
		if hr(coll.call(4, uintptr(i), uintptr(unsafe.Pointer(&dev)))) != nil {
			continue
		}
		id := deviceID(dev)
		out = append(out, Device{ID: id, Name: deviceName(dev), Default: id == def})
		dev.Release()
	}
	return out, nil
}

// waveFormat is WAVEFORMATEX.
type waveFormat struct {
	FormatTag      uint16
	Channels       uint16
	SamplesPerSec  uint32
	AvgBytesPerSec uint32
	BlockAlign     uint16
	BitsPerSample  uint16
	Size           uint16
}

func pcmFormat() *waveFormat {
	return &waveFormat{FormatTag: 1, Channels: uint16(Format.Channels), SamplesPerSec: uint32(Format.SampleRate),
		AvgBytesPerSec: uint32(Format.SampleRate * Format.BytesPerFrame()), BlockAlign: uint16(Format.BytesPerFrame()), BitsPerSample: 16}
}
