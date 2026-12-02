package lifecycle

// registry_plugin.go：插件面 registry.* 分派（M4 E 段，文档外扩展——
// §5.6.2 规定插件经 registry.call 跨插件调用（§11.4 channel.call），
// 此前 OnPluginRequest 未接 registry.* 前缀、一律 -32601，E 段落地）。
//
// 开放集（插件面）：
//   - registry.call（name 模式 + graph:"shortest" 模式，与宿主面同形态）
//   - registry.graph.nodes/edges/path/reachable（conversion 渲染可达图）
//   - registry.capabilities.list / registry.models.list（gateway 路由）
//
// 不开放（宿主面专属，插件走 gate.*）：registry.models.pin/acquire/release/
// switch、registry.list、plugin.* 等。模型操作插件经 gate.model_acquire/
// model_ensure（§13.2 权限接线），不得绕过。

import (
	"encoding/json"

	"superware/kernel/internal/errs"
)

// handleRegistryRequest 分派插件面 registry.* 请求（§5.6.2/§11.4）。
// 响应经 respondGate 写出（写锁串行、失败静默，同 gate.* 口径）。
func (p *Plugin) handleRegistryRequest(id json.RawMessage, method string, params json.RawMessage) {
	res, e := p.mgr.registryPluginCall(method, params)
	p.respondGate(id, res, e)
}

// registryPluginCall 执行插件面 registry.* 方法（与宿主面 server.go 同
// 响应形态；无 schema 前置校验——插件面参数宽松解析，与 gate.* 同口径）。
func (m *Manager) registryPluginCall(method string, params json.RawMessage) (any, *errs.Error) {
	switch method {
	case "registry.call":
		var rc struct {
			Name      string          `json:"name"`
			Params    json.RawMessage `json:"params"`
			TimeoutMs int64           `json:"timeoutMs"`
			Graph     string          `json:"graph"`
			From      string          `json:"from"`
			To        string          `json:"to"`
		}
		_ = json.Unmarshal(params, &rc)
		if rc.Name != "" {
			result, e := m.CallFunc(rc.Name, rc.Params, rc.TimeoutMs)
			if e != nil {
				return nil, e
			}
			return map[string]any{"result": json.RawMessage(result)}, nil
		}
		if rc.Graph != "shortest" {
			return nil, errs.InvalidParams("registry.call 需 name 或 graph:\"shortest\"（§5.6/§10.1）")
		}
		if rc.From == "" || rc.To == "" {
			return nil, errs.InvalidParams("registry.call graph 模式需 from/to")
		}
		result, hops, cached, e := m.CallGraph(rc.From, rc.To, rc.Params, rc.TimeoutMs)
		if e != nil {
			return nil, e
		}
		return map[string]any{
			"result": json.RawMessage(result), "path": hops, "cached": cached,
		}, nil
	case "registry.graph.nodes":
		return map[string]any{"nodes": m.GraphNodes()}, nil
	case "registry.graph.edges":
		return map[string]any{"edges": m.GraphEdges()}, nil
	case "registry.graph.path":
		var gp struct {
			From string `json:"from"`
			To   string `json:"to"`
		}
		_ = json.Unmarshal(params, &gp)
		path := m.GraphPath(gp.From, gp.To)
		if !path.Found {
			return map[string]any{
				"hops": []any{}, "totalEstMs": 0, "inPlace": false, "found": false,
			}, nil
		}
		return map[string]any{
			"hops": path.Hops, "totalEstMs": path.TotalMs,
			"inPlace": path.InPlace, "found": true,
		}, nil
	case "registry.graph.reachable":
		var gr struct {
			From string `json:"from"`
		}
		_ = json.Unmarshal(params, &gr)
		return map[string]any{
			"from": gr.From, "to": m.GraphReachable(gr.From),
		}, nil
	case "registry.capabilities.list":
		return m.CapabilitiesList(), nil
	case "registry.models.list":
		return m.ModelsList(), nil
	default:
		return nil, errs.MethodNotFound(method)
	}
}
