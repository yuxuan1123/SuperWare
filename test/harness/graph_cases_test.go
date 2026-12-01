// graph_cases.go：M3 B 段转化域图服务用例（§10；PLAN-M3 B 段判据）——
//   - TestGraphPathAndCall：三插件链（中间跳 lazy）graph.path 最短断言 +
//     registry.call graph:"shortest" 端到端（lazy 经 ensureRunning 拉起）
//   - TestGraphCacheHit：cacheable 边第二次同参调用命中 {cached:true}
//   - TestGraphHopFailure：中跳崩溃 → 错误沿链回传且 data.hop 指向失败跳
//
// 热插拔断言（plugin.remove 后图边消失）挂 M4 回归——plugin.remove 仍为
// -32601（用户拍板）；B 段由 conversions/registry_test 的 BuildEdges 重建
// 单测覆盖「增删插件 → 边集变化」语义（§10.1 热插拔即时反映）。
package harness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// graphPlugin 装配规格。
type graphPlugin struct {
	id       string // 插件目录名（= 插件 id）
	manifest string // examples/graphplug/ 下的 manifest 文件名
	entry    string // 插件目录内的 exe 名
}

var graphPlugins = []graphPlugin{
	{"conv.md2docx", "manifest-md2docx.json", "graph-md2docx.exe"},
	{"conv.docx2pdf", "manifest-docx2pdf.json", "graph-docx2pdf.exe"},
	{"conv.md2pdf-direct", "manifest-md2pdf-direct.json", "graph-direct.exe"},
}

// assembleGraphPlugins 把三个 graph 插件装配进临时 root（§4.2 布局）。
// exe 源由 TestMain 构建，经各元素 exeSrc 传入（避免包初始化顺序依赖）。
func assembleGraphPlugins(t *testing.T, root string, exes [3]string) {
	t.Helper()
	for i, spec := range graphPlugins {
		dst := filepath.Join(root, "plugins", spec.id)
		if err := os.MkdirAll(dst, 0o755); err != nil {
			t.Fatal(err)
		}
		cp := func(src, name string) {
			b, err := os.ReadFile(src)
			if err != nil {
				t.Fatalf("读 %s: %v", src, err)
			}
			if err := os.WriteFile(filepath.Join(dst, name), b, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		cp(filepath.Join(repoRoot, "examples", "graphplug", spec.manifest), "manifest.json")
		cp(exes[i], spec.entry)
	}
}

// graphPathResp 是 registry.graph.path 响应。
type graphPathResp struct {
	Hops []struct {
		From     string `json:"from"`
		To       string `json:"to"`
		PluginID string `json:"pluginId"`
		Method   string `json:"method"`
		EstMs    int64  `json:"estMs"`
		Cached   bool   `json:"cached"`
	} `json:"hops"`
	TotalEstMs int64 `json:"totalEstMs"`
	InPlace    bool  `json:"inPlace"`
	Found      bool  `json:"found"`
}

// callGraphResp 是 registry.call graph 模式响应。
type callGraphResp struct {
	Result json.RawMessage `json:"result"`
	Path   []struct {
		PluginID string `json:"pluginId"`
		Method   string `json:"method"`
		EstMs    int64  `json:"estMs"`
		Cached   bool   `json:"cached"`
	} `json:"path"`
	Cached bool `json:"cached"`
}

// waitPluginState 等待指定插件第 n 个 plugin.state=state 事件（§5.7）。
func (hc *hostClient) waitPluginState(pluginID, state string, wantCount int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		hc.seenMu.Lock()
		n := 0
		for _, e := range hc.seen {
			var p struct {
				Type string    `json:"type"`
				Data eventData `json:"data"`
			}
			if json.Unmarshal(e.Params, &p) == nil && p.Type == "plugin.state" &&
				p.Data.PluginID == pluginID && p.Data.State == state {
				n++
			}
		}
		hc.seenMu.Unlock()
		if n >= wantCount {
			return true
		}
		time.Sleep(200 * time.Millisecond)
	}
	return false
}

func startGraphOctd(t *testing.T, envPatch map[string]string) *octdInstance {
	root := t.TempDir()
	assembleGraphPlugins(t, root, [3]string{graphExeMD2DOCX, graphExeDOCX2PDF, graphExeDirect})
	return startOctd(t, root, "normal", envPatch)
}

// TestGraphPathAndCall：§10.2 最短路径（两跳 1050 胜直连 5000）+ §10.1
// 多跳编排端到端 + 中间跳 lazy 经 ensureRunning 自动拉起（拍板）。
func TestGraphPathAndCall(t *testing.T) {
	inst := startGraphOctd(t, nil)
	hc := inst.client

	// graph.path：Dijkstra 选两跳（800+250=1050）而非直连 5000。
	resp, err := hc.call(11, "registry.graph.path", map[string]any{"from": "md", "to": "pdf"}, 10*time.Second)
	if err != nil {
		t.Fatalf("graph.path: %v", err)
	}
	if resp.Error != nil {
		t.Fatalf("graph.path 返回错误: %+v", resp.Error)
	}
	var pr graphPathResp
	if err := json.Unmarshal(resp.Result, &pr); err != nil {
		t.Fatalf("graph.path 解析: %v", err)
	}
	if !pr.Found || pr.InPlace {
		t.Fatalf("md→pdf 应可寻路非原地: %+v", pr)
	}
	if pr.TotalEstMs != 1050 {
		t.Fatalf("totalEstMs = %d（应 1050：两跳 800+250 胜直连 5000）", pr.TotalEstMs)
	}
	if len(pr.Hops) != 2 ||
		pr.Hops[0].PluginID != "conv.md2docx" || pr.Hops[1].PluginID != "conv.docx2pdf" {
		t.Fatalf("逐跳 = %+v（应 md2docx → docx2pdf）", pr.Hops)
	}
	if pr.Hops[0].EstMs != 800 || pr.Hops[1].EstMs != 250 {
		t.Fatalf("逐跳 estMs = %d/%d（应 800/250，每边各含基价）", pr.Hops[0].EstMs, pr.Hops[1].EstMs)
	}

	// 寻路不拉起插件：lazy 仍是 registered（§7.3）。
	if hc.waitPluginState("conv.md2docx", "running", 1, 500*time.Millisecond) {
		t.Fatal("graph.path 不应拉起 lazy 插件")
	}

	// 多跳编排端到端：中间跳 lazy 经 ensureRunning 自动拉起。
	resp, err = hc.call(12, "registry.call", map[string]any{
		"graph": "shortest", "from": "md", "to": "pdf",
		"params": map[string]any{"text": "hi"},
	}, 20*time.Second)
	if err != nil {
		t.Fatalf("registry.call graph: %v", err)
	}
	if resp.Error != nil {
		t.Fatalf("registry.call 返回错误: %+v", resp.Error)
	}
	var cr callGraphResp
	if err := json.Unmarshal(resp.Result, &cr); err != nil {
		t.Fatalf("call 解析: %v", err)
	}
	var out struct {
		Out string `json:"out"`
	}
	if err := json.Unmarshal(cr.Result, &out); err != nil || out.Out != "pdf:hi" {
		t.Fatalf("最终结果 = %q（应 docx2pdf 输出 pdf:hi）", cr.Result)
	}
	if len(cr.Path) != 2 || cr.Cached {
		t.Fatalf("path = %+v cached=%v（应两跳且首调不命中）", cr.Path, cr.Cached)
	}
	// 中间跳 lazy 已自动拉起（ensureRunning，不得绕过）。
	if !hc.waitPluginState("conv.md2docx", "running", 1, 10*time.Second) {
		t.Fatal("中间跳 lazy 插件未经 ensureRunning 自动拉起")
	}
	if !hc.waitPluginState("conv.docx2pdf", "running", 1, 10*time.Second) {
		t.Fatal("末跳 lazy 插件未自动拉起")
	}
}

// TestGraphCacheHit：§10.3 cacheable 边第二次同参调用命中 {cached:true}；
// 参数变化不命中（key = sha256(from|to|params|file)）。
func TestGraphCacheHit(t *testing.T) {
	inst := startGraphOctd(t, nil)
	hc := inst.client
	call := func(id any, params map[string]any) callGraphResp {
		t.Helper()
		resp, err := hc.call(id, "registry.call", map[string]any{
			"graph": "shortest", "from": "md", "to": "pdf", "params": params,
		}, 20*time.Second)
		if err != nil {
			t.Fatalf("registry.call: %v", err)
		}
		if resp.Error != nil {
			t.Fatalf("registry.call 返回错误: %+v", resp.Error)
		}
		var cr callGraphResp
		if err := json.Unmarshal(resp.Result, &cr); err != nil {
			t.Fatal(err)
		}
		return cr
	}
	first := call(21, map[string]any{"text": "same"})
	if first.Cached {
		t.Fatal("首次调用不应命中缓存")
	}
	second := call(22, map[string]any{"text": "same"})
	if !second.Cached {
		t.Fatal("同参二次调用应命中缓存（md2docx 边 cacheable:true）")
	}
	if second.Path[0].Cached != true || second.Path[1].Cached {
		t.Fatalf("逐跳 cached = %+v（应仅第一跳命中）", second.Path)
	}
	// 参数变化 → key 变 → 不命中。
	third := call(23, map[string]any{"text": "different"})
	if third.Cached {
		t.Fatal("参数变化不应命中缓存")
	}
}

// TestGraphHopFailure：§10.2 中跳崩溃 → 错误沿链回传且 data.hop 指向失败跳。
func TestGraphHopFailure(t *testing.T) {
	inst := startGraphOctd(t, map[string]string{"GRAPH_FAIL": "1"})
	hc := inst.client
	resp, err := hc.call(31, "registry.call", map[string]any{
		"graph": "shortest", "from": "md", "to": "pdf",
		"params": map[string]any{"text": "hi"},
	}, 20*time.Second)
	if err != nil {
		t.Fatalf("registry.call: %v", err)
	}
	if resp.Error == nil {
		t.Fatal("中跳崩溃应返回错误")
	}
	if resp.Error.Data.Diag != "E_PLUGIN_CRASHED" {
		t.Fatalf("diag = %q（应 E_PLUGIN_CRASHED）", resp.Error.Data.Diag)
	}
	if resp.Error.Data.Hop == nil || *resp.Error.Data.Hop != 1 {
		t.Fatalf("data.hop = %+v（应指向失败跳序号 1，即 conv.docx2pdf）", resp.Error.Data.Hop)
	}
}

// TestGraphUnreachable：不可达调用 → E_TOOL_UNAVAILABLE（无可用转换路径）。
func TestGraphUnreachable(t *testing.T) {
	inst := startGraphOctd(t, nil)
	hc := inst.client
	resp, err := hc.call(41, "registry.call", map[string]any{
		"graph": "shortest", "from": "pdf", "to": "md",
		"params": map[string]any{},
	}, 10*time.Second)
	if err != nil {
		t.Fatalf("registry.call: %v", err)
	}
	if resp.Error == nil || resp.Error.Data.Diag != "E_TOOL_UNAVAILABLE" {
		t.Fatalf("pdf→md 不可达应 E_TOOL_UNAVAILABLE: %+v", resp.Error)
	}
}
