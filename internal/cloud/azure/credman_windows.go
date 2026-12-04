package azure

import (
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	advapi32      = windows.NewLazySystemDLL("advapi32.dll")
	procCredReadW = advapi32.NewProc("CredReadW")
	procCredFree  = advapi32.NewProc("CredFree")
)

// CREDENTIALW
type credential struct {
	Flags              uint32
	Type               uint32
	TargetName         *uint16
	Comment            *uint16
	LastWritten        windows.Filetime
	CredentialBlobSize uint32
	CredentialBlob     *byte
	Persist            uint32
	AttributeCount     uint32
	Attributes         uintptr
	TargetAlias        *uint16
	UserName           *uint16
}

const credTypeGeneric = 1

func init() {
	readCredentialManager = func(target string) (string, bool) {
		name, err := windows.UTF16PtrFromString(target)
		if err != nil {
			return "", false
		}
		var pcred *credential
		r, _, _ := procCredReadW.Call(uintptr(unsafe.Pointer(name)), credTypeGeneric, 0, uintptr(unsafe.Pointer(&pcred)))
		if r == 0 || pcred == nil {
			return "", false
		}
		defer procCredFree.Call(uintptr(unsafe.Pointer(pcred)))
		n := int(pcred.CredentialBlobSize)
		if n == 0 || pcred.CredentialBlob == nil {
			return "", false
		}
		blob := unsafe.Slice(pcred.CredentialBlob, n)
		// cmdkey は UTF-16 で保存する
		if n%2 == 0 {
			u := make([]uint16, n/2)
			for i := range u {
				u[i] = uint16(blob[2*i]) | uint16(blob[2*i+1])<<8
			}
			return string(utf16.Decode(u)), true
		}
		return string(blob), true
	}
}
