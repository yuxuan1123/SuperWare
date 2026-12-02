// gateway_cases_test.go：M4 E 段 capability-gateway 用例（§16.2；
// PLAN-M4 E 段判据）——
//   - TestGatewayInvokeRoute：invoke 路由（ocr/translate 能力 → provider 命中）
//   - TestGatewayDowngrade：降级链（provider 崩溃 → 次选成功，hop/provider/tried 标注）
//   - TestGatewayPrefsPersist：setPreference 持久化 + status 回读 + 重启回读
//   - TestGatewayWarmup：warmup 触发 gate.model_ensure（模型视图 ready 回归）
//   - TestGatewayErrorCodes：错误码全表（§5.8 单源校验）
//   - TestConversionInPlace：conversion 原地能力 → gateway 路由端到端
package harness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// gwPlugin 装配规格。
type gwPlugin struct {
	id       string // 插件目录名（= 插件 id）
	manifest string // examples/gwplug/ 下的 manifest 文件名
	entry    string // 插件目录内的 exe 名
}

var gwPlugins = []gwPlugin{
	{"gw-ocr-primary", "manifest-ocr-primary.json", "gw-ocr-primary.exe"},
	{"gw-ocr-fallback", "manifest-ocr-fallback.json", "gw-ocr-fallback.exe"},
	{"gw-trans-provider", "manifest-trans-provider.json", "gw-trans-provider.exe"},
	{"gw-io-err", "manifest-io-err.json", "gw-io-err.exe"},
}

// assembleGatewayPlugins 把 capability-gateway + gwplug 四角色装配进临时
// root，并按 grants 授权 local_model（warmup 用）。
func assembleGatewayPlugins(t *testing.T, root string, withConversion bool) {
	t.Helper()
	// gateway 插件。
	gwDir := filepath.Join(root, "plugins", "capability-gateway")
	if err := os.MkdirAll(gwDir, 0o755); err != nil {
		t.Fatal(err)
	}
	{
		b, err := os.ReadFile(filepath.Join(repoRoot, "plugins", "capability-gateway", "manifest.json"))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(gwDir, "manifest.json"), b, 0o644); err != nil {
			t.Fatal(err)
		}
		b, err = os.ReadFile(gatewayExe)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(gwDir, "capability-gateway.exe"), b, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// gwplug 四角色。
	for _, spec := range gwPlugins {
		dst := filepath.Join(root, "plugins", spec.id)
		if err := os.MkdirAll(dst, 0o755); err != nil {
			t.Fatal(err)
		}
		{
			b, err := os.ReadFile(filepath.Join(repoRoot, "examples", "gwplug", spec.manifest))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dst, "manifest.json"), b, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		exeSrc := map[string]string{
			"gw-ocr-primary": gwOcrPrimaryExe, "gw-ocr-fallback": gwOcrFallbackExe,
			"gw-trans-provider": gwTransExe, "gw-io-err": gwIOErrExe,
		}[spec.id]
		b, err := os.ReadFile(exeSrc)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dst, spec.entry), b, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if withConversion {
		assembleConversionPlugin(t, root)
	}
	// 授权：capability-gateway 的 local_model（warmup gate.model_ensure）。
	state := filepath.Join(root, "state")
	if err := os.MkdirAll(state, 0o755); err != nil {
		t.Fatal(err)
	}
	permsDoc := map[string]any{
		"grants": map[string][]string{"capability-gateway": {"local_model"}},
	}
	b, _ := json.Marshal(permsDoc)
	if err := os.WriteFile(filepath.Join(state, "perms.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// startGatewayOctd 起带 gateway + gwplug 的 octd（envPatch 可注入 GW_FAIL）。
func startGatewayOctd(t *testing.T, withConversion bool, envPatch map[string]string) *octdInstance {
	root := t.TempDir()
	assembleGatewayPlugins(t, root, withConversion)
	return startOctd(t, root, "normal", envPatch)
}

// gatewayCall 调 capability-gateway 插件方法并解析结果。
func gatewayCall(t *testing.T, hc *hostClient, id any, method string, params any, timeout time.Duration) (envelope, map[string]any) {
	t.Helper()
	resp, err := hc.call(id, "plugin.call", map[string]any{
		"pluginId": "capability-gateway", "method": method, "params": params,
	}, timeout)
	if err != nil {
		t.Fatalf("plugin.call capability-gateway.%s: %v", method, err)
	}
	if resp.Error != nil {
		return resp, nil
	}
	var out map[string]any
	if err := json.Unmarshal(resp.Result, &out); err != nil {
		t.Fatalf("capability-gateway.%s 结果解析: %v（%s）", method, err, resp.Result)
	}
	return resp, out
}

// invokeOCR 调 invoke ocr 能力（method=convert）。
func invokeOCR(t *testing.T, hc *hostClient, id any, params any, timeout time.Duration) map[string]any {
	t.Helper()
	_, out := gatewayCall(t, hc, id, "invoke", map[string]any{
		"capability": "ocr", "method": "convert", "params": params,
	}, timeout)
	return out
}

// TestGatewayInvokeRoute：invoke 路由（ocr/translate 能力 → 默认 provider
// 命中，§16.2 provider 选择 = registry.capabilities.list + models 视图）。
func TestGatewayInvokeRoute(t *testing.T) {
	inst := startGatewayOctd(t, false, nil)
	hc := inst.client

	out := invokeOCR(t, hc, 1, map[string]any{"text": "hi"}, 30*time.Second)
	if out["ok"] != true || out["capability"] != "ocr" {
		t.Fatalf("invoke ocr 顶层形态不符: %+v", out)
	}
	if out["provider"] != "gw-ocr-primary" || out["hop"] != float64(0) {
		t.Fatalf("ocr 默认 provider 应 gw-ocr-primary hop=0: %+v", out)
	}
	result, _ := out["result"].(map[string]any)
	if result["text"] != "OCR:hi" {
		t.Fatalf("ocr 结果不符: %+v", out["result"])
	}

	// translate 能力 → gw-trans-provider。
	_, out = gatewayCall(t, hc, 2, "invoke", map[string]any{
		"capability": "translate", "method": "convert", "params": map[string]any{"text": "hello"},
	}, 30*time.Second)
	if out["ok"] != true || out["provider"] != "gw-trans-provider" {
		t.Fatalf("translate 默认 provider 应 gw-trans-provider: %+v", out)
	}
	result, _ = out["result"].(map[string]any)
	if result["text"] != "TR:hello" {
		t.Fatalf("translate 结果不符: %+v", out["result"])
	}
}

// TestGatewayDowngrade：降级链——provider 崩溃（GW_FAIL=1 → 首选 exit(1)）
// → 次选成功；data.hop/provider/tried 标注（§16.2 providerChain 依次重试）。
func TestGatewayDowngrade(t *testing.T) {
	inst := startGatewayOctd(t, false, map[string]string{"GW_FAIL": "1"})
	hc := inst.client

	// 配置降级链：首选崩溃 → 次选。
	_, sp := gatewayCall(t, hc, 1, "setPreference", map[string]any{
		"capability": "ocr",
		"preference": map[string]any{"providerChain": "gw-ocr-primary,gw-ocr-fallback"},
	}, 10*time.Second)
	if sp["ok"] != true {
		t.Fatalf("setPreference 失败: %+v", sp)
	}

	out := invokeOCR(t, hc, 2, map[string]any{"text": "hi"}, 30*time.Second)
	if out["ok"] != true {
		t.Fatalf("降级后应成功: %+v", out)
	}
	if out["provider"] != "gw-ocr-fallback" || out["hop"] != float64(1) {
		t.Fatalf("降级链应命中次选 hop=1: %+v", out)
	}
	tried, _ := out["tried"].([]any)
	if len(tried) != 2 || tried[0] != "gw-ocr-primary" || tried[1] != "gw-ocr-fallback" {
		t.Fatalf("tried 标注不符: %+v", tried)
	}
	result, _ := out["result"].(map[string]any)
	if result["text"] != "OCR-FB:hi" {
		t.Fatalf("次选结果不符: %+v", out["result"])
	}
	// 崩溃 provider 有 crashed 审计（§6.4 白名单外退出码）。
	if _, ok := waitAudit(t, inst.root, "gw-ocr-primary", "crashed", 15*time.Second); !ok {
		t.Fatal("首选 provider 崩溃应留 crashed 审计")
	}
}

// TestGatewayPrefsPersist：setPreference 持久化（插件数据区偏好文件）+
// status 回读 + 重启 octd 后偏好仍生效（§16.2）。
func TestGatewayPrefsPersist(t *testing.T) {
	root := t.TempDir()
	assembleGatewayPlugins(t, root, false)
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client

	_, sp := gatewayCall(t, hc, 1, "setPreference", map[string]any{
		"capability": "ocr",
		"preference": map[string]any{
			"preferredProvider": "gw-ocr-fallback",
			"providerChain":     "gw-ocr-fallback,gw-ocr-primary",
			"fast":              "gw-ocr-fallback:gw-ocr-fb-model",
			"allowVramDegrade":  true,
		},
	}, 10*time.Second)
	if sp["ok"] != true {
		t.Fatalf("setPreference 失败: %+v", sp)
	}
	pref, _ := sp["preference"].(map[string]any)
	if pref["preferredProvider"] != "gw-ocr-fallback" || pref["allowVramDegrade"] != true {
		t.Fatalf("setPreference 回读不符: %+v", sp)
	}

	// status 回读。
	_, st := gatewayCall(t, hc, 2, "status", map[string]any{}, 10*time.Second)
	caps, _ := st["capabilities"].(map[string]any)
	ocr, _ := caps["ocr"].(map[string]any)
	chain, _ := ocr["chain"].([]any)
	if len(chain) != 2 || chain[0] != "gw-ocr-fallback" {
		t.Fatalf("status 回读 provider 链不符: %+v", ocr)
	}

	// 偏好文件落盘断言（OCT_PLUGIN_DATA/gateway-preferences.json）。
	prefsPath := filepath.Join(root, "state", "plugins", "capability-gateway", "gateway-preferences.json")
	b, err := os.ReadFile(prefsPath)
	if err != nil {
		t.Fatalf("偏好文件未落盘: %v", err)
	}
	var doc struct {
		Preferences map[string]struct {
			PreferredProvider string `json:"preferredProvider"`
			ProviderChain     string `json:"providerChain"`
		} `json:"preferences"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatalf("偏好文件解析: %v", err)
	}
	if doc.Preferences["ocr"].PreferredProvider != "gw-ocr-fallback" {
		t.Fatalf("偏好文件内容不符: %s", b)
	}

	// 重启 octd（同 root）→ 偏好回读仍生效（持久化断言）。
	_ = inst.cmd.Process.Kill()
	_, _ = inst.cmd.Process.Wait()
	inst2 := startOctd(t, root, "normal", nil)
	hc2 := inst2.client
	_, st2 := gatewayCall(t, hc2, 3, "status", map[string]any{}, 10*time.Second)
	caps2, _ := st2["capabilities"].(map[string]any)
	ocr2, _ := caps2["ocr"].(map[string]any)
	chain2, _ := ocr2["chain"].([]any)
	if len(chain2) != 2 || chain2[0] != "gw-ocr-fallback" {
		t.Fatalf("重启后偏好未回读: %+v", ocr2)
	}
}

// TestGatewayWarmup：warmup 触发 gate.model_ensure（§16.2；fast 档无偏好
// → models.list default 模型回退 → ensure → 模型视图 ready 回归）。
func TestGatewayWarmup(t *testing.T) {
	inst := startGatewayOctd(t, false, nil)
	hc := inst.client

	_, out := gatewayCall(t, hc, 1, "warmup", map[string]any{"capability": "translate"}, 30*time.Second)
	if out["ok"] != true || out["modelId"] != "gw-trans-model" || out["state"] != "ready" {
		t.Fatalf("warmup 应命中 translate 默认模型 gw-trans-model: %+v", out)
	}
	// 模型视图回归：ensure 后 resident 保持 ready（§9.3）。
	resp, err := hc.call(2, "registry.models.list", map[string]any{}, 10*time.Second)
	if err != nil || resp.Error != nil {
		t.Fatalf("registry.models.list: %v %+v", err, resp.Error)
	}
	var list []struct {
		ID    string `json:"id"`
		State string `json:"state"`
	}
	if err := json.Unmarshal(resp.Result, &list); err != nil {
		t.Fatal(err)
	}
	for _, e := range list {
		if e.ID == "gw-trans-model" && e.State != "ready" {
			t.Fatalf("warmup 后 gw-trans-model 应 ready: %+v", e)
		}
	}
}

// TestGatewayErrorCodes：错误码全表（§5.8 单源校验用例）——
//   - 未知能力 → E_INVALID_PARAMS(-32602)
//   - 无 provider 的能力（stt 无声明）→ ok:false + E_TOOL_UNAVAILABLE
//   - 业务错误（provider 返回 E_IO）→ 不降级：ok:false 保留 E_IO 码 +
//     tried 只含首 provider（「换 provider 无意义」语义）
//   - warmup 未知能力 → E_INVALID_PARAMS
func TestGatewayErrorCodes(t *testing.T) {
	inst := startGatewayOctd(t, false, nil)
	hc := inst.client

	// 未知能力（非四能力）→ E_INVALID_PARAMS 错误帧。
	resp, err := hc.call(1, "plugin.call", map[string]any{
		"pluginId": "capability-gateway", "method": "invoke",
		"params": map[string]any{"capability": "speech", "method": "convert", "params": map[string]any{}},
	}, 10*time.Second)
	if err != nil {
		t.Fatalf("plugin.call: %v", err)
	}
	if resp.Error == nil || resp.Error.Code != -32602 || resp.Error.Data.Diag != "E_INVALID_PARAMS" {
		t.Fatalf("未知能力应 E_INVALID_PARAMS(-32602): %+v", resp.Error)
	}

	// stt 无 provider → ok:false 响应体 + E_TOOL_UNAVAILABLE。
	_, out := gatewayCall(t, hc, 2, "invoke", map[string]any{
		"capability": "stt", "method": "convert", "params": map[string]any{},
	}, 10*time.Second)
	if out["ok"] != false {
		t.Fatalf("stt 无 provider 应 ok:false: %+v", out)
	}
	errObj, _ := out["error"].(map[string]any)
	if errObj["diag"] != "E_TOOL_UNAVAILABLE" || errObj["code"] != float64(-32016) {
		t.Fatalf("error 标注不符: %+v", out)
	}

	// 业务错误不降级：chain = [gw-io-err, gw-trans-provider]，io-err 返回
	// E_IO → 直接 ok:false 保留 E_IO，tried 只有 io-err。
	_, sp := gatewayCall(t, hc, 3, "setPreference", map[string]any{
		"capability": "translate",
		"preference": map[string]any{"providerChain": "gw-io-err,gw-trans-provider"},
	}, 10*time.Second)
	if sp["ok"] != true {
		t.Fatalf("setPreference 失败: %+v", sp)
	}
	_, out = gatewayCall(t, hc, 4, "invoke", map[string]any{
		"capability": "translate", "method": "convert", "params": map[string]any{"text": "x"},
	}, 30*time.Second)
	if out["ok"] != false || out["provider"] != "gw-io-err" {
		t.Fatalf("业务错误应 ok:false 且停在 io-err: %+v", out)
	}
	errObj, _ = out["error"].(map[string]any)
	if errObj["diag"] != "E_IO" || errObj["code"] != float64(-32010) {
		t.Fatalf("业务错误码应 E_IO(-32010) 透传: %+v", out)
	}
	tried, _ := out["tried"].([]any)
	if len(tried) != 1 || tried[0] != "gw-io-err" {
		t.Fatalf("业务错误不得降级（tried 应只含首 provider）: %+v", tried)
	}

	// warmup 未知能力 → E_INVALID_PARAMS。
	resp2, err := hc.call(5, "plugin.call", map[string]any{
		"pluginId": "capability-gateway", "method": "warmup",
		"params": map[string]any{"capability": "speech"},
	}, 10*time.Second)
	if err != nil {
		t.Fatalf("plugin.call warmup: %v", err)
	}
	if resp2.Error == nil || resp2.Error.Code != -32602 || resp2.Error.Data.Diag != "E_INVALID_PARAMS" {
		t.Fatalf("warmup 未知能力应 E_INVALID_PARAMS: %+v", resp2.Error)
	}
}

// TestConversionInPlace：conversion 原地能力（from==to + capability）→
// capability-gateway.invoke 路由端到端（conversion→gateway→provider 三重
// lazy 链，§10.2 能力边不进 BFS 由网关路由）。
func TestConversionInPlace(t *testing.T) {
	inst := startGatewayOctd(t, true, nil)
	hc := inst.client

	resp, err := hc.call(1, "plugin.call", map[string]any{
		"pluginId": "conversion", "method": "convert",
		"params": map[string]any{
			"from": "txt", "to": "txt", "capability": "translate",
			"params": map[string]any{"text": "你好"},
		},
	}, 40*time.Second)
	if err != nil {
		t.Fatalf("plugin.call conversion.convert: %v", err)
	}
	if resp.Error != nil {
		t.Fatalf("原地能力转换失败: %+v", resp.Error)
	}
	var out map[string]any
	if err := json.Unmarshal(resp.Result, &out); err != nil {
		t.Fatal(err)
	}
	if out["ok"] != true || out["inPlace"] != true || out["capability"] != "translate" {
		t.Fatalf("inPlace 形态不符: %+v", out)
	}
	if out["provider"] != "gw-trans-provider" {
		t.Fatalf("inPlace 应经网关路由到 gw-trans-provider: %+v", out)
	}
	result, _ := out["result"].(map[string]any)
	if result["text"] != "TR:你好" {
		t.Fatalf("inPlace 结果不符: %+v", out["result"])
	}
}
