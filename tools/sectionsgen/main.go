// sectionsgen：设置面板单源生成器（§12.4 末行；M2 E 段）。
//
// 从 ui/src/renderer/sections.ts（唯一真源）解析 SECTIONS 数组（每项单行），
// 校验：13 项 A–M 连续唯一（M6 A2 授权扩 M「凭据」）/ dataSec=sett-<小写 id> / route=/settings/<小写 id>，
// 生成 ui/src/renderer/generated/sections-derived.ts（四处派生物：主窗标题、
// 子窗标题、侧栏导航、data-sec 锚点、路由表）。幂等：无时间戳、排序稳定。
package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type Section struct {
	ID      string
	Title   string
	Nav     string
	DataSec string
	Route   string
	Panel   string
	Icon    string
}

// icon 为 §12.13 导航 12 图标名（A–L 面板一一对应，G 段用户裁决）。
var itemRe = regexp.MustCompile(`^\s*\{\s*id:\s*'([A-Z])'\s*,\s*title:\s*'([^']*)'\s*,\s*nav:\s*'([^']*)'\s*,\s*dataSec:\s*'([^']*)'\s*,\s*route:\s*'([^']*)'\s*,\s*panel:\s*'([^']*)'\s*,\s*icon:\s*'([^']*)'\s*\}`)

// navIcons：A–L 一一对应导航 12 图标名（§12.13；G 段用户裁决）；M6 A2 新增 M 复用 lock。
var navIcons = map[string]string{
	"A": "settings-source", "B": "global-policy", "C": "plugin-policy", "D": "default",
	"E": "plugins", "F": "plugin-settings", "G": "plugin-deps", "H": "libraries",
	"I": "functions", "J": "health", "K": "external", "L": "hotkeys", "M": "lock",
}

// load：逐行解析 sections.ts 的 SECTIONS 数组。
func load(path string) ([]Section, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var sections []Section
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		m := itemRe.FindStringSubmatch(sc.Text())
		if m == nil {
			continue
		}
		sections = append(sections, Section{ID: m[1], Title: m[2], Nav: m[3], DataSec: m[4], Route: m[5], Panel: m[6], Icon: m[7]})
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return sections, nil
}

// validate：13 项 A–M 连续唯一（M6 A2 授权扩 M）+ dataSec/route 与 id 派生一致。
func validate(sections []Section) error {
	if len(sections) != 13 {
		return fmt.Errorf("SECTIONS 必须 13 项（M6 A2 授权 A–M，含「凭据」），实际 %d 项", len(sections))
	}
	seen := map[string]bool{}
	for i, s := range sections {
		want := string(rune('A' + i))
		if s.ID != want {
			return fmt.Errorf("第 %d 项 id=%q，应为 %q（A–M 连续）", i+1, s.ID, want)
		}
		if seen[s.ID] {
			return fmt.Errorf("id %q 重复", s.ID)
		}
		seen[s.ID] = true
		low := strings.ToLower(s.ID)
		if s.DataSec != "sett-"+low {
			return fmt.Errorf("id %q：dataSec=%q，应为 %q", s.ID, s.DataSec, "sett-"+low)
		}
		if s.Route != "/settings/"+low {
			return fmt.Errorf("id %q：route=%q，应为 %q", s.ID, s.Route, "/settings/"+low)
		}
		if s.Title == "" || s.Nav == "" || s.Panel == "" {
			return fmt.Errorf("id %q：title/nav/panel 不得为空", s.ID)
		}
		if s.Icon != navIcons[s.ID] {
			return fmt.Errorf("id %q：icon=%q，应为 %q（导航图标 A–M 一一对应，§12.13 + M6 A2 lock）", s.ID, s.Icon, navIcons[s.ID])
		}
	}
	return nil
}

// emit：生成 sections-derived.ts（四处派生物，排序稳定）。
func emit(sections []Section) string {
	var b strings.Builder
	b.WriteString("// SuperWare 设置面板派生表（§12.4 末行：主窗/子窗标题、导航、data-sec\n")
	b.WriteString("// 锚点、路由四处由 sectionsgen 从 sections.ts 派生——勿手改（just gen 幂等，\n")
	b.WriteString("// CI 以 git diff --exit-code 比对一致）。\n\n")
	b.WriteString("export interface DerivedSection { id: string; title: string; nav: string; dataSec: string; route: string; panel: string; icon: string }\n\n")
	b.WriteString("export const SECTIONS: DerivedSection[] = [\n")
	for _, s := range sections {
		fmt.Fprintf(&b, "  { id: '%s', title: '%s', nav: '%s', dataSec: '%s', route: '%s', panel: '%s', icon: '%s' },\n",
			s.ID, s.Title, s.Nav, s.DataSec, s.Route, s.Panel, s.Icon)
	}
	b.WriteString("]\n\n")
	b.WriteString("export const DEFAULT_ROUTE = '/settings/a'\n\n")
	b.WriteString("export const MAIN_TITLE_BASE = 'SuperWare'\n\n")
	b.WriteString("/** 主窗标题派生（§12.4 派生点 1）：未选中面板时仅产品名。 */\n")
	b.WriteString("export function deriveMainTitle(activeTitle?: string): string {\n")
	b.WriteString("  return activeTitle ? `${MAIN_TITLE_BASE} · ${activeTitle}` : MAIN_TITLE_BASE\n")
	b.WriteString("}\n\n")
	b.WriteString("/** 子窗标题派生（§12.4 派生点 2）：设置子窗按面板标题。 */\n")
	b.WriteString("export function deriveSubWindowTitle(id: string): string {\n")
	b.WriteString("  const s = SECTIONS.find((x) => x.id === id)\n")
	b.WriteString("  return s ? `${MAIN_TITLE_BASE} · 设置 · ${s.title}` : MAIN_TITLE_BASE\n")
	b.WriteString("}\n\n")
	b.WriteString("/** 侧栏导航派生（§12.4 派生点 3）。 */\n")
	b.WriteString("export const NAV_ITEMS: Array<{ id: string; nav: string; route: string; icon: string }> = SECTIONS.map((s) => ({ id: s.id, nav: s.nav, route: s.route, icon: s.icon }))\n\n")
	b.WriteString("/** data-sec 锚点映射（§12.4 派生点 4）。 */\n")
	b.WriteString("export const DATASEC: Record<string, string> = Object.fromEntries(SECTIONS.map((s) => [s.id, s.dataSec]))\n\n")
	b.WriteString("/** 路由表（§12.4 派生点 5）：route → panel 组件名。 */\n")
	b.WriteString("export const ROUTES: Record<string, string> = Object.fromEntries(SECTIONS.map((s) => [s.route, s.panel]))\n")
	return b.String()
}

func main() {
	root := flag.String("root", "", "仓库根（默认当前目录；须含 go.mod）")
	flag.Parse()
	cmd := "all"
	if flag.NArg() > 0 {
		cmd = flag.Arg(0)
	}
	repoRoot := *root
	if repoRoot == "" {
		wd, err := os.Getwd()
		check(err)
		repoRoot = wd
	}
	if _, err := os.Stat(filepath.Join(repoRoot, "go.mod")); err != nil {
		check(fmt.Errorf("仓库根无效（缺 go.mod）：%s", repoRoot))
	}
	srcPath := filepath.Join(repoRoot, "ui", "src", "renderer", "sections.ts")
	outPath := filepath.Join(repoRoot, "ui", "src", "renderer", "generated", "sections-derived.ts")

	sections, err := load(srcPath)
	check(err)
	check(validate(sections))
	// 排序保证输出稳定（不依赖源文件顺序的字母序保险；validate 已锁 A–L 顺序）。
	sorted := append([]Section(nil), sections...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })

	switch cmd {
	case "all":
		check(os.MkdirAll(filepath.Dir(outPath), 0o755))
		check(os.WriteFile(outPath, []byte(emit(sorted)), 0o644))
		fmt.Println("sectionsgen all: OK（ui/src/renderer/generated/sections-derived.ts）")
	case "check":
		got, err := os.ReadFile(outPath)
		if err != nil {
			check(fmt.Errorf("产物缺失 %s：%w", outPath, err))
		}
		if string(got) != emit(sorted) {
			check(fmt.Errorf("产物过期 %s：请运行 just gen", outPath))
		}
		fmt.Println("sectionsgen check: OK（sections-derived.ts 与 sections.ts 一致）")
	default:
		check(fmt.Errorf("未知子命令 %q（all/check）", cmd))
	}
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "sectionsgen:", err)
		os.Exit(1)
	}
}
