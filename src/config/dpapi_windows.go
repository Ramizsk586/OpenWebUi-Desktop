package config

import (
	"encoding/base64"
	"strings"
	"syscall"
	"unsafe"
)

const (
	dpapiPrefix          = "dpapi:v1:"
	cryptProtectUIForbid = 0x1
)

type dataBlob struct {
	cbData uint32
	pbData *byte
}

var (
	crypt32                = syscall.NewLazyDLL("crypt32.dll")
	procCryptProtectData   = crypt32.NewProc("CryptProtectData")
	procCryptUnprotectData = crypt32.NewProc("CryptUnprotectData")
	kernel32DPAPI          = syscall.NewLazyDLL("kernel32.dll")
	procLocalFree          = kernel32DPAPI.NewProc("LocalFree")
)

func bytesToBlob(b []byte) dataBlob {
	if len(b) == 0 {
		return dataBlob{}
	}
	return dataBlob{cbData: uint32(len(b)), pbData: &b[0]}
}

func blobToBytes(b dataBlob) []byte {
	if b.cbData == 0 || b.pbData == nil {
		return nil
	}
	out := make([]byte, b.cbData)
	copy(out, unsafe.Slice(b.pbData, b.cbData))
	return out
}

// ProtectSecret encrypts a secret string for the current Windows user using DPAPI.
// Already-encrypted values and empty strings are returned unchanged.
func ProtectSecret(plain string) string {
	if plain == "" || strings.HasPrefix(plain, dpapiPrefix) {
		return plain
	}
	in := bytesToBlob([]byte(plain))
	var out dataBlob
	r, _, _ := procCryptProtectData.Call(
		uintptr(unsafe.Pointer(&in)),
		0,
		0,
		0,
		0,
		cryptProtectUIForbid,
		uintptr(unsafe.Pointer(&out)),
	)
	if r == 0 {
		return plain
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(out.pbData)))
	return dpapiPrefix + base64.StdEncoding.EncodeToString(blobToBytes(out))
}

// UnprotectSecret decrypts a DPAPI-protected string. Legacy plaintext values without
// the dpapi:v1: prefix are returned unchanged so existing configs migrate transparently.
func UnprotectSecret(stored string) (string, bool) {
	if stored == "" || !strings.HasPrefix(stored, dpapiPrefix) {
		return stored, true
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(stored, dpapiPrefix))
	if err != nil || len(raw) == 0 {
		return "", false
	}
	in := bytesToBlob(raw)
	var out dataBlob
	r, _, _ := procCryptUnprotectData.Call(
		uintptr(unsafe.Pointer(&in)),
		0,
		0,
		0,
		0,
		cryptProtectUIForbid,
		uintptr(unsafe.Pointer(&out)),
	)
	if r == 0 {
		return "", false
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(out.pbData)))
	return string(blobToBytes(out)), true
}
