// graphplug：M3 B 段转化域 fixture（§10）——同一源码按 exe 名扮演三个插件：
//
//	graph-md2docx.exe   → 插件 conv.md2docx：md→docx（cacheable，load_mode=lazy）
//	graph-docx2pdf.exe  → 插件 conv.docx2pdf：docx→pdf（lazy；GRAPH_FAIL=1 时
//	                      convert 直接 exit(1)，供失败路径 data.hop 用例）
//	graph-direct.exe    → 插件 conv.md2pdf-direct：md→pdf 直连（costMs 5000，
//	                      让 Dijkstra 选两跳 1050 而非直连，验证路径最短）
//
// 全部协议细节由官方 SDK 承担（M1 §11.4）；本文件零协议帧。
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
			if role == "docx2pdf" && strings.TrimSpace(os.Getenv("GRAPH_FAIL")) == "1" {
				os.Exit(1) // 失败路径用例：中跳崩溃 → data.hop 指向本插件
			}
			switch role {
			case "md2docx":
				return map[string]any{"out": "docx:" + p.Text}, nil
			case "docx2pdf":
				return map[string]any{"out": "pdf:" + p.Text}, nil
			default: // direct
				return map[string]any{"out": "direct:" + p.Text}, nil
			}
		},
	}, sdk.MainOpts{})
}

// roleOf 按 exe 名取角色（graph-md2docx.exe → md2docx）。
func roleOf(exeName string) string {
	switch {
	case strings.HasPrefix(exeName, "graph-md2docx"):
		return "md2docx"
	case strings.HasPrefix(exeName, "graph-docx2pdf"):
		return "docx2pdf"
	default:
		return "direct"
	}
}
