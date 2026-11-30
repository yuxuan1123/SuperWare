// Package conversions 实现 §10 转化域图服务（内核统一持有转化图）。
//
// M3 A 段只立类型与包边界；B 段填充建图/寻路/缓存逻辑。设计要点（§10.1–10.3）：
//   - octd 登记时聚合全部 conversions 边，建有向带权图；
//   - 边三型（§10.2）：纯工具边（进 BFS）/ 能力边（原地，不进 BFS）/ 复合边；
//   - 最短路径 = Dijkstra 按 costMs；registry.graph.path 返回逐跳 {pluginId,method,estMs}；
//   - cacheable 边的结果缓存：state/cache/conversions/<sha256(from|to|params|file)>
//     （file 取内容 sha256，已拍板），TTL 7 天 + LRU。
package conversions

// EdgeType 边类型（§10.2 边模型三型）。
type EdgeType int

const (
	// EdgeTool 纯工具边：from→to，requiresCapability 为空，参与 BFS。
	EdgeTool EdgeType = iota + 1
	// EdgeCapability 能力边：格式不变 + 施加能力（txt→txt 翻译），原地边不进 BFS。
	EdgeCapability
	// EdgeComposite 复合边：工具边 + 可选能力（如 pdf→txt 可经 OCR 提质），参与 BFS。
	EdgeComposite
)

// Edge 是图上的一条转化边（§10.2 行）。B 段填充建图逻辑。
type Edge struct {
	From               []string // 源格式集合
	To                 []string // 目标格式集合
	PluginID           string
	Method             string
	RequiresCapability string // 非空 = 能力边/复合边的能力施加
	CostMs             int64  // 权重（缺省按格式估算，文档外扩展，B 段登记）
	Cacheable          bool   // §10.3：内核结果缓存开关
	Type               EdgeType
}

// Hop 是 registry.graph.path 的逐跳（§10.2：{pluginId,method,estMs}）。
type Hop struct {
	PluginID string `json:"pluginId"`
	Method   string `json:"method"`
	EstMs    int64  `json:"estMs"`
}

// Graph 是转化域有向带权图（B 段填充：聚合、BFS、Dijkstra、可达集）。
type Graph struct {
	// edges 全部边（含能力边；BFS/寻路时按 EdgeType 过滤）。
	edges []Edge
}
