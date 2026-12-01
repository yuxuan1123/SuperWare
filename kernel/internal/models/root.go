// Package models 实现 §9.5/§9.7 模型登记域：models-root 四级解析、迁移登记、
// providesModels 聚合视图与用户 pin（§5.6 registry.models.list/pin）。
package models

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Source 是 models-root 来源（§9.7 四级解析序）。
type Source string

const (
	SourceConfig  Source = "config"   // config/user-settings.json 的 modelsRoot（用户设置）
	SourceEnv     Source = "env"      // OCT_MODELS_ROOT 环境变量
	SourceBundled Source = "bundled"  // 程序目录 models/（<root>/models，§6 布局表）
	SourceMigrate Source = "migrated" // state/models-root.map.json 迁移登记
	SourceDefault Source = "default"  // 兜底 <root>/models（目录可不存在，无前四级来源时）
)

// Root 是 models-root 解析结果（§9.7）。
type Root struct {
	Dir    string `json:"dir"`
	Source Source `json:"source"`
}

// MapEntry 是迁移登记流水条目（旧路径 → 新路径，§9.7）。
type MapEntry struct {
	Old string    `json:"old"`
	New string    `json:"new"`
	Ts  time.Time `json:"ts"`
}

// Map 是 state/models-root.map.json（§9.7 引导页引导迁移：登记旧路径映射）。
// Root = 迁移登记后的生效 models-root（四级序第四档）。
type Map struct {
	Root    string     `json:"root,omitempty"`
	History []MapEntry `json:"history,omitempty"`
}

// LoadMap 读 state/models-root.map.json；文件不存在返回空 Map（首次启动）。
func LoadMap(stateDir string) (*Map, error) {
	m := &Map{}
	raw, err := os.ReadFile(filepath.Join(stateDir, "models-root.map.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return m, nil
		}
		return nil, fmt.Errorf("models: 读迁移登记: %w", err)
	}
	if err := json.Unmarshal(raw, m); err != nil {
		return nil, fmt.Errorf("models: 解析迁移登记: %w", err)
	}
	return m, nil
}

// SaveMap 原子写迁移登记（tmp+rename，与 §6.8 原子写同口径）。
func SaveMap(stateDir string, m *Map) error {
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		return fmt.Errorf("models: 建 state 目录: %w", err)
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("models: 序列化迁移登记: %w", err)
	}
	tmp, err := os.CreateTemp(stateDir, "models-root-*.tmp")
	if err != nil {
		return fmt.Errorf("models: 建临时文件: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("models: 写迁移登记: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, filepath.Join(stateDir, "models-root.map.json"))
}

// Resolve 按 §9.7 四级序解析 models-root：
// 用户设置 config.modelsRoot > OCT_MODELS_ROOT > 程序目录 models/ > 迁移登记。
// 用户设置/环境变量允许相对路径（相对 rootDir 绝对化，文档外扩展，PROBLEMS 已记）；
// 空串视为未设。程序目录 <root>/models 仅在目录存在时生效（否则降级）。
func Resolve(rootDir, settingsModelsRoot, envModelsRoot string, m *Map) Root {
	if s := strings.TrimSpace(settingsModelsRoot); s != "" {
		return Root{Dir: absOrJoin(rootDir, s), Source: SourceConfig}
	}
	if s := strings.TrimSpace(envModelsRoot); s != "" {
		return Root{Dir: absOrJoin(rootDir, s), Source: SourceEnv}
	}
	bundled := filepath.Join(rootDir, "models")
	if st, err := os.Stat(bundled); err == nil && st.IsDir() {
		return Root{Dir: bundled, Source: SourceBundled}
	}
	if m != nil && strings.TrimSpace(m.Root) != "" {
		return Root{Dir: filepath.Clean(strings.TrimSpace(m.Root)), Source: SourceMigrate}
	}
	return Root{Dir: bundled, Source: SourceDefault}
}

// RegisterMigration 登记旧→新映射并更新生效 Root（§9.7：config.set modelsRoot
// 触发迁移登记）。old 为空（此前无有效来源）或 old==new 时不记流水，
// 仅更新 Root；History 上限 20 条（防无限增长）。
func RegisterMigration(stateDir, old, new string) (*Map, error) {
	m, err := LoadMap(stateDir)
	if err != nil {
		return nil, err
	}
	cleanOld, cleanNew := strings.TrimSpace(old), strings.TrimSpace(new)
	m.Root = filepath.Clean(cleanNew)
	if cleanOld != "" && !samePath(cleanOld, cleanNew) {
		m.History = append(m.History, MapEntry{Old: filepath.Clean(cleanOld),
			New: filepath.Clean(cleanNew), Ts: time.Now()})
		if len(m.History) > 20 {
			m.History = m.History[len(m.History)-20:]
		}
	}
	if err := SaveMap(stateDir, m); err != nil {
		return nil, err
	}
	return m, nil
}

// absOrJoin 绝对路径原样（规范化），相对路径拼到 rootDir 下。
func absOrJoin(rootDir, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Clean(filepath.Join(rootDir, filepath.FromSlash(p)))
}

// samePath 路径同一性（大小写敏感比较；Windows 盘符大小写不敏感）。
func samePath(a, b string) bool {
	return filepath.Clean(a) == filepath.Clean(b)
}
