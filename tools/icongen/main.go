// icongen：图标集生成器（§12.13；M2 G 段）。
//
// 69 枚图标单源：本文件 iconBodies 表 → resources/icons/<name>.svg。
// 规格（§12.13 MUST）：24×24 viewBox、1.5px 描边、stroke=currentColor
// （随文字变色）、无内嵌 fill 色（仅 fill="none"）。
// 清单为文档外扩展（§12.13 只给命名示例未给完整清单，PROBLEMS.md 登记）：
// 窗口控制 4 + 侧栏 5 + 设置导航 12（A–L 面板一一对应，用户确认命名）+
// 通用 20 + 工具域 28。命名语义化短横线；新增图标先查重命名。
//
// 用法：icongen all（全量写出）/ icongen check（与磁盘比对，幂等校验）。
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// icon 定义：name → 24×24 视图内描边体（stroke 层内容）。
type icon struct {
	name string
	body string
}

// iconBodies 是全部 69 枚图标的单源清单。
var iconBodies = []icon{
	// —— 窗口控制 4（§12.9 titlebar）——
	{"minimize", `<path d="M5 12h14"/>`},
	{"tray", `<rect x="4" y="14.5" width="16" height="6" rx="1.5"/><path d="M12 3.5v10M8.5 10L12 13.5 15.5 10"/>`},
	{"maximize", `<rect x="5.5" y="5.5" width="13" height="13" rx="1.5"/>`},
	{"close", `<path d="M6 6l12 12M18 6L6 18"/>`},
	// —— 侧栏 5（§12.9）——
	{"layout-sidebar-left-collapse", `<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M9.5 4v16M13.5 10.5L11 12l2.5 1.5"/>`},
	{"search", `<circle cx="11" cy="11" r="6.5"/><path d="M15.8 15.8L20.5 20.5"/>`},
	{"settings", `<circle cx="12" cy="12" r="3.2"/><path d="M12 2.8v2.4M12 18.8v2.4M2.8 12h2.4M18.8 12h2.4M5.5 5.5l1.7 1.7M16.8 16.8l1.7 1.7M18.5 5.5l-1.7 1.7M7.2 16.8l-1.7 1.7"/>`},
	{"plugin-default", `<rect x="6" y="3" width="12" height="7" rx="1.5"/><rect x="9" y="10" width="6" height="11" rx="1.5"/><path d="M12 6v1"/>`},
	{"tag", `<path d="M20.6 13.4l-7.2 7.2a2 2 0 0 1-2.8 0L2.5 12.5V2.5h10l8.1 8.1a2 2 0 0 1 0 2.8z"/><circle cx="7.5" cy="7.5" r="1.3"/>`},
	// —— 设置导航 12（A–L 面板一一对应，用户确认命名）——
	{"settings-source", `<path d="M6.5 18a4 4 0 0 1-.6-7.96A5.5 5.5 0 0 1 16.5 7.5 4.5 4.5 0 0 1 17.6 18z"/><path d="M12 12.5v4.5M9.5 14.5l2.5 2.5 2.5-2.5"/>`},
	{"global-policy", `<circle cx="12" cy="12" r="8.5"/><path d="M3.5 12h17M12 3.5a12 12 0 0 1 0 17M12 3.5a12 12 0 0 0 0 17"/>`},
	{"plugin-policy", `<rect x="5" y="3" width="14" height="6" rx="1.5"/><path d="M8 13h8M11 16.5h5M8 20h8"/>`},
	{"default", `<path d="M3.5 11L12 4.5 20.5 11"/><path d="M5.5 9.5V19a1 1 0 0 0 1 1h4v-5.5h3V20h4a1 1 0 0 0 1-1V9.5"/>`},
	{"plugins", `<rect x="4" y="4" width="7" height="7" rx="1.5"/><rect x="13" y="4" width="7" height="7" rx="1.5"/><rect x="4" y="13" width="7" height="7" rx="1.5"/><rect x="13" y="13" width="7" height="7" rx="1.5"/>`},
	{"plugin-settings", `<rect x="5" y="3" width="14" height="7" rx="1.5"/><circle cx="12" cy="6.5" r="1.6"/><rect x="9" y="10" width="6" height="11" rx="1.5"/>`},
	{"plugin-deps", `<rect x="3" y="4" width="9" height="7" rx="1.5"/><rect x="12" y="13" width="9" height="7" rx="1.5"/><path d="M7.5 11v1a2 2 0 0 0 2 2h2.5"/>`},
	{"libraries", `<path d="M12 6.5C10 4.5 7 4.5 4 5.5v13c3-1 6-1 8 1 2-2 5-2 8-1v-13c-3-1-6-1-8 2z"/><path d="M12 6.5v13"/>`},
	{"functions", `<path d="M5.5 4h4M5 4c1.2 4-1.4 8 .4 12h4"/><path d="M14.5 4l5 16M19.5 4l-5 16"/>`},
	{"health", `<path d="M3 12.5h4l2-4.5 4 8.5 2-4h6"/>`},
	{"external", `<rect x="4" y="4" width="16" height="16" rx="2"/><path d="M9 15l6-6M11.5 9H15v3.5"/>`},
	{"hotkeys", `<rect x="2.5" y="6" width="19" height="12" rx="2"/><path d="M6 10h.01M10 10h.01M14 10h.01M18 10h.01M6 14h.01M18 14h.01M9 14h6"/>`},
	// —— 通用操作 20 ——
	{"file-export", `<path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z"/><path d="M14 3v5h5"/><path d="M9 12v5M6.5 14.5L9 17l2.5-2.5"/>`},
	{"file-import", `<path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z"/><path d="M14 3v5h5"/><path d="M9 17v-5M6.5 14.5L9 12l2.5 2.5"/>`},
	{"copy", `<rect x="9" y="9" width="11" height="11" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/>`},
	{"refresh", `<path d="M19.5 12a7.5 7.5 0 1 1-2.2-5.3"/><path d="M19.5 3.5v4h-4"/>`},
	{"warning", `<path d="M12 3.5L2.5 20h19z"/><path d="M12 9.5v5M12 17h.01"/>`},
	{"check-circle", `<circle cx="12" cy="12" r="9"/><path d="M8 12.2l2.7 2.7 5.3-5.8"/>`},
	{"info-circle", `<circle cx="12" cy="12" r="9"/><path d="M12 11v5M12 7.5h.01"/>`},
	{"trash", `<path d="M4 7h16M10 11v6M14 11v6M6 7l1 13a1 1 0 0 0 1 1h8a1 1 0 0 0 1-1l1-13M9 7V5a1 1 0 0 1 1-1h4a1 1 0 0 1 1 1v2"/>`},
	{"download", `<path d="M12 4v11M7.5 11.5L12 16l4.5-4.5"/><path d="M4 19.5h16"/>`},
	{"cloud", `<path d="M6.5 18a4 4 0 0 1-.6-7.96A5.5 5.5 0 0 1 16.5 7.5 4.5 4.5 0 0 1 17.6 18z"/>`},
	{"terminal", `<path d="M4 17l6-6-6-6"/><path d="M12 19h8"/>`},
	{"code", `<path d="M8 6L2 12l6 6M16 6l6 6-6 6"/>`},
	{"command-palette", `<path d="M9 5H5a2 2 0 0 0-2 2v4a2 2 0 0 0 2 2h4a2 2 0 0 0 2-2V7a2 2 0 0 0-2-2z"/><path d="M19 5h-4a2 2 0 0 0-2 2v4a2 2 0 0 0 2 2h4a2 2 0 0 0 2-2V7a2 2 0 0 0-2-2z"/><path d="M9 15H5a2 2 0 0 0-2 2v2a2 2 0 0 0 2 2h4a2 2 0 0 0 2-2v-2a2 2 0 0 0-2-2z"/><path d="M19 15h-4a2 2 0 0 0-2 2v2a2 2 0 0 0 2 2h4a2 2 0 0 0 2-2v-2a2 2 0 0 0-2-2z"/>`},
	{"open-folder", `<path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/>`},
	{"clipboard", `<rect x="5" y="5" width="14" height="16.5" rx="2"/><rect x="9" y="2.5" width="6" height="5" rx="1.5"/>`},
	{"link", `<path d="M9.5 14.5l5-5"/><path d="M11 6l1-1a4 4 0 0 1 6 6l-1 1"/><path d="M13 18l-1 1a4 4 0 0 1-6-6l1-1"/>`},
	{"clock", `<circle cx="12" cy="12" r="8.5"/><path d="M12 7.5v5l3.5 2"/>`},
	{"more-horizontal", `<circle cx="5" cy="12" r="1.2"/><circle cx="12" cy="12" r="1.2"/><circle cx="19" cy="12" r="1.2"/>`},
	{"chevron-down", `<path d="M6 9.5l6 6 6-6"/>`},
	{"chevron-right", `<path d="M9 5.5l6.5 6.5L9 18.5"/>`},
	// —— 工具域 28 ——
	{"file-text", `<path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z"/><path d="M14 3v5h5"/><path d="M9 13h6M9 17h4"/>`},
	{"file-binary", `<path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z"/><path d="M14 3v5h5"/><path d="M8.5 13h2l1-2.5 1.5 5 1-2.5h1.5"/>`},
	{"binary-tree", `<circle cx="12" cy="4.5" r="2"/><circle cx="5" cy="18.5" r="2"/><circle cx="19" cy="18.5" r="2"/><path d="M11 6.2L6 16.8M13 6.2l5 10.6"/>`},
	{"hash", `<path d="M4 9h16M4 15h16M10 3L8 21M16 3l-2 18"/>`},
	{"table", `<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M3 10h18M9 10v10"/>`},
	{"database", `<ellipse cx="12" cy="5" rx="8" ry="3"/><path d="M4 5v14c0 1.7 3.6 3 8 3s8-1.3 8-3V5"/><path d="M4 12c0 1.7 3.6 3 8 3s8-1.3 8-3"/>`},
	{"network", `<circle cx="12" cy="5" r="2"/><circle cx="4" cy="19" r="2"/><circle cx="20" cy="19" r="2"/><path d="M10.5 6.6L5.5 17.4M13.5 6.6l5 10.8M6.5 19h11"/>`},
	{"cpu", `<rect x="6" y="6" width="12" height="12" rx="1.5"/><rect x="10" y="10" width="4" height="4" rx="0.5"/><path d="M9.5 3.5v2.5M14.5 3.5v2.5M9.5 18v2.5M14.5 18v2.5M3.5 9.5h2.5M3.5 14.5h2.5M18 9.5h2.5M18 14.5h2.5"/>`},
	{"memory", `<rect x="3" y="8" width="18" height="8" rx="1.5"/><path d="M7 10.5v3M11 10.5v3M15 10.5v3M19 10.5v3"/>`},
	{"shield", `<path d="M12 3l7 3v5c0 4.8-3 7.8-7 10-4-2.2-7-5.2-7-10V6z"/>`},
	{"lock", `<rect x="5" y="11" width="14" height="9" rx="2"/><path d="M8 11V8a4 4 0 0 1 8 0v3"/>`},
	{"unlock", `<rect x="5" y="11" width="14" height="9" rx="2"/><path d="M8 11V8a4 4 0 0 1 7.4-2.3"/>`},
	{"eye", `<path d="M2.5 12S6 6 12 6s9.5 6 9.5 6-3.5 6-9.5 6-9.5-6-9.5-6z"/><circle cx="12" cy="12" r="3"/>`},
	{"eye-off", `<path d="M2.5 12S6 6 12 6c2.4 0 4.5.9 6.1 2.2"/><path d="M21.5 12S19 16.5 15.5 18.3"/><path d="M4 4l16 16"/>`},
	{"volume", `<path d="M4 9.5v5h4l5 4v-13l-5 4z"/><path d="M16 9.5a4 4 0 0 1 0 5M18.5 7.5a7 7 0 0 1 0 9"/>`},
	{"mic", `<rect x="9" y="3" width="6" height="11" rx="3"/><path d="M5 11a7 7 0 0 0 14 0M12 18v3"/>`},
	{"camera", `<path d="M4 8h3l2-3h6l2 3h3a1 1 0 0 1 1 1v10a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1V9a1 1 0 0 1 1-1z"/><circle cx="12" cy="13" r="3.5"/>`},
	{"play", `<path d="M7 4.5v15l12-7.5z"/>`},
	{"pause", `<path d="M7 5v14M17 5v14"/>`},
	{"stop", `<rect x="6" y="6" width="12" height="12" rx="1.5"/>`},
	{"power", `<path d="M12 3v9"/><path d="M6.5 6.5a8 8 0 1 0 11 0"/>`},
	{"sun", `<circle cx="12" cy="12" r="4"/><path d="M12 2.5v2M12 19.5v2M2.5 12h2M19.5 12h2M5.2 5.2l1.4 1.4M17.4 17.4l1.4 1.4M18.8 5.2l-1.4 1.4M6.6 17.4l-1.4 1.4"/>`},
	{"moon", `<path d="M20 13.2A8.2 8.2 0 1 1 10.8 4a6.6 6.6 0 0 0 9.2 9.2z"/>`},
	{"contrast", `<circle cx="12" cy="12" r="9"/><path d="M12 3v18a9 9 0 0 0 0-18z"/>`},
	{"layers", `<path d="M12 4l9 5-9 5-9-5z"/><path d="M3 13.5l9 5 9-5"/>`},
	{"grid", `<circle cx="5" cy="5" r="1.2"/><circle cx="12" cy="5" r="1.2"/><circle cx="19" cy="5" r="1.2"/><circle cx="5" cy="12" r="1.2"/><circle cx="12" cy="12" r="1.2"/><circle cx="19" cy="12" r="1.2"/><circle cx="5" cy="19" r="1.2"/><circle cx="12" cy="19" r="1.2"/><circle cx="19" cy="19" r="1.2"/>`},
	{"list", `<path d="M8 6h12.5M8 12h12.5M8 18h12.5"/><path d="M3.5 6h.01M3.5 12h.01M3.5 18h.01"/>`},
	{"filter", `<path d="M4 5h16l-6 7.2V18l-4 2.5v-8.3z"/>`},
}

// svgHead 是图标文件固定头部（规格 MUST：24×24/1.5px/currentColor/无 fill 色）。
const svgHead = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round">`

func render(name, body string) string {
	return svgHead + "\n" + body + "\n</svg>\n"
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "icongen:", err)
		os.Exit(1)
	}
}

func main() {
	root := "."
	cmd := "all"
	if len(os.Args) > 1 && !strings.HasPrefix(os.Args[1], "-") {
		cmd = os.Args[1]
	}
	for _, a := range os.Args[1:] {
		if strings.HasPrefix(a, "--root=") {
			root = strings.TrimPrefix(a, "--root=")
		}
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		check(fmt.Errorf("仓库根无效（缺 go.mod）：%s", root))
	}
	dir := filepath.Join(root, "resources", "icons")
	names := make([]string, 0, len(iconBodies))
	byName := map[string]string{}
	for _, ic := range iconBodies {
		if _, dup := byName[ic.name]; dup {
			check(fmt.Errorf("图标名重复：%s", ic.name))
		}
		byName[ic.name] = ic.body
		names = append(names, ic.name)
	}
	sort.Strings(names)

	switch cmd {
	case "all":
		check(os.MkdirAll(dir, 0o755))
		for _, n := range names {
			check(os.WriteFile(filepath.Join(dir, n+".svg"), []byte(render(n, byName[n])), 0o644))
		}
		fmt.Printf("icongen all: OK（%d 枚 → resources/icons/）\n", len(names))
	case "check":
		for _, n := range names {
			got, err := os.ReadFile(filepath.Join(dir, n+".svg"))
			if err != nil {
				check(fmt.Errorf("图标缺失 %s：%w（请运行 icongen all / just gen）", n, err))
			}
			if string(got) != render(n, byName[n]) {
				check(fmt.Errorf("图标与单源不一致 %s：请运行 just gen", n))
			}
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			check(fmt.Errorf("icons 目录不可读：%w", err))
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".svg") {
				continue
			}
			if _, ok := byName[strings.TrimSuffix(e.Name(), ".svg")]; !ok {
				check(fmt.Errorf("icons 目录存在单源外文件：%s", e.Name()))
			}
		}
		fmt.Printf("icongen check: OK（%d 枚与单源一致）\n", len(names))
	default:
		check(fmt.Errorf("未知子命令 %q（all/check）", cmd))
	}
}
