// Command uicheck：H 段 UI 静态检查单一入口（PLAN-M2 §8 / §12.15 / §18 M2 验收行）。
//
// 七项检查（任一失败 exit 1；全过 exit 0）：
//
//  1. browser-window   §12.2 MUST：禁散写 new BrowserWindow（唯一窗口工厂 windows.ts）。
//  2. csp-exact        §12.2：windows.ts 的 CSP 常量与文档原串精确一致；CSP 头/指令不得散写。
//  3. line-limit       §12.1 每文件 <500 行：ui/** + kernel/**（测试/生成物豁免，见下）。
//  4. sections-derived §12.4 末行：sections-derived.ts 与 sections.ts 一致（exec sectionsgen check）。
//  5. color-font       §12.15/§12.6 U1：令牌白名单外禁色值字面量（#hex/rgba/hsla）与字号散写。
//  6. token-placement  HANDOFF §1 三 token 分置：randomBytes 仅 frame.ts；OCT_CHANNEL_TOKEN
//     仅内核 lifecycle/proc.go（spawn 注入）；UI 侧无长 hex token 字面量。
//  7. icon-spec        §12.13：69 枚图标与 icongen 单源一致 + 24×24/1.5px/无 fill（exec icongen check）。
//
// 设计说明（文档外扩展，PLAN-M2 §8 授权）：
//   - TS 检查用文本/正则近似（去注释后扫描），不做 AST——与 §8 文件清单一致。
//   - ④⑦ 复用既有生成器 check 命令（sectionsgen/icongen），避免双份逻辑漂移。
//   - 白名单全部显式列出并逐条注释；**行级白名单（文件+行号）在源码改动后需同步本表**。
//   - 工作目录必须是仓库根（anchors 校验）。
package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// §12.2 CSP 原串（含 B 段裁决增补的 frame-src；与 windows.test.ts 精确匹配同一字符串）。
const cspGolden = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; connect-src ws://127.0.0.1:*; frame-src http://127.0.0.1:*"

// 窗口工厂唯一出口（§12.2 MUST 白名单）。
const windowsFactory = "ui/src/main/windows.ts"

// 三 token 分置白名单（HANDOFF §1）：
//   - 会话子 token 签发点（crypto.randomBytes）：frame.ts。
//   - 插件握手 token（OCT_CHANNEL_TOKEN）：Go 内核 spawn 注入点（唯一；
//     M3 A 段起在 proc.go——原 plugin.go 拆分后注入逻辑迁至该文件）。
const sessionTokenIssuer = "ui/src/main/frame.ts"
const channelTokenInjector = "kernel/internal/lifecycle/proc.go"

// lineLimitAllow 行数检查豁免（§12.1 每文件 <500 行；PLAN-M2 §8 白名单规则：
// 测试文件/生成物逐案豁免并注释）。M3 A 段拆分后 manager.go/plugin.go 已回落
// <500 行，豁免清零——全仓零豁免，白名单保留为空壳（测试文件/生成物走通用豁免）。
var lineLimitAllow = map[string]string{}

// colorAllowFiles 色值/字号检查文件级豁免：
//   - tokens.ts：tokengen 生成物（色值字面量即令牌定义本身）。
//   - 测试文件（isTestFile）与 generated/**（isGenerated）统一豁免（见通用规则）。
var colorAllowFiles = []string{
	"ui/src/design/tokens.ts",
}

// colorAllowLines 色值检查行级豁免（文件 → 行号 → 理由）：
//   - tray.ts L23：托盘图标加载失败时的占位圆点（数据图，正式图标在 resources/logo/；
//     主进程无 CSS 变量可用，占位色固定 §12.8 celadon #3F7E75）。
//   - windows.ts L116：主窗 backgroundColor（BrowserWindow 原生属性，无法引用 CSS 变量；
//     与令牌 paper（浅色 #f3ecdd）/paper 暗色（#1f1c17）对齐的固定底色）。
//     （U-1 raiseWindow 注释插入后行号由 L93 移至 L116，豁免同步更新。）
var colorAllowLines = map[string]map[int]string{
	"ui/src/main/tray.ts": {
		23: "托盘占位圆点（正式图标缺失时的防御回落，§12.8 celadon）",
	},
	"ui/src/main/windows.ts": {
		116: "主窗 backgroundColor（BrowserWindow 原生属性，与令牌 paper 对齐）",
	},
}

type finding struct {
	file string
	line int
	msg  string
}

func (f finding) String() string {
	if f.line > 0 {
		return fmt.Sprintf("%s:%d: %s", f.file, f.line, f.msg)
	}
	return fmt.Sprintf("%s: %s", f.file, f.msg)
}

// ---- 通用工具 ----

// stripComments 剥离 // 与 /* */ 注释（保留换行结构，行号对齐）。
// 字符串（'"/`）内的注释标记不剥离；模板字符串按普通字符串处理（保守：
// 不解析 ${} 内插）。注释位置替换为空格，行结构不变。
func stripComments(src string) string {
	var out strings.Builder
	out.Grow(len(src))
	inLine := false
	inBlock := false
	inStr := byte(0)
	esc := false
	for i := 0; i < len(src); i++ {
		c := src[i]
		n := byte(0)
		if i+1 < len(src) {
			n = src[i+1]
		}
		if inLine {
			if c == '\n' {
				inLine = false
				out.WriteByte('\n')
			} else {
				out.WriteByte(' ')
			}
			continue
		}
		if inBlock {
			if c == '*' && n == '/' {
				inBlock = false
				out.WriteString("  ")
				i++
			} else if c == '\n' {
				out.WriteByte('\n')
			} else {
				out.WriteByte(' ')
			}
			continue
		}
		if inStr != 0 {
			if esc {
				esc = false
			} else if c == '\\' {
				esc = true
			} else if c == inStr {
				inStr = 0
			}
			out.WriteByte(c)
			continue
		}
		if c == '\'' || c == '"' || c == '`' {
			inStr = c
			out.WriteByte(c)
			continue
		}
		if c == '/' && n == '/' {
			inLine = true
			out.WriteString("  ")
			i++
			continue
		}
		if c == '/' && n == '*' {
			inBlock = true
			out.WriteString("  ")
			i++
			continue
		}
		out.WriteByte(c)
	}
	return out.String()
}

// skipDir 决定 walk 是否跳过目录（构建产物/依赖/仓库元数据）。
func skipDir(name string) bool {
	switch name {
	case "node_modules", "out", "dist", ".git", "build", "coverage":
		return true
	}
	return false
}

// scanFiles 递归扫描 root 下指定扩展名文件；对每个文件按行调用 visit。
func scanFiles(root string, exts map[string]bool, visit func(rel, content string) []finding) []finding {
	var out []finding
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if skipDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !exts[strings.ToLower(filepath.Ext(p))] {
			return nil
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			out = append(out, finding{file: p, msg: fmt.Sprintf("读取失败: %v", err)})
			return nil
		}
		rel := filepath.ToSlash(p)
		out = append(out, visit(rel, string(raw))...)
		return nil
	})
	sort.Slice(out, func(i, j int) bool {
		if out[i].file != out[j].file {
			return out[i].file < out[j].file
		}
		return out[i].line < out[j].line
	})
	return out
}

func isTestFile(rel string) bool {
	return strings.HasSuffix(rel, ".test.ts") || strings.HasSuffix(rel, ".test.tsx") ||
		strings.HasSuffix(rel, "_test.go") || strings.Contains(rel, "/test/")
}

func isGenerated(rel string) bool {
	// 生成物统一豁免（PLAN-M2 §8 白名单规则：测试文件/生成物逐案豁免并注释）。
	// M4 C 段起 kernel/pkg/protocol/generated.go 超 500 行（protogen 生成，
	// 手改即被 gen 漂移检查拦下），按文件名补入判定。
	return strings.Contains(rel, "/generated/") || rel == "ui/src/design/tokens.ts" ||
		strings.HasSuffix(rel, "generated.go")
}

// ---- 检查 ①：禁散写 new BrowserWindow ----

func browserWindowViolations(rel, content string) []finding {
	if rel == windowsFactory || isTestFile(rel) {
		return nil
	}
	body := stripComments(content)
	var fs []finding
	for i, line := range strings.Split(body, "\n") {
		if strings.Contains(line, "new BrowserWindow") {
			fs = append(fs, finding{rel, i + 1, "散写 new BrowserWindow（§12.2 MUST：窗口必须经 createWindow 工厂）"})
		}
	}
	return fs
}

func checkBrowserWindow() []finding {
	return scanFiles("ui/src", map[string]bool{".ts": true, ".tsx": true}, browserWindowViolations)
}

// ---- 检查 ②：CSP 精确匹配 ----

var cspExtractRe = regexp.MustCompile(`export const CSP\s*=\s*"([^"]*)"`)

// cspFromSource 提取 windows.ts 的 CSP 常量（找不到返回空串）。
func cspFromSource(content string) string {
	m := cspExtractRe.FindSubmatch([]byte(content))
	if m == nil {
		return ""
	}
	return string(m[1])
}

func cspViolations(rel, content string) []finding {
	if rel == windowsFactory || isTestFile(rel) {
		return nil
	}
	body := stripComments(content)
	var fs []finding
	for i, line := range strings.Split(body, "\n") {
		if strings.Contains(line, "default-src") || strings.Contains(line, "Content-Security-Policy") {
			fs = append(fs, finding{rel, i + 1, "CSP 散写（§12.2：CSP 字符串只在 windows.ts 维护）"})
		}
	}
	return fs
}

func checkCsp() []finding {
	var out []finding
	raw, err := os.ReadFile(windowsFactory)
	if err != nil {
		return append(out, finding{file: windowsFactory, msg: fmt.Sprintf("读取失败: %v", err)})
	}
	got := cspFromSource(string(raw))
	if got == "" {
		return append(out, finding{file: windowsFactory, msg: "未找到 export const CSP 常量（§12.2 CSP 只在本文件维护）"})
	}
	if got != cspGolden {
		return append(out, finding{file: windowsFactory, msg: "CSP 与 §12.2 原串不一致（精确匹配失败，禁止漂移）"})
	}
	out = append(out, scanFiles("ui/src", map[string]bool{".ts": true, ".tsx": true}, cspViolations)...)
	return out
}

// ---- 检查 ③：行数扫描 ----

const lineLimit = 500

func lineViolations(rel, content string) []finding {
	if isTestFile(rel) || isGenerated(rel) {
		return nil
	}
	if _, ok := lineLimitAllow[rel]; ok {
		return nil
	}
	n := strings.Count(content, "\n") + 1
	if n > lineLimit {
		return []finding{{file: rel, msg: fmt.Sprintf("%d 行 > %d 行（§12.1 每文件 <500 行；白名单见 uicheck lineLimitAllow）", n, lineLimit)}}
	}
	return nil
}

func checkLineLimit() []finding {
	var out []finding
	out = append(out, scanFiles("ui", map[string]bool{".ts": true, ".tsx": true, ".css": true}, lineViolations)...)
	out = append(out, scanFiles("kernel", map[string]bool{".go": true}, lineViolations)...)
	return out
}

// ---- 检查 ⑤：色值/字号散写 ----

var (
	hexTsRe   = regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b`)
	hexCssRe  = regexp.MustCompile(`#[0-9a-fA-F]{6,8}\b|#[0-9a-fA-F]{3}\b`)
	funcRe    = regexp.MustCompile(`rgba?\(|hsla?\(`)
	fontCssRe = regexp.MustCompile(`font-size\s*:\s*\d`)
	fontTsRe  = regexp.MustCompile(`fontSize\s*:\s*['"]?\d`)
	// CSS 的 #id 选择器（如 #app）会被 3 位 hex 规则误伤：纯字母串不判色值。
	hexIdRe = regexp.MustCompile(`#[a-fA-F][a-zA-Z]{2,7}\b`)
)

func colorAllowedFile(rel string) bool {
	for _, a := range colorAllowFiles {
		if rel == a {
			return true
		}
	}
	return isTestFile(rel) || isGenerated(rel)
}

func colorViolations(rel, content string) []finding {
	if colorAllowedFile(rel) {
		return nil
	}
	allowLines := colorAllowLines[rel]
	isCss := strings.HasSuffix(rel, ".css")
	body := stripComments(content)
	var fs []finding
	for i, line := range strings.Split(body, "\n") {
		lineNo := i + 1
		if reason, ok := allowLines[lineNo]; ok {
			_ = reason // 白名单理由见 colorAllowLines 注释
			continue
		}
		if isCss {
			if hexIdRe.MatchString(line) {
				continue // #id 选择器
			}
			if hexCssRe.MatchString(line) {
				fs = append(fs, finding{rel, lineNo, "色值字面量（§12.6 U1：只允许令牌引用）"})
				continue
			}
		} else if hexTsRe.MatchString(line) {
			fs = append(fs, finding{rel, lineNo, "色值字面量（§12.6 U1：只允许令牌引用）"})
			continue
		}
		if funcRe.MatchString(line) {
			fs = append(fs, finding{rel, lineNo, "色值字面量（§12.6 U1：只允许令牌引用）"})
			continue
		}
		if fontCssRe.MatchString(line) || fontTsRe.MatchString(line) {
			fs = append(fs, finding{rel, lineNo, "字号散写（§12.15：字号只允许令牌引用）"})
		}
	}
	return fs
}

func checkColorFont() []finding {
	return scanFiles("ui/src", map[string]bool{".ts": true, ".tsx": true, ".css": true}, colorViolations)
}

// ---- 检查 ⑥：三 token 分置 ----

var longHexRe = regexp.MustCompile(`['"][0-9a-fA-F]{48,}['"]`)

func tokenViolationsUi(rel, content string) []finding {
	if isTestFile(rel) {
		return nil
	}
	body := stripComments(content)
	var fs []finding
	for i, line := range strings.Split(body, "\n") {
		lineNo := i + 1
		if strings.Contains(line, "randomBytes") && rel != sessionTokenIssuer {
			fs = append(fs, finding{rel, lineNo, "randomBytes 调用（HANDOFF §1：会话子 token 仅 frame.ts 签发）"})
		}
		if strings.Contains(line, "OCT_CHANNEL_TOKEN") {
			fs = append(fs, finding{rel, lineNo, "OCT_CHANNEL_TOKEN 字面量（插件握手 token 仅内核 spawn 注入，宿主不接触）"})
		}
		if longHexRe.MatchString(line) {
			fs = append(fs, finding{rel, lineNo, "长 hex token 字面量（token 运行时生成/注入，禁止落源码）"})
		}
	}
	return fs
}

func tokenViolationsGo(rel, content string) []finding {
	if rel == channelTokenInjector {
		return nil
	}
	var fs []finding
	for i, line := range strings.Split(content, "\n") {
		if strings.Contains(line, "OCT_CHANNEL_TOKEN") {
			fs = append(fs, finding{rel, i + 1, "OCT_CHANNEL_TOKEN 出现（仅 lifecycle/plugin.go spawn 注入点允许）"})
		}
	}
	return fs
}

func checkTokenPlacement() []finding {
	var out []finding
	out = append(out, scanFiles("ui/src", map[string]bool{".ts": true, ".tsx": true}, tokenViolationsUi)...)
	out = append(out, scanFiles("kernel", map[string]bool{".go": true}, tokenViolationsGo)...)
	return out
}

// ---- 检查 ④⑦：exec 生成器 check ----

func execGenCheck(tool, arg string) (string, bool) {
	cmd := exec.Command("go", "run", "./tools/"+tool, arg)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	return buf.String(), err == nil
}

// ---- 主流程 ----

type item struct {
	name string
	run  func() []finding
}

func main() {
	// 锚点校验：必须在仓库根执行。
	for _, anchor := range []string{"ui/src", "kernel", "tools/sectionsgen", "tools/icongen"} {
		if _, err := os.Stat(anchor); err != nil {
			fmt.Fprintf(os.Stderr, "uicheck: 锚点缺失 %s——请在仓库根执行（just ui-check）\n", anchor)
			os.Exit(2)
		}
	}

	failed := 0
	runItem := func(it item) {
		fs := it.run()
		if len(fs) == 0 {
			fmt.Printf("[ok] %-16s\n", it.name)
			return
		}
		failed++
		fmt.Printf("[FAIL] %-16s %d 处违规\n", it.name, len(fs))
		for _, f := range fs {
			fmt.Printf("        %s\n", f.String())
		}
	}
	runExec := func(name string) {
		out, ok := execGenCheck(strings.TrimPrefix(name, "exec:"), "check")
		if ok {
			first := strings.TrimSpace(out)
			if i := strings.IndexByte(first, '\n'); i > 0 {
				first = first[:i]
			}
			fmt.Printf("[ok] %-16s %s\n", name, first)
			return
		}
		failed++
		fmt.Printf("[FAIL] %-16s %s\n", name, strings.TrimSpace(out))
	}

	runItem(item{name: "browser-window", run: checkBrowserWindow})
	runItem(item{name: "csp-exact", run: checkCsp})
	runItem(item{name: "line-limit", run: checkLineLimit})
	runExec("exec:sectionsgen")
	runItem(item{name: "color-font", run: checkColorFont})
	runItem(item{name: "token-placement", run: checkTokenPlacement})
	runExec("exec:icongen")

	if failed > 0 {
		fmt.Fprintf(os.Stderr, "\nuicheck: %d 项失败（§12.15 机器可查 + §18 M2 验收行阻断）\n", failed)
		os.Exit(1)
	}
	fmt.Println("\nuicheck: 7/7 全绿")
}
