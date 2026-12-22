package emit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"

	"superware/tools/protogen/internal/gen"
	"superware/tools/protogen/internal/load"
)

// ReferenceDoc 渲染 docs/REFERENCE.md（方法/事件/帧/错误码四张表）。
func ReferenceDoc(w io.Writer, errs *load.Errors, rpc *load.RPC) error {
	var buf bytes.Buffer
	buf.WriteString("# REFERENCE — 生成物（勿手改）\n\n")
	buf.WriteString("> 由 `just gen`（tools/protogen）从 `schema/rpc.schema.json` + `schema/errors.json` 生成。\n")
	fmt.Fprintf(&buf, "> 协议版本：%d　方法：%d　事件：%d　错误码：%d（含无数字码诊断码 %d）\n\n",
		rpc.ProtocolVersion, len(rpc.Methods), len(rpc.Events), len(errs.Codes), len(errs.DiagOnly))

	// ---- 方法表 ----
	buf.WriteString("## 方法（§5.6 宿主→内核；§5.6.2 插件↔内核）\n\n")
	buf.WriteString("| 方法 | 方向 | 参数要点 | 结果要点 | 可返回错误 | 出处 |\n|---|---|---|---|---|---|\n")
	for _, name := range gen.SortedMethodNames(rpc) {
		m := rpc.Methods[name]
		errsCell := "—"
		if len(m.Errors) > 0 {
			errsCell = strings.Join(m.Errors, ", ")
		}
		summary := m.Summary
		if summary == "" {
			summary = "—"
		}
		fmt.Fprintf(&buf, "| `%s` | %s | %s | %s | %s | %s |\n",
			name, m.Direction, summarizeSchema(m.Params), summarizeSchema(m.Result), errsCell, m.Ref)
	}

	// ---- 事件表 ----
	keys := make([]string, 0, len(rpc.Events))
	for k := range rpc.Events {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	buf.WriteString("\n## 事件（§5.7）\n\n")
	buf.WriteString("| 事件 | data 要点 | 出处 |\n|---|---|---|\n")
	for _, k := range keys {
		e := rpc.Events[k]
		fmt.Fprintf(&buf, "| `%s` | %s | %s |\n", k, summarizeSchema(e.Data), e.Ref)
	}

	// ---- 帧表 ----
	frameKeys := make([]string, 0, len(rpc.Frames))
	for k := range rpc.Frames {
		frameKeys = append(frameKeys, k)
	}
	sort.Strings(frameKeys)
	buf.WriteString("\n## 帧信封（§5.6.1；统一 jsonrpc:\"2.0\"，请求/响应有 id，通知/事件无 id）\n\n")
	buf.WriteString("| 帧 | 要点 |\n|---|---|\n")
	for _, k := range frameKeys {
		fmt.Fprintf(&buf, "| `%s` | %s |\n", k, summarizeSchema(rpc.Frames[k]))
	}

	// ---- 错误码表 ----
	codes := make([]load.ErrorCode, len(errs.Codes))
	copy(codes, errs.Codes)
	sort.Slice(codes, func(i, j int) bool { return codes[i].Code < codes[j].Code })
	buf.WriteString("\n## 错误码（§5.8，真源 schema/errors.json）\n\n")
	buf.WriteString("| 数字码 | 诊断码 | 含义 | 处置 | 出处 |\n|---|---|---|---|---|\n")
	for _, c := range codes {
		fmt.Fprintf(&buf, "| %d | `%s` | %s | %s | %s |\n", c.Code, c.Diag, c.Message, c.Handle, c.Ref)
	}
	if len(errs.DiagOnly) > 0 {
		buf.WriteString("\n### 无数字码诊断码（§5.8 诊断码全集：仅用于事件/停因/日志）\n\n")
		buf.WriteString("| 诊断码 | 用途 | 级别 | 出处 |\n|---|---|---|---|\n")
		for _, d := range errs.DiagOnly {
			fmt.Fprintf(&buf, "| `%s` | %s | %s | %s |\n", d.Diag, d.Purpose, d.Level, d.Ref)
		}
	}
	if len(errs.Rules) > 0 {
		buf.WriteString("\n### 规则（机器可校验）\n\n")
		for _, r := range errs.Rules {
			fmt.Fprintf(&buf, "- %s\n", r)
		}
	}

	// ---- octctl 子命令（§14；M5 段 C）----
	buf.WriteString("\n## octctl 子命令（§14；M5 段 C）\n\n")
	buf.WriteString("| 子命令 | 用法 | 说明 |\n|---|---|---|\n")
	for _, c := range []struct{ name, usage, desc string }{
		{"init", "octctl init <id> [--dir <目录>] [--kind app|tool] [--type node|python] [--name <展示名>] [--force] [--json]",
			"生成 2.0 插件脚手架（manifest + 入口 + SDK 副本 + ui/index.html + harness 用例模板），产物直接通过 validate --release"},
		{"validate", "octctl validate <manifest.json|插件目录>... [--json] [--release] / --batch <plugins-root>",
			"§7.4 加载期/发布期静态校验（内核共享 validate 包）"},
		{"dev", "octctl dev <插件目录> [--octd <路径>] [--root <目录>] [--call <method>] [--params <json>] [--watch] [--timeout 30s] [--keep] [--json]",
			"装到临时 OCT_ROOT 并起 octd 握手（可选 plugin.call 冒烟）；--watch 监听改动自动重装重连"},
		{"pack", "octctl pack <插件目录> [-o 输出.octx] [--json]",
			"打 .octx 分发包（docs/SPEC-OCTX.md）"},
		{"pack-all", "octctl pack-all <plugins-root> [--out-dir build/dist] [--json]",
			"批量打 .octx（产物 <id>-<version>.octx）"},
		{"graph", "octctl graph <plugins-root> [--mermaid] [--path from,to]",
			"转化域图视图（§10.1）"},
		{"migrate", "octctl migrate <1.0-plugin-dir> [-o <输出目录>] [--kind app|tool|overlay] [--force] [--json]",
			"1.0 manifest/目录 → 2.0 结构（只做结构迁移，不搬用户数据），产物跑 validate --release"},
	} {
		fmt.Fprintf(&buf, "| `%s` | `%s` | %s |\n", c.name, c.usage, c.desc)
	}
	buf.WriteString("\nexit code：0 = 成功 / 全部通过；1 = 存在 error 级发现或执行失败；2 = 用法错误。各子命令 `--help` 输出用法与选项。\n")

	_, err := w.Write(buf.Bytes())
	return err
}

// summarizeSchema 输出紧凑的 schema 要点（用于 REFERENCE 表格）。
func summarizeSchema(raw json.RawMessage) string {
	if len(raw) == 0 {
		return "任意"
	}
	var n struct {
		Ref                  string                     `json:"$ref"`
		Type                 json.RawMessage            `json:"type"`
		Enum                 []json.RawMessage          `json:"enum"`
		Properties           map[string]json.RawMessage `json:"properties"`
		Required             []string                   `json:"required"`
		Items                json.RawMessage            `json:"items"`
		Description          string                     `json:"description"`
		AdditionalProperties json.RawMessage            `json:"additionalProperties"`
	}
	if err := json.Unmarshal(raw, &n); err != nil {
		return "（非法 schema）"
	}
	if n.Ref != "" {
		return strings.TrimPrefix(n.Ref, "#/defs/")
	}
	if n.Properties != nil {
		required := map[string]bool{}
		for _, r := range n.Required {
			required[r] = true
		}
		keys := make([]string, 0, len(n.Properties))
		for k := range n.Properties {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var parts []string
		for _, k := range keys {
			if required[k] {
				parts = append(parts, k)
			} else {
				parts = append(parts, k+"?")
			}
		}
		if bytes.Equal(bytes.TrimSpace(n.AdditionalProperties), []byte("true")) {
			parts = append(parts, "…")
		}
		return strings.Join(parts, ", ")
	}
	switch typeWordRaw(n.Type) {
	case "array":
		return "[" + summarizeSchema(n.Items) + "]"
	case "string":
		if len(n.Enum) > 0 {
			vals := make([]string, len(n.Enum))
			for i, v := range n.Enum {
				var s string
				_ = json.Unmarshal(v, &s)
				vals[i] = s
			}
			return strings.Join(vals, "|")
		}
		return "string"
	case "integer":
		return "integer"
	case "number":
		return "number"
	case "boolean":
		return "boolean"
	case "object":
		return "object(任意)"
	}
	return "任意"
}

func typeWordRaw(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	return ""
}
