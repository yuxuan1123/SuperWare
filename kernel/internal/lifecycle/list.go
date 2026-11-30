package lifecycle

// list.go：plugin.list 快照视图（从 manager.go 拆出，M3 A 段）。

import (
	"sort"

	"superware/kernel/pkg/protocol"
)

// List 返回插件列表（plugin.list，§5.6：id,name,kind,type,state,loadMode）。
// 排序保证稳定输出（测试断言依赖）。
func (m *Manager) List() []protocol.PluginSummary {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]protocol.PluginSummary, 0, len(m.plugins))
	for _, p := range m.plugins {
		out = append(out, protocol.PluginSummary{
			ID:       protocol.PluginID(p.ID),
			Name:     p.Manifest.Name,
			Kind:     p.Manifest.Kind,
			Type:     p.Manifest.Type,
			State:    protocol.PluginState(p.State().String()),
			LoadMode: protocol.LoadMode(p.Manifest.LoadMode),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
