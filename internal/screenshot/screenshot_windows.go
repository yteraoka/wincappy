package screenshot

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"regexp"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/yteraoka/wincappy/internal/core"
)

var (
	user32                  = windows.NewLazySystemDLL("user32.dll")
	gdi32                   = windows.NewLazySystemDLL("gdi32.dll")
	dwmapi                  = windows.NewLazySystemDLL("dwmapi.dll")
	procEnumWindows         = user32.NewProc("EnumWindows")
	procIsWindowVisible     = user32.NewProc("IsWindowVisible")
	procIsIconic            = user32.NewProc("IsIconic")
	procIsWindow            = user32.NewProc("IsWindow")
	procGetWindowTextW      = user32.NewProc("GetWindowTextW")
	procGetWindowTextLen    = user32.NewProc("GetWindowTextLengthW")
	procGetWindowLongPtrW   = user32.NewProc("GetWindowLongPtrW")
	procGetWindowRect       = user32.NewProc("GetWindowRect")
	procGetDC               = user32.NewProc("GetDC")
	procReleaseDC           = user32.NewProc("ReleaseDC")
	procPrintWindow         = user32.NewProc("PrintWindow")
	procGetSystemMetrics    = user32.NewProc("GetSystemMetrics")
	procSetDpiAwareness     = user32.NewProc("SetProcessDpiAwarenessContext")
	procCreateCompatibleDC  = gdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBmp = gdi32.NewProc("CreateCompatibleBitmap")
	procSelectObject        = gdi32.NewProc("SelectObject")
	procDeleteObject        = gdi32.NewProc("DeleteObject")
	procDeleteDC            = gdi32.NewProc("DeleteDC")
	procBitBlt              = gdi32.NewProc("BitBlt")
	procGetDIBits           = gdi32.NewProc("GetDIBits")
	procDwmGetAttr          = dwmapi.NewProc("DwmGetWindowAttribute")
)

const (
	gwlExStyle             = ^uintptr(19) // -20
	gwlStyle               = ^uintptr(15) // -16
	wsExToolWindow         = 0x80
	wsChild                = 0x40000000
	dwmaExtendedFrame      = 9
	dwmaCloaked            = 14
	pwRenderFullContent    = 2
	srccopy                = 0x00CC0020
	smCXScreen, smCYScreen = 0, 1
)

type rect struct{ Left, Top, Right, Bottom int32 }

var dpiOnce sync.Once

// Init makes the process DPI aware, so that windows are captured at their real size.
func Init() {
	dpiOnce.Do(func() {
		if procSetDpiAwareness.Find() == nil {
			procSetDpiAwareness.Call(^uintptr(3)) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 (-4)
		}
	})
}

var (
	enumMu  sync.Mutex
	enumOut []Window
	enumCB  = syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
		if w, ok := describe(hwnd); ok {
			enumOut = append(enumOut, w)
		}
		return 1
	})
)

func describe(hwnd uintptr) (Window, bool) {
	if v, _, _ := procIsWindowVisible.Call(hwnd); v == 0 {
		return Window{}, false
	}
	if v, _, _ := procIsIconic.Call(hwnd); v != 0 {
		return Window{}, false
	}
	if ex, _, _ := procGetWindowLongPtrW.Call(hwnd, gwlExStyle); ex&wsExToolWindow != 0 {
		return Window{}, false
	}
	if st, _, _ := procGetWindowLongPtrW.Call(hwnd, gwlStyle); st&wsChild != 0 {
		return Window{}, false
	}
	var cloaked uint32
	if procDwmGetAttr.Find() == nil {
		procDwmGetAttr.Call(hwnd, dwmaCloaked, uintptr(unsafe.Pointer(&cloaked)), 4)
		if cloaked != 0 {
			return Window{}, false
		}
	}
	n, _, _ := procGetWindowTextLen.Call(hwnd)
	if n == 0 {
		return Window{}, false
	}
	buf := make([]uint16, n+1)
	procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), n+1)
	var pid uint32
	_, _ = windows.GetWindowThreadProcessId(windows.HWND(hwnd), &pid)
	return Window{Handle: hwnd, PID: int32(pid), Title: windows.UTF16ToString(buf)}, true
}

// Windows lists the visible top-level windows, front-most first.
func Windows() []Window {
	enumMu.Lock()
	defer enumMu.Unlock()
	enumOut = nil
	procEnumWindows.Call(enumCB, 0)
	out := enumOut
	enumOut = nil
	return out
}

// Take captures a window of pids (nil = the whole primary screen) and writes the PNG to path.
func Take(path string, pids map[int32]bool, patterns []*regexp.Regexp, previous uintptr) (Result, error) {
	Init()
	var res Result
	var img *image.RGBA
	var err error
	if pids == nil {
		res.Screen = true
		w, _, _ := procGetSystemMetrics.Call(smCXScreen)
		h, _, _ := procGetSystemMetrics.Call(smCYScreen)
		img, err = grab(0, rect{0, 0, int32(w), int32(h)}, false)
	} else {
		var w Window
		w, res.Fallback, err = Choose(Windows(), pids, patterns, previous)
		if err != nil {
			return res, err
		}
		res.Window = w
		img, err = captureWindow(w.Handle)
	}
	if err != nil {
		return res, err
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		return res, err
	}
	if err := core.CreatePrivateDir(dirOf(path)); err != nil {
		return res, err
	}
	return res, os.WriteFile(path, b.Bytes(), 0o600)
}

func dirOf(p string) string {
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] == '\\' || p[i] == '/' {
			return p[:i]
		}
	}
	return "."
}

func captureWindow(hwnd uintptr) (*image.RGBA, error) {
	if v, _, _ := procIsWindow.Call(hwnd); v == 0 {
		return nil, ErrNoWindow
	}
	var wr rect
	procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&wr)))
	img, err := grab(hwnd, wr, true)
	if err != nil {
		return nil, err
	}
	// crop the invisible resize borders
	var fr rect
	if procDwmGetAttr.Find() == nil {
		if r, _, _ := procDwmGetAttr.Call(hwnd, dwmaExtendedFrame, uintptr(unsafe.Pointer(&fr)), unsafe.Sizeof(fr)); r == 0 {
			crop := image.Rect(int(fr.Left-wr.Left), int(fr.Top-wr.Top), int(fr.Right-wr.Left), int(fr.Bottom-wr.Top)).Intersect(img.Bounds())
			if !crop.Empty() {
				sub := img.SubImage(crop).(*image.RGBA)
				out := image.NewRGBA(image.Rect(0, 0, crop.Dx(), crop.Dy()))
				for y := 0; y < crop.Dy(); y++ {
					copy(out.Pix[y*out.Stride:y*out.Stride+crop.Dx()*4], sub.Pix[y*sub.Stride:y*sub.Stride+crop.Dx()*4])
				}
				img = out
			}
		}
	}
	return img, nil
}

type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

func grab(hwnd uintptr, r rect, window bool) (*image.RGBA, error) {
	w, h := int(r.Right-r.Left), int(r.Bottom-r.Top)
	if w <= 0 || h <= 0 {
		return nil, ErrNoWindow
	}
	screen, _, _ := procGetDC.Call(0)
	if screen == 0 {
		return nil, errors.New("GetDC failed")
	}
	defer procReleaseDC.Call(0, screen)
	mem, _, _ := procCreateCompatibleDC.Call(screen)
	defer procDeleteDC.Call(mem)
	bmp, _, _ := procCreateCompatibleBmp.Call(screen, uintptr(w), uintptr(h))
	if bmp == 0 {
		return nil, errors.New("CreateCompatibleBitmap failed")
	}
	defer procDeleteObject.Call(bmp)
	old, _, _ := procSelectObject.Call(mem, bmp)
	if window {
		if ok, _, _ := procPrintWindow.Call(hwnd, mem, pwRenderFullContent); ok == 0 {
			procSelectObject.Call(mem, old)
			return nil, fmt.Errorf("PrintWindow failed")
		}
	} else {
		procBitBlt.Call(mem, 0, 0, uintptr(w), uintptr(h), screen, uintptr(r.Left), uintptr(r.Top), srccopy)
	}
	procSelectObject.Call(mem, old)
	hdr := bitmapInfoHeader{Size: uint32(unsafe.Sizeof(bitmapInfoHeader{})), Width: int32(w), Height: -int32(h), Planes: 1, BitCount: 32}
	// BITMAPINFO = header + one (unused) color entry
	info := struct {
		H bitmapInfoHeader
		C [4]byte
	}{H: hdr}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	if n, _, _ := procGetDIBits.Call(mem, bmp, 0, uintptr(h), uintptr(unsafe.Pointer(&img.Pix[0])), uintptr(unsafe.Pointer(&info)), 0); n == 0 {
		return nil, errors.New("GetDIBits failed")
	}
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+2] = img.Pix[i+2], img.Pix[i]
		img.Pix[i+3] = 255
	}
	return img, nil
}
