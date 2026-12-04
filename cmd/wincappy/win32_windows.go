package main

import (
	"math"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32                = windows.NewLazySystemDLL("user32.dll")
	shell32               = windows.NewLazySystemDLL("shell32.dll")
	gdi32                 = windows.NewLazySystemDLL("gdi32.dll")
	kernel32              = windows.NewLazySystemDLL("kernel32.dll")
	procRegisterClassEx   = user32.NewProc("RegisterClassExW")
	procCreateWindowEx    = user32.NewProc("CreateWindowExW")
	procDefWindowProc     = user32.NewProc("DefWindowProcW")
	procGetMessage        = user32.NewProc("GetMessageW")
	procTranslateMessage  = user32.NewProc("TranslateMessage")
	procDispatchMessage   = user32.NewProc("DispatchMessageW")
	procPostMessage       = user32.NewProc("PostMessageW")
	procPostQuitMessage   = user32.NewProc("PostQuitMessage")
	procCreatePopupMenu   = user32.NewProc("CreatePopupMenu")
	procAppendMenu        = user32.NewProc("AppendMenuW")
	procTrackPopupMenu    = user32.NewProc("TrackPopupMenu")
	procDestroyMenu       = user32.NewProc("DestroyMenu")
	procGetCursorPos      = user32.NewProc("GetCursorPos")
	procSetForeground     = user32.NewProc("SetForegroundWindow")
	procRegisterHotKey    = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey  = user32.NewProc("UnregisterHotKey")
	procRegisterWindowMsg = user32.NewProc("RegisterWindowMessageW")
	procSetTimer          = user32.NewProc("SetTimer")
	procCreateIconIndir   = user32.NewProc("CreateIconIndirect")
	procGetSystemMetrics  = user32.NewProc("GetSystemMetrics")
	procDestroyWindow     = user32.NewProc("DestroyWindow")
	procShellNotifyIcon   = shell32.NewProc("Shell_NotifyIconW")
	procCreateBitmap      = gdi32.NewProc("CreateBitmap")
	procDeleteObject      = gdi32.NewProc("DeleteObject")
	procGetModuleHandle   = kernel32.NewProc("GetModuleHandleW")
)

const (
	wmDestroy       = 0x0002
	wmCommand       = 0x0111
	wmTimer         = 0x0113
	wmHotkey        = 0x0312
	wmNull          = 0x0000
	wmLButtonUp     = 0x0202
	wmLButtonDbl    = 0x0203
	wmRButtonUp     = 0x0205
	wmApp           = 0x8000
	wmTray          = wmApp + 1
	wmRun           = wmApp + 2
	ninBalloonClick = 0x0405

	nimAdd      = 0
	nimModify   = 1
	nimDelete   = 2
	nifMessage  = 0x01
	nifIcon     = 0x02
	nifTip      = 0x04
	nifInfo     = 0x10
	nifShowTip  = 0x80
	niifInfo    = 1
	niifWarning = 2
	niifError   = 3

	mfString       = 0x0000
	mfGrayed       = 0x0001
	mfChecked      = 0x0008
	mfPopup        = 0x0010
	mfSeparator    = 0x0800
	tpmRightButton = 0x0002
	tpmReturnCmd   = 0x0100
	tpmNoNotify    = 0x0080

	modAlt      = 0x1
	modControl  = 0x2
	modNoRepeat = 0x4000

	smCXSmIcon = 49
)

type wndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type msg struct {
	HWnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
	_       uint32
}

type point struct{ X, Y int32 }

type notifyIconData struct {
	Size            uint32
	HWnd            uintptr
	ID              uint32
	Flags           uint32
	CallbackMessage uint32
	Icon            uintptr
	Tip             [128]uint16
	State           uint32
	StateMask       uint32
	Info            [256]uint16
	Version         uint32
	InfoTitle       [64]uint16
	InfoFlags       uint32
	GUIDItem        windows.GUID
	BalloonIcon     uintptr
}

type iconInfo struct {
	FIcon    int32
	XHotspot uint32
	YHotspot uint32
	Mask     uintptr
	Color    uintptr
}

func utf16(s string) *uint16 {
	p, _ := windows.UTF16PtrFromString(s)
	return p
}

func copyUTF16(dst []uint16, s string) {
	u, _ := windows.UTF16FromString(s)
	if len(u) > len(dst) {
		u = u[:len(dst)]
		u[len(u)-1] = 0
	}
	copy(dst, u)
}

// --- menus ---

type menu struct{ h uintptr }

func newMenu() *menu {
	h, _, _ := procCreatePopupMenu.Call()
	return &menu{h: h}
}

func (m *menu) item(id int, text string, checked, disabled bool) {
	flags := uintptr(mfString)
	if checked {
		flags |= mfChecked
	}
	if disabled {
		flags |= mfGrayed
	}
	procAppendMenu.Call(m.h, flags, uintptr(id), uintptr(unsafe.Pointer(utf16(text))))
}

func (m *menu) separator() { procAppendMenu.Call(m.h, mfSeparator, 0, 0) }

func (m *menu) sub(text string, s *menu) {
	procAppendMenu.Call(m.h, mfPopup, s.h, uintptr(unsafe.Pointer(utf16(text))))
}

// show displays the menu at the cursor and returns the chosen ID (0 = none).
func (m *menu) show(hwnd uintptr) int {
	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForeground.Call(hwnd)
	id, _, _ := procTrackPopupMenu.Call(m.h, tpmRightButton|tpmReturnCmd|tpmNoNotify, uintptr(pt.X), uintptr(pt.Y), 0, hwnd, 0)
	procPostMessage.Call(hwnd, wmNull, 0, 0)
	procDestroyMenu.Call(m.h)
	return int(id)
}

// --- the window and its message loop ---

type window struct {
	hwnd           uintptr
	taskbarCreated uint32
	onMessage      func(msg uint32, wparam, lparam uintptr) bool
	mu             sync.Mutex
	queue          []func()
}

func newWindow(class string, onMessage func(msg uint32, wparam, lparam uintptr) bool) (*window, error) {
	w := &window{onMessage: onMessage}
	inst, _, _ := procGetModuleHandle.Call(0)
	proc := syscall.NewCallback(func(hwnd, m, wparam, lparam uintptr) uintptr {
		switch uint32(m) {
		case wmRun:
			w.mu.Lock()
			q := w.queue
			w.queue = nil
			w.mu.Unlock()
			for _, f := range q {
				f()
			}
			return 0
		case wmDestroy:
			procPostQuitMessage.Call(0)
			return 0
		}
		if w.hwnd != 0 && w.onMessage(uint32(m), wparam, lparam) {
			return 0
		}
		r, _, _ := procDefWindowProc.Call(hwnd, m, wparam, lparam)
		return r
	})
	wc := wndClassEx{WndProc: proc, Instance: inst, ClassName: utf16(class)}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if r, _, err := procRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		return nil, err
	}
	h, _, err := procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(utf16(class))), uintptr(unsafe.Pointer(utf16(class))), 0, 0, 0, 0, 0, 0, 0, inst, 0)
	if h == 0 {
		return nil, err
	}
	w.hwnd = h
	tc, _, _ := procRegisterWindowMsg.Call(uintptr(unsafe.Pointer(utf16("TaskbarCreated"))))
	w.taskbarCreated = uint32(tc)
	return w, nil
}

// post runs f on the window's thread.
func (w *window) post(f func()) {
	w.mu.Lock()
	w.queue = append(w.queue, f)
	w.mu.Unlock()
	procPostMessage.Call(w.hwnd, wmRun, 0, 0)
}

func (w *window) loop() {
	var m msg
	for {
		r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func (w *window) destroy() { procDestroyWindow.Call(w.hwnd) }

func (w *window) setTimer(id, ms uintptr) { procSetTimer.Call(w.hwnd, id, ms, 0) }

func (w *window) registerHotKey(id int, mods, vk uint32) bool {
	r, _, _ := procRegisterHotKey.Call(w.hwnd, uintptr(id), uintptr(mods|modNoRepeat), uintptr(vk))
	return r != 0
}

func (w *window) unregisterHotKey(id int) { procUnregisterHotKey.Call(w.hwnd, uintptr(id)) }

// --- the notification area icon ---

type trayIcon struct {
	hwnd  uintptr
	added bool
}

func (t *trayIcon) data() *notifyIconData {
	d := &notifyIconData{HWnd: t.hwnd, ID: 1}
	d.Size = uint32(unsafe.Sizeof(*d))
	return d
}

func (t *trayIcon) set(icon uintptr, tip string) {
	d := t.data()
	d.Flags = nifMessage | nifIcon | nifTip | nifShowTip
	d.CallbackMessage = wmTray
	d.Icon = icon
	copyUTF16(d.Tip[:], tip)
	op := uintptr(nimModify)
	if !t.added {
		op = nimAdd
	}
	if r, _, _ := procShellNotifyIcon.Call(op, uintptr(unsafe.Pointer(d))); r != 0 {
		t.added = true
	} else if t.added {
		// the taskbar was restarted: add it again
		if r, _, _ := procShellNotifyIcon.Call(nimAdd, uintptr(unsafe.Pointer(d))); r != 0 {
			t.added = true
		}
	}
}

func (t *trayIcon) balloon(title, text string, flags uint32) {
	d := t.data()
	d.Flags = nifInfo
	d.InfoFlags = flags
	copyUTF16(d.InfoTitle[:], title)
	copyUTF16(d.Info[:], text)
	procShellNotifyIcon.Call(nimModify, uintptr(unsafe.Pointer(d)))
}

func (t *trayIcon) remove() {
	if t.added {
		procShellNotifyIcon.Call(nimDelete, uintptr(unsafe.Pointer(t.data())))
		t.added = false
	}
}

// --- icons drawn at run time ---

type rgb struct{ R, G, B uint8 }

// makeIcon draws a filled circle (with a slash when muted, a ring when hollow).
func makeIcon(c rgb, hollow, slash bool) uintptr {
	s, _, _ := procGetSystemMetrics.Call(smCXSmIcon)
	size := int(s)
	if size < 16 {
		size = 16
	}
	pix := make([]byte, size*size*4)
	center := float64(size-1) / 2
	radius := float64(size) * 0.42
	ring := float64(size) * 0.13
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			dx, dy := float64(x)-center, float64(y)-center
			d := math.Hypot(dx, dy)
			a := math.Max(0, math.Min(1, radius-d+0.5))
			if hollow {
				a = math.Min(a, math.Max(0, math.Min(1, d-(radius-ring)+0.5)))
			}
			r, g, b := float64(c.R), float64(c.G), float64(c.B)
			if slash && a > 0 {
				// a white bar from bottom-left to top-right
				dist := math.Abs(dx+dy) / math.Sqrt2
				if w := math.Max(0, math.Min(1, float64(size)*0.08-dist+0.5)); w > 0 {
					r, g, b = r+(255-r)*w, g+(255-g)*w, b+(255-b)*w
				}
			}
			i := (y*size + x) * 4
			pix[i], pix[i+1], pix[i+2], pix[i+3] = uint8(b), uint8(g), uint8(r), uint8(a*255)
		}
	}
	color, _, _ := procCreateBitmap.Call(uintptr(size), uintptr(size), 1, 32, uintptr(unsafe.Pointer(&pix[0])))
	maskBits := make([]byte, ((size+15)/16*2)*size)
	mask, _, _ := procCreateBitmap.Call(uintptr(size), uintptr(size), 1, 1, uintptr(unsafe.Pointer(&maskBits[0])))
	ii := iconInfo{FIcon: 1, Mask: mask, Color: color}
	h, _, _ := procCreateIconIndir.Call(uintptr(unsafe.Pointer(&ii)))
	procDeleteObject.Call(color)
	procDeleteObject.Call(mask)
	return h
}
