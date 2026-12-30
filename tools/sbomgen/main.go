// Command sbomgen：离线 SBOM 生成器（M5 段 H）。
//
// 覆盖三侧依赖（不联网下载第三方 SBOM 工具，仅读本机已有锁文件/模块缓存/pnpm 树）：
//   - Go：`go list -m -json all`
//   - Node：`pnpm -C ui list --prod --json --depth Infinity`（ui 生产依赖树）
//   - Python：plugins/doc-convert/start.lock + plugins/*/*.py 第三方 import 静态扫描
//
// 产物：<out>/sbom.json（默认 build/sbom/sbom.json，已由 .gitignore 覆盖）。
// 组件字段：name / version / ecosystem / source / license（取不到标 unknown，不臆造）/ scope。
// 输出确定性：按 ecosystem → name → version → scope 排序，不含时间戳。
// 字段/覆盖口径与 docs/SBOM.md 保持一致；调整时两边同步更新。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const schemaID = "superware-sbom/1"

type component struct {
	Name       string   `json:"name"`
	Version    string   `json:"version"`
	Ecosystem  string   `json:"ecosystem"`
	Source     string   `json:"source"`
	License    string   `json:"license"`
	Scope      string   `json:"scope,omitempty"`
	UsedBy     []string `json:"usedBy,omitempty"`
	Note       string   `json:"note,omitempty"`
	ReplacedBy string   `json:"replacedBy,omitempty"`
}

type sbom struct {
	Schema     string      `json:"schema"`
	Component  component   `json:"component"`
	Components []component `json:"components"`
	Notes      []string    `json:"notes,omitempty"`
}

func main() {
	outDir := flag.String("out", "build/sbom", "输出目录")
	root := flag.String("root", ".", "仓库根目录")
	flag.Parse()

	absRoot, err := filepath.Abs(*root)
	if err != nil {
		fail(err)
	}
	ver := strings.TrimSpace(readFileMaybe(filepath.Join(absRoot, "VERSION")))
	if ver == "" {
		ver = "unknown"
	}

	var comps []component
	var notes []string

	goComps, goNotes, err := goComponents(absRoot, ver)
	if err != nil {
		fail(fmt.Errorf("go 依赖扫描失败: %w", err))
	}
	comps = append(comps, goComps...)
	notes = append(notes, goNotes...)

	nodeComps, err := nodeComponents(absRoot)
	if err != nil {
		fail(fmt.Errorf("node 依赖扫描失败: %w", err))
	}
	comps = append(comps, nodeComps...)

	pyComps, pyNotes, err := pythonComponents(absRoot)
	if err != nil {
		fail(fmt.Errorf("python 依赖扫描失败: %w", err))
	}
	comps = append(comps, pyComps...)
	notes = append(notes, pyNotes...)

	sort.Slice(comps, func(i, j int) bool {
		a, b := comps[i], comps[j]
		if a.Ecosystem != b.Ecosystem {
			return a.Ecosystem < b.Ecosystem
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		if a.Version != b.Version {
			return a.Version < b.Version
		}
		return a.Scope < b.Scope
	})

	doc := sbom{
		Schema: schemaID,
		Component: component{
			Name:      "superware",
			Version:   ver,
			Ecosystem: "application",
			Source:    "github.com/yuxuan1123/SuperWare",
			License:   "unknown",
			Scope:     "main",
		},
		Components: comps,
		Notes:      notes,
	}

	absOut, err := filepath.Abs(*outDir)
	if err != nil {
		fail(err)
	}
	if err := os.MkdirAll(absOut, 0o755); err != nil {
		fail(err)
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		fail(err)
	}
	raw = append(raw, '\n')
	target := filepath.Join(absOut, "sbom.json")
	if err := os.WriteFile(target, raw, 0o644); err != nil {
		fail(err)
	}

	// M6 C4：CycloneDX 1.5 主格式 sbom.cdx.json（与 sbom.json 并存；确定性输出）。
	cdx, err := buildCDX(absRoot, ver, comps)
	if err != nil {
		fail(err)
	}
	sortCDXComponents(cdx.Components)
	if err := validateCDX(cdx); err != nil {
		fail(fmt.Errorf("CycloneDX 字段自检失败: %w", err))
	}
	cdxRaw, err := json.MarshalIndent(cdx, "", "  ")
	if err != nil {
		fail(err)
	}
	cdxRaw = append(cdxRaw, '\n')
	cdxTarget := filepath.Join(absOut, "sbom.cdx.json")
	if err := os.WriteFile(cdxTarget, cdxRaw, 0o644); err != nil {
		fail(err)
	}
	fmt.Printf("CycloneDX SBOM 已生成: %s（bomFormat=%s specVersion=%s components=%d）\n",
		cdxTarget, cdx.BOMFormat, cdx.SpecVersion, len(cdx.Components))

	counts := map[string]int{}
	for _, c := range comps {
		counts[c.Ecosystem]++
	}
	fmt.Printf("SBOM 已生成: %s\n", target)
	fmt.Printf("  组件数: %d（go=%d, npm=%d, pypi=%d）\n",
		len(comps), counts["go"], counts["npm"], counts["pypi"])
}

func fail(err error) {
	fmt.Fprintf(os.Stderr, "sbomgen: %v\n", err)
	os.Exit(1)
}

func readFileMaybe(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(b)
}

func appendUsedBy(c *component, id string) {
	for _, u := range c.UsedBy {
		if u == id {
			return
		}
	}
	c.UsedBy = append(c.UsedBy, id)
	sort.Strings(c.UsedBy)
}
