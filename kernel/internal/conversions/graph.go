// Package conversions 实现 §10 转化域图服务（内核统一持有转化图）。
//
// M3 B 段填充：建图/寻路/缓存。设计要点（§10.1–10.3）：
//   - octd 登记时聚合全部 conversions 边，建有向带权图；
//   - 边三型（§10.2）：纯工具边（进 BFS）/ 能力边（原地，不进 BFS）/ 复合边；
//   - 最短路径 = Dijkstra 按 costMs；registry.graph.path 返回逐跳 {pluginId,method,estMs}；
//   - cacheable 边的结果缓存：state/cache/conversions/<sha256(from|to|params|file)>
//     （file 取内容 sha256，已拍板），TTL 7 天 + LRU（见 cache.go）。
//
// costMs 缺省估算（文档外扩展，§10.2 只说「缺省按格式估算」，规则已
// 用户确认并登记 docs/PROBLEMS.md）：200 基价 + 同族 50 / 近邻族 600 /
// 跨族 1500，任一端属 media 再 +1000；audio/video 合并为单一 media 家族；
// 每条边各含一个基价 200，路径成本 = 各边之和。只保证相对序不承诺绝对值。
package conversions

import (
	"sort"
	"strings"
	"sync"
)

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

// Edge 是图上的一条转化边（§10.2）。manifest 的 from/to 集合在聚合时
// 笛卡尔展开为单格式边（见 registry.go）。
type Edge struct {
	From               string   `json:"from"` // 源格式（已归一化）
	To                 string   `json:"to"`   // 目标格式（已归一化）
	PluginID           string   `json:"pluginId"`
	Method             string   `json:"method"`
	RequiresCapability string   `json:"requiresCapability,omitempty"` // 非空 = 能力边/复合边的能力施加
	CostMs             int64    `json:"costMs"`                       // 该边总权重（缺省估算值在聚合时填充；含基价 200）
	Cacheable          bool     `json:"cacheable"`                    // §10.3：内核结果缓存开关
	Type               EdgeType `json:"-"`
}

// Hop 是 registry.graph.path 的逐跳（§10.2：{pluginId,method,estMs}）。
// From/To/Cached 为编排层附加（缓存命中标记与 key 计算；文档外扩展细节，
// 已登记 PROBLEMS；graphHop schema 未禁附加字段）。
type Hop struct {
	From     string `json:"from,omitempty"`
	To       string `json:"to,omitempty"`
	PluginID string `json:"pluginId"`
	Method   string `json:"method"`
	EstMs    int64  `json:"estMs"`
	Cached   bool   `json:"cached,omitempty"`
}

// Path 是寻路结果（graph.path 语义，§10.2）。
type Path struct {
	Hops    []Hop
	TotalMs int64
	// InPlace：from==to（无需转换；能力施加由 capability-gateway 路由，D 段）。
	InPlace bool
	Found   bool // false = 不可达
}

// NodeInfo 是图节点视图（registry.graph.nodes 条目）。
type NodeInfo struct {
	Format string `json:"format"`
	Family string `json:"family"`
}

// Graph 是转化域有向带权图。并发安全（登记时 Replace 与查询并发）。
type Graph struct {
	mu    sync.RWMutex
	edges []Edge // 全部边（含能力边；寻路时按 EdgeType 过滤）
}

// NewGraph 建空图。
func NewGraph() *Graph { return &Graph{} }

// Replace 全量替换边集（登记时聚合入口调用，§10.1 热插拔即时反映）。
func (g *Graph) Replace(edges []Edge) {
	cp := make([]Edge, len(edges))
	copy(cp, edges)
	g.mu.Lock()
	g.edges = cp
	g.mu.Unlock()
}

// EdgeCount 返回边数（诊断/测试）。
func (g *Graph) EdgeCount() int {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return len(g.edges)
}

// Edges 返回边视图（排序稳定：from,to,pluginId）。
func (g *Graph) Edges() []Edge {
	g.mu.RLock()
	defer g.mu.RUnlock()
	out := make([]Edge, len(g.edges))
	copy(out, g.edges)
	sort.Slice(out, func(i, j int) bool {
		if out[i].From != out[j].From {
			return out[i].From < out[j].From
		}
		if out[i].To != out[j].To {
			return out[i].To < out[j].To
		}
		return out[i].PluginID < out[j].PluginID
	})
	return out
}

// Nodes 返回全部节点（格式集合 + 家族），排序稳定。
func (g *Graph) Nodes() []NodeInfo {
	g.mu.RLock()
	defer g.mu.RUnlock()
	set := map[string]family{}
	for _, e := range g.edges {
		set[e.From] = familyOf(e.From)
		set[e.To] = familyOf(e.To)
	}
	out := make([]NodeInfo, 0, len(set))
	for f, fam := range set {
		out = append(out, NodeInfo{Format: f, Family: fam.String()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Format < out[j].Format })
	return out
}

// Path 计算最短路径（Dijkstra 按 CostMs，§10.2）。
// 归一化后 from==to 时返回 InPlace 空路径（无需转换）。
func (g *Graph) Path(from, to string) Path {
	from, to = NormalizeFormat(from), NormalizeFormat(to)
	if from == "" || to == "" {
		return Path{Found: false}
	}
	if from == to {
		return Path{Hops: nil, TotalMs: 0, InPlace: true, Found: true}
	}
	// 邻接表：仅工具边/复合边参与寻路（§10.2 能力边原地不进 BFS）。
	type adj struct {
		to   string
		edge Edge
	}
	g.mu.RLock()
	adjmap := map[string][]adj{}
	for _, e := range g.edges {
		if e.Type == EdgeCapability {
			continue
		}
		adjmap[e.From] = append(adjmap[e.From], adj{to: e.To, edge: e})
	}
	g.mu.RUnlock()

	dist := map[string]int64{from: 0}
	prev := map[string]Edge{}
	visited := map[string]bool{}
	for {
		// 取未访问最小 dist 节点（图小，线性扫描足够；Dijkstra 语义不变）。
		cur := ""
		var best int64 = -1
		for n, d := range dist {
			if visited[n] {
				continue
			}
			if best < 0 || d < best {
				best, cur = d, n
			}
		}
		if cur == "" {
			break
		}
		visited[cur] = true
		if cur == to {
			break
		}
		for _, a := range adjmap[cur] {
			if visited[a.to] {
				continue
			}
			nd := dist[cur] + a.edge.CostMs
			if d, ok := dist[a.to]; !ok || nd < d {
				dist[a.to] = nd
				prev[a.to] = a.edge
			}
		}
	}
	d, ok := dist[to]
	if !ok {
		return Path{Found: false}
	}
	// 回溯逐跳。
	var hops []Hop
	for cur := to; cur != from; {
		e := prev[cur]
		hops = append(hops, Hop{From: e.From, To: e.To,
			PluginID: e.PluginID, Method: e.Method, EstMs: e.CostMs})
		cur = e.From
	}
	for i, j := 0, len(hops)-1; i < j; i, j = i+1, j-1 {
		hops[i], hops[j] = hops[j], hops[i]
	}
	return Path{Hops: hops, TotalMs: d, Found: true}
}

// Reachable 返回 from 可达的格式集合（BFS，不含 from 自身，§10.1 可达性地图）。
func (g *Graph) Reachable(from string) []string {
	from = NormalizeFormat(from)
	if from == "" {
		return nil
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	visited := map[string]bool{from: true}
	queue := []string{from}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, e := range g.edges {
			if e.From != cur || e.Type == EdgeCapability {
				continue
			}
			if !visited[e.To] {
				visited[e.To] = true
				queue = append(queue, e.To)
			}
		}
	}
	var out []string
	for f := range visited {
		if f != from {
			out = append(out, f)
		}
	}
	sort.Strings(out)
	return out
}

// ---- format 归一化与家族（costMs 估算，文档外扩展已登记 PROBLEMS）----

// NormalizeFormat 归一化格式标识：小写、去首尾空白、去前导 '.'。
func NormalizeFormat(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimPrefix(s, ".")
	return s
}

// family 格式家族（开放集合；audio/video 合并为单一 media 家族——用户裁决）。
type family int

const (
	famUnknown family = iota
	famMarkup
	famText
	famOffice
	famData
	famImage
	famMedia // audio + video 合并（用户裁决：mediaPenalty 判定任一端属 media）
	famCode
	famArchive
	famBinary
)

func (f family) String() string {
	switch f {
	case famMarkup:
		return "markup"
	case famText:
		return "text"
	case famOffice:
		return "office"
	case famData:
		return "data"
	case famImage:
		return "image"
	case famMedia:
		return "media"
	case famCode:
		return "code"
	case famArchive:
		return "archive"
	case famBinary:
		return "binary"
	default:
		return "unknown"
	}
}

// familyTable 是家族开放集合（草案经用户认可；未收录归 unknown）。
var familyTable = map[string]family{
	// markup
	"md": famMarkup, "markdown": famMarkup, "html": famMarkup, "htm": famMarkup,
	"rst": famMarkup, "tex": famMarkup, "latex": famMarkup, "org": famMarkup,
	"asciidoc": famMarkup, "xml": famMarkup, "epub": famMarkup,
	// text
	"txt": famText, "log": famText, "srt": famText, "vtt": famText,
	"ass": famText, "lrc": famText, "nfo": famText,
	// office
	"docx": famOffice, "doc": famOffice, "pptx": famOffice, "ppt": famOffice,
	"xlsx": famOffice, "xls": famOffice, "odt": famOffice, "odp": famOffice,
	"ods": famOffice, "pdf": famOffice, "rtf": famOffice,
	// data
	"json": famData, "yaml": famData, "yml": famData, "toml": famData,
	"ini": famData, "csv": famData, "tsv": famData, "sqlite": famData,
	"parquet": famData, "arrow": famData,
	// image
	"png": famImage, "jpg": famImage, "jpeg": famImage, "webp": famImage,
	"gif": famImage, "bmp": famImage, "tiff": famImage, "tif": famImage,
	"svg": famImage, "heic": famImage, "avif": famImage, "ico": famImage,
	// media（audio + video 合并，用户裁决）
	"mp3": famMedia, "wav": famMedia, "flac": famMedia, "aac": famMedia,
	"ogg": famMedia, "opus": famMedia, "m4a": famMedia, "wma": famMedia,
	"mp4": famMedia, "mkv": famMedia, "webm": famMedia, "avi": famMedia,
	"mov": famMedia, "wmv": famMedia, "flv": famMedia, "ts": famMedia,
	"m3u8": famMedia,
	// code（"ts" 归 media=MPEG-TS 流，TypeScript 全称 "typescript" 归 unknown
	// ——草案双指冲突裁决，见 docs/PROBLEMS.md B 段条目）
	"go": famCode, "py": famCode, "js": famCode, "c": famCode,
	"cpp": famCode, "h": famCode, "java": famCode, "rs": famCode,
	"sh": famCode, "ps1": famCode,
	// archive
	"zip": famArchive, "7z": famArchive, "rar": famArchive, "tar": famArchive,
	"gz": famArchive, "bz2": famArchive, "xz": famArchive, "zst": famArchive,
	// binary
	"exe": famBinary, "dll": famBinary, "bin": famBinary, "dat": famBinary,
	"iso": famBinary,
}

func familyOf(f string) family {
	if fam, ok := familyTable[NormalizeFormat(f)]; ok {
		return fam
	}
	return famUnknown
}

// nearPair 近邻族五对（用户确认维持不增不减）：
// markup↔text、markup↔office、office↔text、text↔data、office↔data。
func nearPair(a, b family) bool {
	type pair struct{ x, y family }
	switch (pair{a, b}) {
	case pair{famMarkup, famText}, pair{famText, famMarkup},
		pair{famMarkup, famOffice}, pair{famOffice, famMarkup},
		pair{famOffice, famText}, pair{famText, famOffice},
		pair{famText, famData}, pair{famData, famText},
		pair{famOffice, famData}, pair{famData, famOffice}:
		return true
	}
	return false
}

// EstimateCostMs 缺省估算（§10.2「缺省按格式估算」的落地表）：
// costMs = 200 + dist + mediaPenalty；每边各含一个基价 200。
// 空格式返回 0（聚合时跳过该边）。
func EstimateCostMs(from, to string) int64 {
	from, to = NormalizeFormat(from), NormalizeFormat(to)
	if from == "" || to == "" {
		return 0
	}
	cost := int64(200)
	f1, f2 := familyOf(from), familyOf(to)
	switch {
	case f1 == f2:
		cost += 50
	case nearPair(f1, f2):
		cost += 600
	default:
		cost += 1500
	}
	if f1 == famMedia || f2 == famMedia {
		cost += 1000
	}
	return cost
}
