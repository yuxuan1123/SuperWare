//go:build windows

package secrets

import (
	"errors"
	"syscall"
	"unsafe"
)

// DPAPI（§13.3）：Windows 下用 CryptProtectData / CryptUnprotectData 加密，
// 绑定当前 Windows 用户（同一台机器换用户/换机均解不开）。

const cryptProtectUIForbidden = 0x1

type dataBlob struct {
	cbData uint32
	pbData *byte
}

var (
	crypt32                = syscall.NewLazyDLL("crypt32.dll")
	procCryptProtectData   = crypt32.NewProc("CryptProtectData")
	procCryptUnprotectData = crypt32.NewProc("CryptUnprotectData")
	kernel32               = syscall.NewLazyDLL("kernel32.dll")
	procLocalFree          = kernel32.NewProc("LocalFree")
)

// protect 加密明文，返回算法标记 "dpapi" 与密文字节。
func protect(plain []byte) (string, []byte, error) {
	if len(plain) == 0 {
		return "", nil, errors.New("secrets: 凭据值不能为空")
	}
	in := dataBlob{cbData: uint32(len(plain)), pbData: &plain[0]}
	var out dataBlob
	r1, _, e1 := procCryptProtectData.Call(
		uintptr(unsafe.Pointer(&in)),
		0, // szDataDescr
		0, // pOptionalEntropy
		0, // pvReserved
		0, // pPromptStruct
		cryptProtectUIForbidden,
		uintptr(unsafe.Pointer(&out)),
	)
	if r1 == 0 {
		return "", nil, e1
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(out.pbData)))
	buf := unsafe.Slice(out.pbData, int(out.cbData))
	cp := make([]byte, len(buf))
	copy(cp, buf)
	return "dpapi", cp, nil
}

// unprotect 按算法标记解密。
func unprotect(alg string, data []byte) ([]byte, error) {
	if alg != "dpapi" {
		return nil, errors.New("secrets: 未知加密算法 " + alg)
	}
	if len(data) == 0 {
		return nil, errors.New("secrets: 密文为空")
	}
	in := dataBlob{cbData: uint32(len(data)), pbData: &data[0]}
	var out dataBlob
	r1, _, e1 := procCryptUnprotectData.Call(
		uintptr(unsafe.Pointer(&in)),
		0,
		0,
		0,
		0,
		cryptProtectUIForbidden,
		uintptr(unsafe.Pointer(&out)),
	)
	if r1 == 0 {
		return nil, e1
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(out.pbData)))
	buf := unsafe.Slice(out.pbData, int(out.cbData))
	cp := make([]byte, len(buf))
	copy(cp, buf)
	return cp, nil
}
