// conversion_cases_test.go：M4 E 段 conversion 编排器用例（§16.1；
// PLAN-M4 E 段判据）——
//   - TestConversionGraphViews：图视图透传 + path 参数补全响应形态断言
//   - TestConversionConvert：registry.graph.path 多跳端到端（md→docx→pdf，
//     中跳 lazy 拉起）+ 结果/路径形态
//   - TestConversionBatch：批量转换并发互不串扰
//   - TestConversionUnreachable：不可达 → E_TOOL_UNAVAILABLE（§5.8）
package harness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// assembleConversionPlugin 把 conversion 编排器装配进临时 root。
func assembleConversionPlugin(t *testing.T, root string) {
	t.Helper()
	dst := filepath.Join(root, "plugins", "conversion")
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
	cp(filepath.Join(repoRoot, "plugins", "conversion", "manifest.json"), "manifest.json")
	cp(conversionExe, "conversion.exe")
}

// startConversionOctd 起带 graph 三插件 + conversion 的 octd。
func startConversionOctd(t *testing.T) *octdInstance {
	root := t.TempDir()
	assembleGraphPlugins(t, root, [3]string{graphExeMD2DOCX, graphExeDOCX2PDF, graphExeDirect})
	assembleConversionPlugin(t, root)
	return startOctd(t, root, "normal", nil)
}

// conversionCall 调 conversion 插件方法并解析结果。
func conversionCall(t *testing.T, hc *hostClient, id any, method string, params any, timeout time.Duration) (envelope, map[string]any) {
	t.Helper()
	resp, err := hc.call(id, "plugin.call", map[string]any{
		"pluginId": "conversion", "method": method, "params": params,
	}, timeout)
	if err != nil {
		t.Fatalf("plugin.call conversion.%s: %v", method, err)
	}
	if resp.Error != nil {
		t.Fatalf("conversion.%s 返回错误: %+v", method, resp.Error)
		return resp, nil
	}
	var out map[string]any
	if err := json.Unmarshal(resp.Result, &out); err != nil {
		t.Fatalf("conversion.%s 结果解析: %v（%s）", method, err, resp.Result)
	}
	return resp, out
}

// TestConversionGraphViews：graph 透传（nodes/edges 非空）+ reachable +
// path 参数补全（逐跳 estMs/costMs + totalCostMs 累加）。
func TestConversionGraphViews(t *testing.T) {
	inst := startConversionOctd(t)
	hc := inst.client

	// graph：nodes + edges 视图透传。
	_, g := conversionCall(t, hc, 1, "graph", map[string]any{}, 10*time.Second)
	if g["ok"] != true {
		t.Fatalf("graph 应 ok: %+v", g)
	}
	nodes, _ := g["nodes"].([]any)
	edges, _ := g["edges"].([]any)
	if len(nodes) == 0 || len(edges) == 0 {
		t.Fatalf("graph 视图缺 nodes/edges: %+v", g)
	}

	// reachable：md 可达 docx/pdf。
	_, r := conversionCall(t, hc, 2, "reachable", map[string]any{"from": "md"}, 10*time.Second)
	tos, _ := r["to"].([]any)
	has := func(s string) bool {
		for _, v := range tos {
			if v == s {
				return true
			}
		}
		return false
	}
	if !has("docx") || !has("pdf") {
		t.Fatalf("reachable(md) 应含 docx/pdf: %+v", tos)
	}

	// path：参数补全响应形态断言（逐跳 estMs + 边级 costMs + 累计）。
	_, p := conversionCall(t, hc, 3, "path", map[string]any{"from": "md", "to": "pdf"}, 10*time.Second)
	if p["found"] != true || p["inPlace"] != false {
		t.Fatalf("md→pdf 应可寻路非原地: %+v", p)
	}
	hops, _ := p["hops"].([]any)
	if len(hops) != 2 {
		t.Fatalf("hops 应两跳: %+v", p["hops"])
	}
	h0, _ := hops[0].(map[string]any)
	h1, _ := hops[1].(map[string]any)
	if h0["from"] != "md" || h0["to"] != "docx" || h0["pluginId"] != "conv.md2docx" {
		t.Fatalf("hop0 形态不符: %+v", h0)
	}
	if h0["estMs"] != float64(800) || h0["costMs"] != float64(800) ||
		h1["estMs"] != float64(250) || h1["costMs"] != float64(250) {
		t.Fatalf("参数补全 estMs/costMs 不符: h0=%+v h1=%+v", h0, h1)
	}
	if p["totalEstMs"] != float64(1050) || p["totalCostMs"] != float64(1050) {
		t.Fatalf("累计断言失败: totalEstMs=%v totalCostMs=%v", p["totalEstMs"], p["totalCostMs"])
	}
}

// TestConversionConvert：registry.call graph:"shortest" 多跳端到端
// （md→docx→pdf 链，中跳 lazy 经 ensureRunning 拉起）+ 响应形态。
func TestConversionConvert(t *testing.T) {
	inst := startConversionOctd(t)
	hc := inst.client

	resp, out := conversionCall(t, hc, 11, "convert", map[string]any{
		"from": "md", "to": "pdf", "params": map[string]any{"text": "hello"},
	}, 30*time.Second)
	if resp.Error != nil {
		t.Fatalf("convert 返回错误: %+v", resp.Error)
	}
	if out["ok"] != true || out["from"] != "md" || out["to"] != "pdf" {
		t.Fatalf("convert 顶层形态不符: %+v", out)
	}
	// 最终结果 = 末跳返回（§10.1 口径：params 原样传递每一跳）。
	result, _ := out["result"].(map[string]any)
	if result["out"] != "pdf:hello" {
		t.Fatalf("最终结果 = %+v（应 pdf:hello）", out["result"])
	}
	path, _ := out["path"].([]any)
	if len(path) != 2 {
		t.Fatalf("path 应两跳: %+v", path)
	}
	if out["totalEstMs"] != float64(1050) {
		t.Fatalf("totalEstMs = %v（应 1050）", out["totalEstMs"])
	}
	// 中间跳/末跳 lazy 插件经 ensureRunning 自动拉起（拍板，不得绕过）。
	if !hc.waitPluginState("conv.md2docx", "running", 1, 10*time.Second) {
		t.Fatal("中间跳 lazy 插件未经 ensureRunning 自动拉起")
	}
	if !hc.waitPluginState("conv.docx2pdf", "running", 1, 10*time.Second) {
		t.Fatal("末跳 lazy 插件未自动拉起")
	}
}

// TestConversionBatch：批量转换并发执行、结果按序回填、互不串扰
// （不同 text 参数不得互相污染产物；cacheable 边 key 含 params 不误命中）。
func TestConversionBatch(t *testing.T) {
	inst := startConversionOctd(t)
	hc := inst.client

	_, out := conversionCall(t, hc, 21, "convert", map[string]any{
		"batch": []any{
			map[string]any{"from": "md", "to": "pdf", "params": map[string]any{"text": "a"}},
			map[string]any{"from": "md", "to": "pdf", "params": map[string]any{"text": "b"}},
			map[string]any{"from": "md", "to": "docx", "params": map[string]any{"text": "c"}},
		},
	}, 60*time.Second)
	if out["ok"] != true || out["total"] != float64(3) ||
		out["succeeded"] != float64(3) || out["failed"] != float64(0) {
		t.Fatalf("批量应全成功: %+v", out)
	}
	results, _ := out["results"].([]any)
	if len(results) != 3 {
		t.Fatalf("results 应 3 条: %+v", results)
	}
	want := []string{"pdf:a", "pdf:b", "docx:c"}
	for i, raw := range results {
		r, _ := raw.(map[string]any)
		if r["ok"] != true || r["index"] != float64(i) {
			t.Fatalf("results[%d] 形态不符: %+v", i, r)
		}
		var single struct {
			Result struct {
				Out string `json:"out"`
			} `json:"result"`
		}
		b, _ := json.Marshal(r["result"])
		_ = json.Unmarshal(b, &single)
		if single.Result.Out != want[i] {
			t.Fatalf("results[%d] 串扰：out=%q 应 %q", i, single.Result.Out, want[i])
		}
	}
}

// TestConversionUnreachable：不可达转换 → 内核 E_TOOL_UNAVAILABLE 透传
// （§5.8 错误码单源，编排器不伪造错误）。
func TestConversionUnreachable(t *testing.T) {
	inst := startConversionOctd(t)
	hc := inst.client

	resp, err := hc.call(31, "plugin.call", map[string]any{
		"pluginId": "conversion", "method": "convert",
		"params": map[string]any{"from": "pdf", "to": "md", "params": map[string]any{"text": "x"}},
	}, 20*time.Second)
	if err != nil {
		t.Fatalf("plugin.call: %v", err)
	}
	if resp.Error == nil || resp.Error.Code != -32016 || resp.Error.Data.Diag != "E_TOOL_UNAVAILABLE" {
		t.Fatalf("pdf→md 不可达应 E_TOOL_UNAVAILABLE(-32016): %+v", resp.Error)
	}
}
