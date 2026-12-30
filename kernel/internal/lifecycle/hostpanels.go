// hostpanels.go：E′ 面板七方法 handler 之一（PLAN-M4 §7；§5.6 表 +
// §12.4 面板 E/G/H/F/L 数据面 + §12.5 命令面板/热键用户覆盖）。
//
// 本文件：PluginDetails / PluginContracts / GetPluginSettings /
// SetPluginSettings + 通用帮助（writeJSONAtomic/copyTree/scanManifestDirs/
// joinIssues）。安装/卸载/注册表/命令/热键/UI 见 hostpanels_install.go。
// （§12.1 每文件 <500 行：G 段 568 行拆分回落，uicheck 零豁免。）
package lifecycle

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"superware/kernel/internal/config"
	"superware/kernel/internal/errs"
	"superware/kernel/internal/registry"
	"superware/kernel/internal/validate"
)

// installedPluginsDir 已安装插件目录（§6.8 双来源语义：已安装态绝对路径）。
func (m *Manager) installedPluginsDir() string {
	return filepath.Join(config.StateDir(m.root), "plugins-installed")
}

// pluginSettingsDir 插件设置存储目录（文档外扩展：§5.6 未定存储位置；
// state/settings/<id>.json 内核独占，与插件数据区 state/plugins/<id>/ 分离）。
func (m *Manager) pluginSettingsDir() string {
	return filepath.Join(config.StateDir(m.root), "settings")
}

// ---- plugin.details / plugin.contracts ----

// PluginDetails 返回 manifest 原文 + 运行态全量（§5.6 plugin.details）。
func (m *Manager) PluginDetails(id string) (map[string]any, *errs.Error) {
	m.mu.Lock()
	p := m.plugins[id]
	m.mu.Unlock()
	if p == nil {
		return nil, errs.PluginMissing(id)
	}
	raw, err := os.ReadFile(filepath.Join(p.Dir, "manifest.json"))
	if err != nil {
		return nil, errs.IO("manifest 读取失败: " + err.Error())
	}
	var manifest map[string]any
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return nil, errs.IO("manifest 解析失败: " + err.Error())
	}
	rec := registry.PluginRec{}
	if snap := m.reg.Snapshot(); snap.Plugins != nil {
		rec = snap.Plugins[id]
	}
	out := map[string]any{
		"id":       p.ID,
		"state":    p.State().String(),
		"path":     p.Dir,
		"manifest": manifest,
	}
	if !rec.InstalledAt.IsZero() {
		out["installedAt"] = rec.InstalledAt
		out["depsState"] = rec.DepsState
		out["audit"] = rec.Audit
	}
	return out, nil
}

// PluginContracts 返回契约聚合（§5.6 plugin.contracts）：
// {commands,functions,hotkeys,settingsSchema}。
func (m *Manager) PluginContracts(id string) (map[string]any, *errs.Error) {
	m.mu.Lock()
	p := m.plugins[id]
	m.mu.Unlock()
	if p == nil {
		return nil, errs.PluginMissing(id)
	}
	schema := p.Manifest.SettingsSchema
	if schema == nil {
		schema = map[string]json.RawMessage{}
	}
	hotkeys := p.Manifest.Hotkeys
	if hotkeys == nil {
		hotkeys = []HotkeyDecl{}
	}
	commands := p.Manifest.Commands
	if commands == nil {
		commands = []Command{}
	}
	return map[string]any{
		"commands":       commands,
		"functions":      p.Manifest.Functions,
		"hotkeys":        hotkeys,
		"settingsSchema": schema,
	}, nil
}

// ---- plugin.getSettings / setSettings ----

// GetPluginSettings 回生效设置（state/settings/<id>.json；无则 {}）。
func (m *Manager) GetPluginSettings(id string) (map[string]any, *errs.Error) {
	m.mu.Lock()
	p := m.plugins[id]
	m.mu.Unlock()
	if p == nil {
		return nil, errs.PluginMissing(id)
	}
	path := filepath.Join(m.pluginSettingsDir(), id+".json")
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]any{}, nil
		}
		return nil, errs.IO("设置读取失败: " + err.Error())
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, errs.IO("设置解析失败: " + err.Error())
	}
	return out, nil
}

// SetPluginSettings 全量替换生效设置（原子写 tmp+rename，§6.8 口径）。
func (m *Manager) SetPluginSettings(id string, settings map[string]any) *errs.Error {
	m.mu.Lock()
	p := m.plugins[id]
	m.mu.Unlock()
	if p == nil {
		return errs.PluginMissing(id)
	}
	if err := writeJSONAtomic(filepath.Join(m.pluginSettingsDir(), id+".json"), settings); err != nil {
		return errs.IO("设置写入失败: " + err.Error())
	}
	return nil
}

// ---- 通用帮助 ----

// writeJSONAtomic 原子写 JSON（tmp+rename，§6.8 口径）。
func writeJSONAtomic(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := json.NewEncoder(tmp).Encode(v); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// copyTree 递归拷贝目录（文件字节级；符号链接不跟随）。
func copyTree(src, dst string) error {
	return filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}

// scanManifestDirs 扫描目录下含 manifest.json 的子目录（不存在返回空；
// 排序保证稳定登记顺序）。§6.8 双来源共用（M4 G 段）。
func scanManifestDirs(root string) ([]string, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("lifecycle: 扫描 %s: %w", root, err)
	}
	var dirs []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		d := filepath.Join(root, e.Name())
		if _, err := os.Stat(filepath.Join(d, "manifest.json")); err == nil {
			dirs = append(dirs, d)
		}
	}
	sort.Strings(dirs)
	return dirs, nil
}

// joinIssues 拼接校验问题列表（供错误消息展示）。
func joinIssues(issues []validate.Issue) string {
	out := ""
	for i, s := range issues {
		if i > 0 {
			out += "; "
		}
		out += fmt.Sprintf("%s: %s", s.Path, s.Msg)
	}
	return out
}
