package main

// graph.go：conversion 图视图三方法（graph/path/reachable，§16.1 编排器
// 客户端）——图数据一律来自内核 registry.graph.*（§10.1 硬约束：插件
// 不带图数据），本文件只做透传 + 参数补全（path 逐跳 costMs）。

import (
	"context"
	"encoding/json"
	"time"

	sdk "superware/sdk/go"
)

// kernelCtx 视图类调用的统一超时（图视图是内存级短路径，10s 足够）。
const kernelViewTimeout = 10 * time.Second

// handleGraph 返回全量转化图视图：nodes（格式/家族）+ edges（§10.2 边全字段）。
// 响应形态（conversion.graph）：
//
//	{ok:true, nodes:[{format,family}], edges:[{from,to,pluginId,method,
//	 requiresCapability,costMs,cacheable}]}
func handleGraph(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	ctx, cancel := context.WithTimeout(context.Background(), kernelViewTimeout)
	defer cancel()
	nodesRaw, err := ch.CallKernel(ctx, "registry.graph.nodes", map[string]any{})
	if err != nil {
		return nil, kernelErr("registry.graph.nodes", err)
	}
	edgesRaw, err := ch.CallKernel(ctx, "registry.graph.edges", map[string]any{})
	if err != nil {
		return nil, kernelErr("registry.graph.edges", err)
	}
	return map[string]any{
		"ok":    true,
		"nodes": fieldOf(nodesRaw, "nodes"),
		"edges": fieldOf(edgesRaw, "edges"),
	}, nil
}

// handleReachable 单源可达视图（§10.2 registry.graph.reachable 透传）。
func handleReachable(params json.RawMessage, ch *sdk.Channel) (any, error) {
	var p struct {
		From string `json:"from"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.From == "" {
		return nil, paramErr("reachable: from required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), kernelViewTimeout)
	defer cancel()
	raw, err := ch.CallKernel(ctx, "registry.graph.reachable", map[string]any{"from": p.From})
	if err != nil {
		return nil, kernelErr("registry.graph.reachable", err)
	}
	return map[string]any{
		"ok": true, "from": p.From,
		"to": fieldOf(raw, "to"),
	}, nil
}

// pathHop 参数补全后的逐跳条目（内核 hop 全字段 + 边级 costMs）。
type pathHop struct {
	From     string `json:"from"`
	To       string `json:"to"`
	PluginID string `json:"pluginId"`
	Method   string `json:"method"`
	EstMs    int64  `json:"estMs"`
	CostMs   int64  `json:"costMs"`
	Cached   bool   `json:"cached"`
}

// handlePath 求两格式间最短路径（registry.graph.path 透传）+ 参数补全：
// 每跳附边级 costMs（edges 匹配 from/to/pluginId），累计 totalCostMs。
// 不可达 → found:false（非错误，编排器语义）。
func handlePath(params json.RawMessage, ch *sdk.Channel) (any, error) {
	var p struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.From == "" || p.To == "" {
		return nil, paramErr("path: from/to required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), kernelViewTimeout)
	defer cancel()
	raw, err := ch.CallKernel(ctx, "registry.graph.path", map[string]any{"from": p.From, "to": p.To})
	if err != nil {
		return nil, kernelErr("registry.graph.path", err)
	}
	// 边视图：逐跳 costMs 补全数据源。
	edgesRaw, err := ch.CallKernel(ctx, "registry.graph.edges", map[string]any{})
	if err != nil {
		return nil, kernelErr("registry.graph.edges", err)
	}
	costOf := edgeCostMap(edgesRaw)

	var hops []pathHop
	var totalMs, totalCost int64
	rawMap := mapOf(raw)
	inPlace := boolOf(rawMap, "inPlace")
	found := boolOf(rawMap, "found")
	if rawHops, ok := fieldOf(raw, "hops").([]any); ok && found {
		hops = make([]pathHop, 0, len(rawHops))
		for _, h := range rawHops {
			hm, _ := h.(map[string]any)
			hop := pathHop{
				From:     strOf(hm, "from"),
				To:       strOf(hm, "to"),
				PluginID: strOf(hm, "pluginId"),
				Method:   strOf(hm, "method"),
				EstMs:    intOf(hm, "estMs"),
				Cached:   boolOf(hm, "cached"),
			}
			hop.CostMs = costOf[hop.From+"\x00"+hop.To+"\x00"+hop.PluginID]
			totalMs += hop.EstMs
			totalCost += hop.CostMs
			hops = append(hops, hop)
		}
	}
	return map[string]any{
		"ok":          true,
		"from":        p.From,
		"to":          p.To,
		"found":       found,
		"inPlace":     inPlace,
		"hops":        hops,
		"totalEstMs":  totalMs,
		"totalCostMs": totalCost,
	}, nil
}

// edgeCostMap 从 edges 视图建 (from,to,pluginId)→costMs 索引。
func edgeCostMap(edgesRaw any) map[string]int64 {
	out := map[string]int64{}
	list, _ := fieldOf(edgesRaw, "edges").([]any)
	for _, e := range list {
		em, _ := e.(map[string]any)
		key := strOf(em, "from") + "\x00" + strOf(em, "to") + "\x00" + strOf(em, "pluginId")
		out[key] = intOf(em, "costMs")
	}
	return out
}

// ---- any 视图提取小工具（SDK CallKernel 返回 any）----

// fieldOf 从 map[string]any 里取字段；非 map 返回 nil。
func fieldOf(v any, key string) any {
	if m, ok := v.(map[string]any); ok {
		return m[key]
	}
	return nil
}

func strOf(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

func intOf(m map[string]any, key string) int64 {
	switch v := m[key].(type) {
	case float64:
		return int64(v)
	case json.Number:
		i, _ := v.Int64()
		return i
	}
	return 0
}

func boolOf(m map[string]any, key string) bool {
	b, _ := m[key].(bool)
	return b
}
