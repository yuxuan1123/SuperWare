// gwplug：M4 E 段 capability-gateway 用例的 provider fixture（§16.2）——
// 同一源码按 exe 名扮演四个 provider 插件：
//
//	gw-ocr-primary.exe    → gw-ocr-primary：ocr 默认 provider；GW_FAIL=1 时
//	                        convert 直接 exit(1)（降级链失败首跳）
//	gw-ocr-fallback.exe   → gw-ocr-fallback：ocr 降级 provider（正常返回）
//	gw-trans-provider.exe → gw-trans-provider：translate provider（正常返回）
//	gw-io-err.exe         → gw-io-err：translate 业务错误 provider（convert
//	                        返回 E_IO，验证「业务错误不降级」）
//
// 全部协议细节由官方 SDK 承担（§11.4）；本文件零协议帧。
package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	sdk "superware/sdk/go"
)

func main() {
	role := roleOf(filepath.Base(os.Args[0]))
	sdk.Main(map[string]sdk.Handler{
		"convert": func(params json.RawMessage, _ *sdk.Channel) (any, error) {
			var p struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(params, &p)
			if role == "ocr-primary" && strings.TrimSpace(os.Getenv("GW_FAIL")) == "1" {
				os.Exit(1) // 降级用例：首选 provider 崩溃 → 次选成功
			}
			switch role {
			case "ocr-primary":
				return map[string]any{"ok": true, "provider": "gw-ocr-primary", "text": "OCR:" + p.Text}, nil
			case "ocr-fallback":
				return map[string]any{"ok": true, "provider": "gw-ocr-fallback", "text": "OCR-FB:" + p.Text}, nil
			case "trans":
				return map[string]any{"ok": true, "provider": "gw-trans-provider", "text": "TR:" + p.Text}, nil
			default: // io-err：业务错误（E_IO），不触发降级
				return nil, &sdk.Error{Code: -32010, Message: "gw-io-err: 模拟 IO 失败",
					Data: &sdk.ErrorData{Diag: "E_IO"}}
			}
		},
		"status": func(_ json.RawMessage, _ *sdk.Channel) (any, error) {
			return map[string]any{"ok": true, "role": role}, nil
		},
	}, sdk.MainOpts{})
}

// roleOf 按 exe 名取角色。
func roleOf(exeName string) string {
	switch {
	case strings.HasPrefix(exeName, "gw-ocr-primary"):
		return "ocr-primary"
	case strings.HasPrefix(exeName, "gw-ocr-fallback"):
		return "ocr-fallback"
	case strings.HasPrefix(exeName, "gw-trans-provider"):
		return "trans"
	default:
		return "io-err"
	}
}
