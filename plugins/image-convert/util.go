package main

import (
	"encoding/base64"
	"errors"

	sdk "superware/sdk/go"
)

// b64Encode/b64Decode 是插件侧 base64 辅助（控制面二进制承载，M4 C 段）。
func b64Encode(b []byte) string { return base64.StdEncoding.EncodeToString(b) }

func b64Decode(s string) ([]byte, error) { return base64.StdEncoding.DecodeString(s) }

// isPermDenied：gate 权限拒绝（-32005）须原样透传（§13.2；禁止被 ioErr
// 包装成 E_IO——C 段错误码口径：越权 → E_PERMISSION_DENIED）。
func isPermDenied(err error) bool {
	var ee *sdk.Error
	return errors.As(err, &ee) && ee.Code == -32005
}
