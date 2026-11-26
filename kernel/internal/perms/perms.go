// Package perms 实现 §13.2 权限引擎的 Gate 最小版（§6.1 ③ perms.NewGate）。
//
// M0 范围：加载 state/perms.json 结构 + 查询接口；强制接线表（权限位→检查点）
// 随 M1 全量落地（M0 未实现的 gate.* 方法统一 -32601）。
package perms

import (
	"encoding/json"
	"fmt"
	"os"
	"sync"
)

// Gate 是权限门（§6.1 ③）。
type Gate struct {
	mu   sync.RWMutex
	data map[string][]string // pluginId → granted 权限位
}

// New 打开（或初始化）state/perms.json。缺失时为空表（未授权任何权限）。
func New(path string) (*Gate, error) {
	g := &Gate{data: map[string][]string{}}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return g, nil
		}
		return nil, fmt.Errorf("perms: 读取 %s: %w", path, err)
	}
	var d struct {
		Grants map[string][]string `json:"grants"`
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, fmt.Errorf("perms: 解析 %s: %w", path, err)
	}
	if d.Grants != nil {
		g.data = d.Grants
	}
	return g, nil
}

// Granted 返回插件已授权权限位（§13.2）。
func (g *Gate) Granted(pluginID string) []string {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return append([]string(nil), g.data[pluginID]...)
}

// Has 判断插件是否持有权限位（§13.2）。
func (g *Gate) Has(pluginID, perm string) bool {
	g.mu.RLock()
	defer g.mu.RUnlock()
	for _, p := range g.data[pluginID] {
		if p == perm {
			return true
		}
	}
	return false
}
