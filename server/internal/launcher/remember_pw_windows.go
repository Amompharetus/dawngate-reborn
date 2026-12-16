//go:build windows

package launcher

import (
	"errors"
	"syscall"
	"unsafe"
)

var (
	modCrypt32              = syscall.NewLazyDLL("crypt32.dll")
	procCryptProtectData    = modCrypt32.NewProc("CryptProtectData")
	procCryptUnprotectData  = modCrypt32.NewProc("CryptUnprotectData")
	modKernel32DPAPI        = syscall.NewLazyDLL("kernel32.dll")
	procLocalFreeDPAPI      = modKernel32DPAPI.NewProc("LocalFree")
)

const cryptprotectUIForbidden = 0x1

type dpapiBlob struct {
	cbData uint32
	pbData *byte
}

func protectLocalBytes(plain []byte) ([]byte, error) {
	if len(plain) == 0 {
		return nil, errors.New("empty plaintext")
	}
	in := dpapiBlob{cbData: uint32(len(plain)), pbData: &plain[0]}
	var out dpapiBlob
	r, _, err := procCryptProtectData.Call(
		uintptr(unsafe.Pointer(&in)),
		0, 0, 0, 0,
		cryptprotectUIForbidden,
		uintptr(unsafe.Pointer(&out)),
	)
	if r == 0 {
		return nil, err
	}
	defer procLocalFreeDPAPI.Call(uintptr(unsafe.Pointer(out.pbData)))
	res := make([]byte, out.cbData)
	copy(res, unsafe.Slice(out.pbData, out.cbData))
	return res, nil
}

func unprotectLocalBytes(enc []byte) ([]byte, error) {
	if len(enc) == 0 {
		return nil, errors.New("empty ciphertext")
	}
	in := dpapiBlob{cbData: uint32(len(enc)), pbData: &enc[0]}
	var out dpapiBlob
	r, _, err := procCryptUnprotectData.Call(
		uintptr(unsafe.Pointer(&in)),
		0, 0, 0, 0,
		cryptprotectUIForbidden,
		uintptr(unsafe.Pointer(&out)),
	)
	if r == 0 {
		return nil, err
	}
	defer procLocalFreeDPAPI.Call(uintptr(unsafe.Pointer(out.pbData)))
	res := make([]byte, out.cbData)
	copy(res, unsafe.Slice(out.pbData, out.cbData))
	return res, nil
}
