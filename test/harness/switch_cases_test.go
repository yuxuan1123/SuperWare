// switch_cases.go：M3 D 段模型 handover 用例（§9.6；PLAN-M3 D 段判据）——
//   - TestModelsSwitchOverlap：预算内 switch → mode=overlap → phase 事件
//     推进（started→ready）→ default 解析切换
//   - TestModelsSwitchSerialBudget / Unset：超预算 / OCT_VRAM_GB 未设 →
//     mode=serial
//   - TestModelEnsureEndToEnd：插件 SDK gate.model_ensure → 内核 mock
//     ensurer 就绪 → registry.models.acquire ready（gate.model_ensure
//     端到端判据）
package harness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// startModelsOctdEnv 起带模型 fixture 的 octd（envPatch 注入 OCT_VRAM_GB 等；
// grants 为第一方授权种子，§15.1 state/perms.json 形态）。
func startModelsOctdEnv(t *testing.T, envPatch map[string]string, grants map[string][]string) *octdInstance {
	t.Helper()
	root := t.TempDir()
	assembleModelsPlugins(t, root, modelExe)
	if len(grants) > 0 {
		state := filepath.Join(root, "state")
		if err := os.MkdirAll(state, 0o755); err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(map[string]any{"grants": grants})
		if err := os.WriteFile(filepath.Join(state, "perms.json"), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return startOctd(t, root, "normal", envPatch)
}

// waitEventType 等待首个指定 type 的事件（§5.7），返回 data。
func (hc *hostClient) waitEventType(t *testing.T, typ string, timeout time.Duration) map[string]any {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		hc.seenMu.Lock()
		for _, e := range hc.seen {
			var p struct {
				Type string          `json:"type"`
				Data json.RawMessage `json:"data"`
			}
			if json.Unmarshal(e.Params, &p) == nil && p.Type == typ {
				var data map[string]any
				_ = json.Unmarshal(p.Data, &data)
				hc.seenMu.Unlock()
				return data
			}
		}
		hc.seenMu.Unlock()
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("事件 %s 未在 %v 内到达", typ, timeout)
	return nil
}

// handoverResp 是 registry.models.switch 响应。
type handoverResp struct {
	Handover struct {
		Mode  string `json:"mode"`
		Phase string `json:"phase"`
	} `json:"handover"`
}

func modelsSwitch(t *testing.T, hc *hostClient, capability, to string) handoverResp {
	t.Helper()
	resp, err := hc.call(51, "registry.models.switch",
		map[string]any{"capability": capability, "toModelId": to}, 10*time.Second)
	if err != nil {
		t.Fatalf("registry.models.switch: %v", err)
	}
	if resp.Error != nil {
		t.Fatalf("switch 返回错误: %+v", resp.Error)
	}
	var hr handoverResp
	if err := json.Unmarshal(resp.Result, &hr); err != nil {
		t.Fatal(err)
	}
	return hr
}

// TestModelsSwitchOverlap：OCT_VRAM_GB=24（need=6+4=10 ≤ 24）→ overlap；
// started/ready 事件推进；default 解析切到目标。
func TestModelsSwitchOverlap(t *testing.T) {
	inst := startModelsOctdEnv(t, map[string]string{"OCT_VRAM_GB": "24"}, nil)
	hc := inst.client
	// 预热 from（作者 default 7b）。
	resp, err := hc.call(41, "registry.models.acquire", map[string]any{"modelId": "qwen2.5:7b"}, 10*time.Second)
	if err != nil || resp.Error != nil {
		t.Fatalf("预热 acquire 失败: %v %+v", err, resp.Error)
	}
	if _, err := hc.call(42, "registry.models.release", map[string]any{"modelId": "qwen2.5:7b"}, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	hr := modelsSwitch(t, hc, "translate", "qwen2.5:3b")
	if hr.Handover.Mode != "overlap" || hr.Handover.Phase != "preparing" {
		t.Fatalf("预算内应 overlap/preparing: %+v", hr)
	}
	started := hc.waitEventType(t, "models.handover.started", 5*time.Second)
	if started["from"] != "qwen2.5:7b" || started["to"] != "qwen2.5:3b" {
		t.Fatalf("started 事件不符: %+v", started)
	}
	ready := hc.waitEventType(t, "models.handover.ready", 5*time.Second)
	if ready["capability"] != "translate" || ready["phase"] != "ready" {
		t.Fatalf("ready 事件不符: %+v", ready)
	}
	// default 解析切换（§9.6 switch 后 active 覆盖）。
	list := modelsList(t, hc)
	for _, e := range list {
		if e.ID == "qwen2.5:3b" && !e.Default {
			t.Fatalf("switch 后 3b 应为 default: %+v", list)
		}
	}
}

// TestModelsSwitchSerialBudget：OCT_VRAM_GB=8（need=10 > 8）→ serial。
func TestModelsSwitchSerialBudget(t *testing.T) {
	inst := startModelsOctdEnv(t, map[string]string{"OCT_VRAM_GB": "8"}, nil)
	hc := inst.client
	hr := modelsSwitch(t, hc, "translate", "qwen2.5:3b")
	if hr.Handover.Mode != "serial" {
		t.Fatalf("超预算应 serial: %+v", hr)
	}
	// 完成事件（serial 仍应就绪 target）。
	hc.waitEventType(t, "models.handover.ready", 5*time.Second)
}

// TestModelsSwitchSerialUnset：OCT_VRAM_GB 未设 → 探测失败（§9.6 MUST 退
// fallbacks：default 解析落 3b），反向 switch 到 7b → serial（显存未知
// 不得猜测）。
func TestModelsSwitchSerialUnset(t *testing.T) {
	inst := startModelsOctdEnv(t, nil, nil)
	hc := inst.client
	list := modelsList(t, hc)
	for _, e := range list {
		if e.ID == "qwen2.5:3b" && !e.Default {
			t.Fatalf("探测失败应退 fallbacks（default=3b）: %+v", list)
		}
	}
	hr := modelsSwitch(t, hc, "translate", "qwen2.5:7b")
	if hr.Handover.Mode != "serial" {
		t.Fatalf("OCT_VRAM_GB 未设应 serial: %+v", hr)
	}
	hc.waitEventType(t, "models.handover.ready", 5*time.Second)
}

// TestModelEnsureEndToEnd：插件 SDK gate.model_ensure → 内核 mock ensurer
// 就绪 → registry.models.acquire state=ready（§9.5 全链路）。
func TestModelEnsureEndToEnd(t *testing.T) {
	inst := startModelsOctdEnv(t, map[string]string{"OCT_VRAM_GB": "24"},
		map[string][]string{"oct.models-fixture": {"local_model"}})
	hc := inst.client
	// 插件侧 ensure（fixture 函数：SDK GateClient.ModelEnsure）。
	resp, err := hc.call(61, "plugin.call",
		map[string]any{"pluginId": "oct.models-fixture", "method": "ensure", "params": map[string]any{"modelId": "qwen2.5:7b"}},
		15*time.Second)
	if err != nil {
		t.Fatalf("plugin.call ensure: %v", err)
	}
	if resp.Error != nil {
		t.Fatalf("ensure 返回错误: %+v", resp.Error)
	}
	// 内核侧 acquire → ready（mock ensurer 已就绪）。
	acq, err := hc.call(62, "registry.models.acquire", map[string]any{"modelId": "qwen2.5:7b"}, 10*time.Second)
	if err != nil || acq.Error != nil {
		t.Fatalf("acquire 失败: %v %+v", err, acq.Error)
	}
	var st struct {
		State string `json:"state"`
	}
	if err := json.Unmarshal(acq.Result, &st); err != nil {
		t.Fatal(err)
	}
	if st.State != "ready" {
		t.Fatalf("acquire 后应 ready，got %s", st.State)
	}
	// 释放回 resident 保持 ready。
	if _, err := hc.call(63, "registry.models.release", map[string]any{"modelId": "qwen2.5:7b"}, 10*time.Second); err != nil {
		t.Fatal(err)
	}
}
