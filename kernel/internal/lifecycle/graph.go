package lifecycle

// graph.go：转化域图接线（§10）。登记时聚合（rebuildGraphLocked）、
// registry.graph.* 视图转发、registry.call graph:"shortest" 多跳编排。
//
// 多跳编排要点（用户拍板，不得绕过）：
//   - 每跳复用 CallPlugin → 中间跳 lazy 插件经 P1 的 ensureRunning 自动拉起；
//   - 任一跳失败：错误沿链回传，data.hop 指明失败跳（§10.2）；
//   - 结果缓存 file 语义 = 文件内容 sha256（路径 hash 会误命中）；
//   - 参数原样传递给每一跳，最终结果 = 最后一跳返回值（文档外扩展，见
//     docs/PROBLEMS.md B 段条目）。

import (
	"encoding/json"
	"fmt"
	"os"

	"superware/kernel/internal/conversions"
	"superware/kernel/internal/errs"
)

// rebuildGraphLocked 从已登记插件聚合转化边（§10.1）。调用方须已持 m.mu。
func (m *Manager) rebuildGraphLocked() {
	decls := make([]conversions.PluginDecl, 0, len(m.plugins))
	for _, p := range m.plugins {
		convs := make([]conversions.ConvDecl, 0, len(p.Manifest.Conversions))
		for _, c := range p.Manifest.Conversions {
			convs = append(convs, conversions.ConvDecl{
				From:               c.From,
				To:                 c.To,
				Method:             c.Method,
				RequiresCapability: c.RequiresCapability,
				CostMs:             c.CostMs,
				Cacheable:          c.Cacheable,
			})
		}
		decls = append(decls, conversions.PluginDecl{ID: p.ID, Conversions: convs})
	}
	m.graph.Replace(conversions.BuildEdges(decls, m.log.Warnf))
}

// GraphNodes 视图（registry.graph.nodes，§5.6/§10.1）。
func (m *Manager) GraphNodes() []conversions.NodeInfo { return m.graph.Nodes() }

// GraphEdges 视图（registry.graph.edges，§5.6/§10.2）。
func (m *Manager) GraphEdges() []conversions.Edge { return m.graph.Edges() }

// GraphPath 视图（registry.graph.path，§5.6/§10.2）。
func (m *Manager) GraphPath(from, to string) conversions.Path { return m.graph.Path(from, to) }

// GraphReachable 视图（registry.graph.reachable，§5.6/§10.1）。
func (m *Manager) GraphReachable(from string) []string { return m.graph.Reachable(from) }

// CallGraph 多跳编排（§10.1 registry.call graph:"shortest"）。
// 返回 (最终结果, 逐跳, 是否命中缓存, 错误)。失败错误带 data.hop。
func (m *Manager) CallGraph(from, to string, params json.RawMessage,
	timeoutMs int64) (json.RawMessage, []conversions.Hop, bool, *errs.Error) {

	path := m.graph.Path(from, to)
	if !path.Found {
		return nil, nil, false, errs.ToolUnavailable(fmt.Sprintf(
			"无 %s→%s 可达转换路径（registry.graph.path 可查图）", from, to))
	}
	if path.InPlace {
		return nil, nil, false, errs.InvalidParams(fmt.Sprintf(
			"%s→%s 原地语义无需多跳编排（能力施加由 capability-gateway 路由，M3 D 段）", from, to))
	}
	// file 语义 = 内容 sha256（已拍板）：params 顶层 "file" 为 string 路径时
	// 读内容哈希参与缓存 key；读取失败按无 file（保守不误命中）。
	fileBytes := extractFileBytes(params)

	var result json.RawMessage
	cachedAny := false
	for i := range path.Hops {
		h := &path.Hops[i]
		edge := m.graphEdge(h.From, h.To, h.PluginID)
		var key string
		if edge != nil && edge.Cacheable {
			key = conversions.KeyOf(h.From, h.To, params, fileBytes)
			if res, ok := m.cache.Get(key); ok {
				// 命中：跳过调用，以缓存结果续链（§10.3 命中返回 cached:true）。
				h.Cached = true
				cachedAny = true
				result = res
				continue
			}
		}
		// 复用 CallPlugin：lazy 中间跳经 ensureRunning 自动拉起（拍板，不得绕过）。
		res, e := m.CallPlugin(h.PluginID, h.Method, params, timeoutMs)
		if e != nil {
			// data.hop = 失败跳序号（§10.2/schema integer，0-based 对应 path.hops 下标）。
			return nil, path.Hops, cachedAny, e.WithDetail("hop", i)
		}
		result = res
		if key != "" && edge != nil {
			m.cache.Put(key, h.From, h.To, res)
		}
	}
	return result, path.Hops, cachedAny, nil
}

// graphEdge 按 (from,to,pluginId) 定位边（缓存开关查询用）。
func (m *Manager) graphEdge(from, to, pluginID string) *conversions.Edge {
	for _, e := range m.graph.Edges() {
		if e.From == from && e.To == to && e.PluginID == pluginID {
			return &e
		}
	}
	return nil
}

// extractFileBytes 提取 params 顶层 file 字段内容（string 路径 → 内容字节）。
// 非 string / 空 / 读取失败 → nil（无 file 分量）。
func extractFileBytes(params json.RawMessage) []byte {
	var pf struct {
		File any `json:"file"`
	}
	if err := json.Unmarshal(params, &pf); err != nil {
		return nil
	}
	s, ok := pf.File.(string)
	if !ok || s == "" {
		return nil
	}
	b, err := os.ReadFile(s)
	if err != nil {
		return nil
	}
	return b
}
