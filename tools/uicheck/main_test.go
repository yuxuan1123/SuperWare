// uicheck 单测：七项检查的核心判断函数（纯函数级）+
// 白名单命中/失效逻辑。exec ④⑦ 由 just ui-check 实跑验证（go test 不嵌套 go run）。
package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStripComments(t *testing.T) {
	src := strings.Join([]string{
		"// 行注释 new BrowserWindow",
		"const a = 1 /* 块内 new BrowserWindow */ + 2",
		"/* 跨行",
		"块注释 rgba(0,0,0,1) */",
		"const b = 'x' // 尾注释",
		"const url = 'https://a/b'",
		"", // 空行保持行号
	}, "\n")
	got := stripComments(src)
	// 注释内容剥离
	if strings.Contains(got, "new BrowserWindow") || strings.Contains(got, "rgba(") {
		t.Fatalf("注释内容未剥离: %q", got)
	}
	// 行结构保持（split 行数一致）
	if len(strings.Split(got, "\n")) != len(strings.Split(src, "\n")) {
		t.Fatalf("行结构被破坏: %d vs %d", len(strings.Split(got, "\n")), len(strings.Split(src, "\n")))
	}
	// 非注释内容保留
	for _, keep := range []string{"const a = 1", "+ 2", "const b = 'x'", "const url = 'https://a/b'"} {
		if !strings.Contains(got, keep) {
			t.Fatalf("非注释内容丢失 %q: %q", keep, got)
		}
	}
}

func TestStripCommentsStrings(t *testing.T) {
	// 字符串内 // 保留（URL 等）；转义引号不提前结束字符串
	got := stripComments(`const url = 'https://a/b?x=1' // 尾注释` + "\n" + `const esc = "a\\\"b" /* ok */`)
	if !strings.Contains(got, "const url = 'https://a/b?x=1'") {
		t.Fatalf("字符串内 // 被误剥: %q", got)
	}
	if !strings.Contains(got, `const esc = "a\\\"b"`) {
		t.Fatalf("转义引号处理失败: %q", got)
	}
	if strings.Contains(got, "尾注释") || strings.Contains(got, "ok */") {
		t.Fatalf("注释未剥离: %q", got)
	}
	// 模板字符串内 /* 不吞后续代码
	got = stripComments("const t = `x/*y`\nconst after = 1\n")
	if !strings.Contains(got, "const after = 1") {
		t.Fatalf("模板字符串内 /* 误开块注释: %q", got)
	}
}

func TestBrowserWindowViolations(t *testing.T) {
	// 工厂本文件合法
	if fs := browserWindowViolations("ui/src/main/windows.ts", "const win = new BrowserWindow({})"); len(fs) != 0 {
		t.Fatalf("windows.ts 工厂误报: %v", fs)
	}
	// 测试文件豁免
	if fs := browserWindowViolations("ui/src/main/x.test.ts", "new BrowserWindow()"); len(fs) != 0 {
		t.Fatalf("测试文件未豁免: %v", fs)
	}
	// 他处散写违规
	fs := browserWindowViolations("ui/src/main/foo.ts", "const w = new BrowserWindow({})\n")
	if len(fs) != 1 || fs[0].line != 1 {
		t.Fatalf("散写未检出: %v", fs)
	}
	// 注释内不误报
	if fs := browserWindowViolations("ui/src/main/foo.ts", "// new BrowserWindow 说明\nconst x = 1\n"); len(fs) != 0 {
		t.Fatalf("注释误报: %v", fs)
	}
}

func TestCspFromSource(t *testing.T) {
	// 两行格式（windows.ts 实际写法：const CSP =\n "..."）可提取
	got := cspFromSource("export const CSP =\n  \"default-src 'self'; script-src 'self'\"")
	if got != "default-src 'self'; script-src 'self'" {
		t.Fatalf("两行格式提取失败: %q", got)
	}
	got = cspFromSource(`export const CSP = "default-src 'self'; script-src 'self'"`)
	if got != "default-src 'self'; script-src 'self'" {
		t.Fatalf("单行提取失败: %q", got)
	}
	if got := cspFromSource("export const OTHER = 'x'"); got != "" {
		t.Fatalf("无 CSP 常量应返回空: %q", got)
	}
	// 真实 windows.ts 精确匹配（防止源码漂移后测试失去意义）
	raw, err := os.ReadFile(filepath.Join("..", "..", windowsFactory))
	if err != nil {
		t.Fatalf("读 windows.ts: %v", err)
	}
	if cspFromSource(string(raw)) != cspGolden {
		t.Fatalf("windows.ts CSP 与黄金串不一致（§12.2 禁止漂移）")
	}
}

func TestCspViolations(t *testing.T) {
	// windows.ts 本身注入点合法
	if fs := cspViolations("ui/src/main/windows.ts", "'Content-Security-Policy': [CSP]"); len(fs) != 0 {
		t.Fatalf("windows.ts 误报: %v", fs)
	}
	// 他处散写违规
	fs := cspViolations("ui/src/main/foo.ts", "win.webContents.setCsp('default-src none')\n")
	if len(fs) != 1 {
		t.Fatalf("CSP 散写未检出: %v", fs)
	}
	// 注释不误报
	if fs := cspViolations("ui/src/main/foo.ts", "// 见 default-src 说明\n"); len(fs) != 0 {
		t.Fatalf("注释误报: %v", fs)
	}
}

func TestLineViolations(t *testing.T) {
	big := strings.Repeat("x\n", 501)
	if fs := lineViolations("ui/src/foo.ts", big); len(fs) != 1 {
		t.Fatalf("超限未检出: %v", fs)
	}
	ok := strings.Repeat("x\n", 499)
	if fs := lineViolations("ui/src/foo.ts", ok); len(fs) != 0 {
		t.Fatalf("500 行内误报: %v", fs)
	}
	// 测试/生成物/白名单豁免
	if fs := lineViolations("ui/src/foo.test.ts", big); len(fs) != 0 {
		t.Fatalf("测试文件未豁免: %v", fs)
	}
	if fs := lineViolations("ui/src/renderer/generated/x.ts", big); len(fs) != 0 {
		t.Fatalf("生成物未豁免: %v", fs)
	}
	// M3 A 段后：kernel/** 零豁免，超限同样检出
	if fs := lineViolations("kernel/internal/lifecycle/manager.go", big); len(fs) != 1 {
		t.Fatalf("kernel 超限未检出（A 段后白名单清零）: %v", fs)
	}
}

func TestColorViolations(t *testing.T) {
	// tokens.ts 生成物豁免
	if fs := colorViolations("ui/src/design/tokens.ts", "celadon: '#4a6b73'"); len(fs) != 0 {
		t.Fatalf("tokens.ts 未豁免: %v", fs)
	}
	// 行级白名单命中
	if fs := colorViolations("ui/src/main/tray.ts", strings.Repeat("\n", 22)+"'<circle fill=\"#3F7E75\"/>'\n"); len(fs) != 0 {
		t.Fatalf("tray 行级白名单未生效: %v", fs)
	}
	// TS hex/rgba 违规
	fs := colorViolations("ui/src/renderer/src/X.tsx", "const c = '#fff'\n")
	if len(fs) != 1 {
		t.Fatalf("hex 散写未检出: %v", fs)
	}
	fs = colorViolations("ui/src/renderer/src/X.tsx", "const c = 'rgba(0,0,0,.5)'\n")
	if len(fs) != 1 {
		t.Fatalf("rgba 散写未检出: %v", fs)
	}
	// 字号散写
	if fs := colorViolations("ui/src/renderer/src/X.tsx", "style={{ fontSize: 14 }}\n"); len(fs) != 1 {
		t.Fatalf("fontSize 散写未检出: %v", fs)
	}
	if fs := colorViolations("ui/src/design/x.css", "font-size: 14px;\n"); len(fs) != 1 {
		t.Fatalf("font-size 散写未检出: %v", fs)
	}
	// CSS #id 选择器不误报
	if fs := colorViolations("ui/src/design/x.css", "#app { display:flex; }\n"); len(fs) != 0 {
		t.Fatalf("#id 选择器误报: %v", fs)
	}
	// var() 令牌引用合法
	if fs := colorViolations("ui/src/design/x.css", "color: var(--ink);\n"); len(fs) != 0 {
		t.Fatalf("var 引用误报: %v", fs)
	}
	// 注释不误报
	if fs := colorViolations("ui/src/renderer/src/X.tsx", "// 占位色 #fff\n"); len(fs) != 0 {
		t.Fatalf("注释误报: %v", fs)
	}
}

func TestTokenViolationsUi(t *testing.T) {
	// frame.ts 签发点合法
	if fs := tokenViolationsUi("ui/src/main/frame.ts", "const t = randomBytes(24).toString('hex')\n"); len(fs) != 0 {
		t.Fatalf("frame.ts 签发点误报: %v", fs)
	}
	// 他处 randomBytes 违规
	fs := tokenViolationsUi("ui/src/main/foo.ts", "randomBytes(24)\n")
	if len(fs) != 1 {
		t.Fatalf("randomBytes 散用未检出: %v", fs)
	}
	// OCT_CHANNEL_TOKEN 出现违规（含注释？注释已剥离，注释出现不误报）
	if fs := tokenViolationsUi("ui/src/main/foo.ts", "// OCT_CHANNEL_TOKEN 说明\n"); len(fs) != 0 {
		t.Fatalf("注释误报: %v", fs)
	}
	if fs := tokenViolationsUi("ui/src/main/foo.ts", "process.env['OCT_CHANNEL_TOKEN']\n"); len(fs) != 1 {
		t.Fatalf("OCT_CHANNEL_TOKEN 未检出: %v", fs)
	}
	// 长 hex 字面量违规
	fs = tokenViolationsUi("ui/src/main/foo.ts", `const t = "`+strings.Repeat("a", 48)+`"`+"\n")
	if len(fs) != 1 {
		t.Fatalf("长 hex token 未检出: %v", fs)
	}
	// 测试文件豁免
	if fs := tokenViolationsUi("ui/src/main/kernel.test.ts", `const t = "`+strings.Repeat("a", 64)+`"`); len(fs) != 0 {
		t.Fatalf("测试文件未豁免: %v", fs)
	}
}

func TestTokenViolationsGo(t *testing.T) {
	// 内核注入点合法（M3 A 段起注入逻辑在 proc.go）
	if fs := tokenViolationsGo("kernel/internal/lifecycle/proc.go", `"OCT_CHANNEL_TOKEN="+p.token`); len(fs) != 0 {
		t.Fatalf("proc.go 注入点误报: %v", fs)
	}
	// 他处违规
	fs := tokenViolationsGo("kernel/internal/ipc/server.go", `os.Getenv("OCT_CHANNEL_TOKEN")`)
	if len(fs) != 1 {
		t.Fatalf("Go 侧散用未检出: %v", fs)
	}
}
