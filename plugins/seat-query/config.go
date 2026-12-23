// config.go：seat-query 插件配置与候选工具解析。
//
// 凭据不在配置里：飞书表格令牌只存在于内核密钥库（§13.3），由插件在
// gate.execute_command 的 args 里写 {{secret:SPREADSHEET_TOKEN}} 占位符，
// 内核代填明文后交给 lark-cli——插件进程始终接触不到明文。
package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	sdk "superware/sdk/go"
)

const (
	// tokenSecretKey 是密钥库中该插件分桶下的键名（octctl secret set seat-query SPREADSHEET_TOKEN）。
	tokenSecretKey    = "SPREADSHEET_TOKEN"
	defaultRefreshMin = 60
	minRefreshMin     = 5
	maxRefreshMin     = 480
)

type seatConfig struct {
	RefreshIntervalMinutes int    `json:"refresh_interval_minutes"`
	LarkCLI                string `json:"lark_cli"`
	Python                 string `json:"python"`
}

func defaultConfig() *seatConfig {
	return &seatConfig{RefreshIntervalMinutes: defaultRefreshMin}
}

// loadConfig 读 OCT_PLUGIN_DATA/seat-query.json（缺失/非法走默认值）。
func loadConfig(ch *sdk.Channel) *seatConfig {
	c := defaultConfig()
	b, err := os.ReadFile(filepath.Join(dataDir(ch), "seat-query.json"))
	if err != nil {
		return c
	}
	_ = json.Unmarshal(b, c)
	if c.RefreshIntervalMinutes < minRefreshMin || c.RefreshIntervalMinutes > maxRefreshMin {
		c.RefreshIntervalMinutes = defaultRefreshMin
	}
	return c
}

func pluginHome(ch *sdk.Channel) string {
	h := ch.HomeDir()
	if h == "" || h == "." {
		h, _ = os.Getwd()
	}
	return h
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func addUnique(out []string, p string) []string {
	if p == "" {
		return out
	}
	for _, e := range out {
		if strings.EqualFold(e, p) {
			return out
		}
	}
	return append(out, p)
}

// larkCandidates 返回 lark-cli 候选（优先级：显式配置 → OCT_LARK_CLI → 随插件
// → trae 插件目录（版本倒序）→ PATH → "lark-cli"）。
// 显式配置（seat-query.json lark_cli）只作为唯一候选，不静默回退——
// 便于离线/测试环境明确指向固定二进制，失败信息也能指到实际配置值。
func larkCandidates(ch *sdk.Channel, cfg *seatConfig) []string {
	if p := strings.TrimSpace(cfg.LarkCLI); p != "" {
		return []string{p}
	}
	var out []string
	if v := strings.TrimSpace(os.Getenv("OCT_LARK_CLI")); v != "" && isFile(v) {
		out = addUnique(out, v)
	}
	home := pluginHome(ch)
	for _, rel := range []string{"lark-cli.exe", "bin/lark-cli.exe", "bin/lark-cli"} {
		p := filepath.Join(home, filepath.FromSlash(rel))
		if isFile(p) {
			out = addUnique(out, p)
		}
	}
	if uh, err := os.UserHomeDir(); err == nil {
		for _, pat := range []string{
			filepath.Join(uh, ".trae-cn", "plugins", "*", "lark", "*", "bin", "lark-cli.exe"),
			filepath.Join(uh, ".trae", "plugins", "*", "lark", "*", "bin", "lark-cli.exe"),
		} {
			m, _ := filepath.Glob(pat)
			sort.Sort(sort.Reverse(sort.StringSlice(m))) // 新版本目录优先
			for _, p := range m {
				out = addUnique(out, p)
			}
		}
	}
	if p, err := exec.LookPath("lark-cli"); err == nil {
		out = addUnique(out, p)
	}
	if len(out) == 0 {
		out = addUnique(out, "lark-cli")
	}
	return out
}

// pythonCandidates 返回 python 候选（打包环境 PATH 可能缺 python；某个
// 解释器没装 openpyxl 时逐个换下一个）。
func pythonCandidates(ch *sdk.Channel, cfg *seatConfig) []string {
	if p := strings.TrimSpace(cfg.Python); p != "" {
		return []string{p}
	}
	var out []string
	if v := strings.TrimSpace(os.Getenv("OCT_PYTHON")); v != "" && isFile(v) {
		out = addUnique(out, v)
	}
	home := pluginHome(ch)
	for _, rel := range []string{"python.exe", "bin/python.exe"} {
		p := filepath.Join(home, filepath.FromSlash(rel))
		if isFile(p) {
			out = addUnique(out, p)
		}
	}
	for _, name := range []string{"python", "python3"} {
		if p, err := exec.LookPath(name); err == nil {
			out = addUnique(out, p)
		}
	}
	if local := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); local != "" {
		for _, pat := range []string{
			filepath.Join(local, "Programs", "Python", "Python3*", "python.exe"),
			filepath.Join(local, "uv", "python", "*", "python.exe"),
		} {
			if m, _ := filepath.Glob(pat); len(m) > 0 {
				sort.Sort(sort.Reverse(sort.StringSlice(m)))
				for _, p := range m {
					out = addUnique(out, p)
				}
			}
		}
	}
	for _, root := range []string{`C:\`, `D:\`, `C:\Program Files\`, `C:\Program Files (x86)\`} {
		for _, pat := range []string{
			filepath.Join(root, "python", "python.exe"),
			filepath.Join(root, "Python3*", "python.exe"),
		} {
			if m, _ := filepath.Glob(pat); len(m) > 0 {
				sort.Sort(sort.Reverse(sort.StringSlice(m)))
				for _, p := range m {
					out = addUnique(out, p)
				}
			}
		}
	}
	if len(out) == 0 {
		out = addUnique(out, "python")
	}
	return out
}
