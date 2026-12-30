package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// userSettingsDir：非便携/无状态根覆盖时 = <root>/config（现状）；便携或
// --state-root/OCT_STATE_ROOT 时随状态根落 <stateRoot>/config（M6 C2：可变
// 数据全部落状态根，resources 只读）。
func userSettingsDir(root string) string {
	if strings.TrimSpace(os.Getenv("OCT_STATE_ROOT")) != "" || os.Getenv("OCT_PORTABLE") == "1" {
		return filepath.Join(StateDir(root), "config")
	}
	return filepath.Join(root, "config")
}

// user-settings 文件（§6 布局表：config/user-settings.json，唯一人工可写，
// 用户经设置页修改；内核经 config.set 写同一文件，§5.6 config.get/set）。

// LoadUserSettings 读 config/user-settings.json；不存在返回空 map（未设置）。
func LoadUserSettings(root string) (map[string]any, error) {
	m := map[string]any{}
	raw, err := os.ReadFile(filepath.Join(userSettingsDir(root), "user-settings.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return m, nil
		}
		return nil, fmt.Errorf("config: 读 user-settings.json: %w", err)
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("config: 解析 user-settings.json: %w", err)
	}
	return m, nil
}

// SaveUserSettings 原子写 config/user-settings.json（tmp+rename，§6.8 同口径）。
func SaveUserSettings(root string, m map[string]any) error {
	dir := userSettingsDir(root)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("config: 建 config 目录: %w", err)
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("config: 序列化 user-settings.json: %w", err)
	}
	tmp, err := os.CreateTemp(dir, "user-settings-*.tmp")
	if err != nil {
		return fmt.Errorf("config: 建临时文件: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("config: 写 user-settings.json: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, filepath.Join(dir, "user-settings.json"))
}
