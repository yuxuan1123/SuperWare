package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const goodSrc = `export interface SectionDef {
  id: string
  title: string
  nav: string
  dataSec: string
  route: string
  panel: string
  icon: string
}

export const SECTIONS: SectionDef[] = [
  { id: 'A', title: '依赖源', nav: '依赖源', dataSec: 'sett-a', route: '/settings/a', panel: 'Deps', icon: 'settings-source' },
  { id: 'B', title: '启动与资源·全局策略', nav: '全局策略', dataSec: 'sett-b', route: '/settings/b', panel: 'GlobalPolicy', icon: 'global-policy' },
  { id: 'C', title: '启动与资源·单插件策略', nav: '单插件策略', dataSec: 'sett-c', route: '/settings/c', panel: 'PerPluginPolicy', icon: 'plugin-policy' },
  { id: 'D', title: '插件排序·默认页', nav: '排序·默认页', dataSec: 'sett-d', route: '/settings/d', panel: 'SidebarOrder', icon: 'default' },
  { id: 'E', title: '插件列表', nav: '插件列表', dataSec: 'sett-e', route: '/settings/e', panel: 'PluginList', icon: 'plugins' },
  { id: 'F', title: '插件/tool 内部设置', nav: '插件内部设置', dataSec: 'sett-f', route: '/settings/f', panel: 'PluginSettings', icon: 'plugin-settings' },
  { id: 'G', title: '插件依赖', nav: '插件依赖', dataSec: 'sett-g', route: '/settings/g', panel: 'PluginDeps', icon: 'plugin-deps' },
  { id: 'H', title: '已安装库及版本', nav: '已安装库', dataSec: 'sett-h', route: '/settings/h', panel: 'InstalledLibs', icon: 'libraries' },
  { id: 'I', title: '共享函数', nav: '共享函数', dataSec: 'sett-i', route: '/settings/i', panel: 'Functions', icon: 'functions' },
  { id: 'J', title: '插件健康', nav: '插件健康', dataSec: 'sett-j', route: '/settings/j', panel: 'Health', icon: 'health' },
  { id: 'K', title: '外部地址与内存', nav: '外部地址·内存', dataSec: 'sett-k', route: '/settings/k', panel: 'ModelsMemory', icon: 'external' },
  { id: 'L', title: '热键', nav: '热键', dataSec: 'sett-l', route: '/settings/l', panel: 'Hotkeys', icon: 'hotkeys' },
  { id: 'M', title: '凭据', nav: '凭据', dataSec: 'sett-m', route: '/settings/m', panel: 'Credentials', icon: 'lock' },
]
`

func writeTmp(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "sections.ts")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadValidateOK(t *testing.T) {
	s, err := load(writeTmp(t, goodSrc))
	if err != nil {
		t.Fatal(err)
	}
	if err := validate(s); err != nil {
		t.Fatalf("基线应通过校验: %v", err)
	}
	if len(s) != 13 || s[0].ID != "A" || s[11].ID != "L" || s[12].ID != "M" {
		t.Fatalf("解析数量/顺序错误: %d 项", len(s))
	}
}

func TestValidateMissingSection(t *testing.T) {
	src := strings.Replace(goodSrc, "  { id: 'L',", "  // 缺 L\n", 1)
	s, err := load(writeTmp(t, src))
	if err != nil {
		t.Fatal(err)
	}
	if err := validate(s); err == nil || !strings.Contains(err.Error(), "13 项") {
		t.Fatalf("缺项应报错，got: %v", err)
	}
}

func TestValidateDataSecMismatch(t *testing.T) {
	src := strings.Replace(goodSrc, "dataSec: 'sett-a'", "dataSec: 'sett-x'", 1)
	s, err := load(writeTmp(t, src))
	if err != nil {
		t.Fatal(err)
	}
	if err := validate(s); err == nil || !strings.Contains(err.Error(), "dataSec") {
		t.Fatalf("dataSec 不一致应报错，got: %v", err)
	}
}

func TestValidateRouteMismatch(t *testing.T) {
	src := strings.Replace(goodSrc, "route: '/settings/j'", "route: '/settings/z'", 1)
	s, err := load(writeTmp(t, src))
	if err != nil {
		t.Fatal(err)
	}
	if err := validate(s); err == nil || !strings.Contains(err.Error(), "route") {
		t.Fatalf("route 不一致应报错，got: %v", err)
	}
}

func TestValidateIconMismatch(t *testing.T) {
	// 导航图标 A–M 一一对应（§12.13；G 段用户裁决 + M6 A2），错位必须报错。
	// 先把 M 改为正确 icon，再错位 L，验证仍严格校验。
	src := strings.Replace(goodSrc, "icon: 'hotkeys'", "icon: 'plugins'", 1)
	s, err := load(writeTmp(t, src))
	if err != nil {
		t.Fatal(err)
	}
	if err := validate(s); err == nil || !strings.Contains(err.Error(), "icon") {
		t.Fatalf("icon 不一致应报错，got: %v", err)
	}
}

func TestEmitDeterministic(t *testing.T) {
	s, err := load(writeTmp(t, goodSrc))
	if err != nil {
		t.Fatal(err)
	}
	if err := validate(s); err != nil {
		t.Fatal(err)
	}
	sorted := append([]Section(nil), s...)
	a, b := emit(sorted), emit(sorted)
	if a != b {
		t.Fatal("emit 两次输出不一致（幂等破坏）")
	}
	for _, want := range []string{
		"export const SECTIONS: DerivedSection[] = [",
		"{ id: 'J', title: '插件健康'",
		"export function deriveMainTitle",
		"export function deriveSubWindowTitle",
		"export const NAV_ITEMS",
		"export const DATASEC",
		"export const ROUTES",
		"export const DEFAULT_ROUTE = '/settings/a'",
		"icon: 'health'",
		"{ id: 'M', title: '凭据'",
		"icon: 'lock'",
	} {
		if !strings.Contains(a, want) {
			t.Errorf("生成物缺 %q", want)
		}
	}
}
