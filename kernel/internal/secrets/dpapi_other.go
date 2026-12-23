//go:build !windows

package secrets

import "errors"

// 非 Windows 平台（CI 为 windows-latest，本文件仅本地 Linux/macOS 开发用）：
// 无 DPAPI，降级为明文 base64 存储并在算法标记中写 "plain"。
// 这是明确的降级口径，不是等价实现——生产分发仅面向 Windows（§13.3）。

func protect(plain []byte) (string, []byte, error) {
	if len(plain) == 0 {
		return "", nil, errors.New("secrets: 凭据值不能为空")
	}
	return "plain", plain, nil
}

func unprotect(alg string, data []byte) ([]byte, error) {
	if alg != "plain" {
		return nil, errors.New("secrets: 非 Windows 平台无法解密 " + alg + " 凭据（DPAPI 仅 Windows 可用）")
	}
	return data, nil
}
