// models_cases.go：M3 C 段模型登记用例（§9.5/§9.7；PLAN-M3 C 段判据）——
//   - TestModelsList：providesModels 聚合 → registry.models.list 条目字段齐全
//   - TestModelsPin：pin 覆盖作者 default（§9.5 第一档）+ registry.json 持久化
//   - TestConfigSetModelsRoot：config.set modelsRoot 重解析 + 迁移登记（§9.7）
package harness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// assembleModelsPlugins 把 modelplug 装配进临时 root（§4.2 布局）。
func assembleModelsPlugins(t *testing.T, root string, exe string) {
	t.Helper()
	dst := filepath.Join(root, "plugins", "oct.models-fixture")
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
	cp(filepath.Join(repoRoot, "examples", "modelplug", "manifest-models.json"), "manifest.json")
	cp(exe, "modelplug.exe")
}

// startModelsOctd 起带模型 fixture 的 octd。
func startModelsOctd(t *testing.T) *octdInstance {
	root := t.TempDir()
	assembleModelsPlugins(t, root, modelExe)
	return startOctd(t, root, "normal", nil)
}

// modelEntry 是 registry.models.list 条目（§5.6 modelSummary 全字段）。
type modelEntry struct {
	ID          string   `json:"id"`
	Capability  string   `json:"capability"`
	Quant       string   `json:"quant"`
	State       string   `json:"state"`
	Companion   bool     `json:"companion"`
	Default     bool     `json:"default"`
	Fallbacks   []string `json:"fallbacks"`
	DownloadURL string   `json:"downloadUrl"`
}

func modelsList(t *testing.T, hc *hostClient) []modelEntry {
	t.Helper()
	resp, err := hc.call(41, "registry.models.list", map[string]any{}, 10*time.Second)
	if err != nil {
		t.Fatalf("registry.models.list: %v", err)
	}
	if resp.Error != nil {
		t.Fatalf("registry.models.list 返回错误: %+v", resp.Error)
	}
	var list []modelEntry
	if err := json.Unmarshal(resp.Result, &list); err != nil {
		t.Fatal(err)
	}
	return list
}

// TestModelsList：§9.5 宿主登记聚合 + §5.6 list 条目字段齐全（quant/state/companion/
// default/fallbacks/downloadUrl）+ default 解析（作者 default 唯一时生效）。
func TestModelsList(t *testing.T) {
	// D 段：显存探测失败 MUST 退 fallbacks（§9.6）——注入 OCT_VRAM_GB=24
	// 使探测成功，保持 C 段作者 default 断言（7b）。
	inst := startModelsOctdEnv(t, map[string]string{"OCT_VRAM_GB": "24"}, nil)
	hc := inst.client
	list := modelsList(t, hc)
	if len(list) != 4 {
		t.Fatalf("条目数 = %d（应 4）: %+v", len(list), list)
	}
	byID := map[string]modelEntry{}
	for _, e := range list {
		byID[e.ID] = e
	}
	seven := byID["qwen2.5:7b"]
	if seven.Capability != "translate" || seven.Quant != "q4_K_M" ||
		seven.State != "unregistered" || !seven.Default || seven.Companion {
		t.Fatalf("7b 条目字段不符: %+v", seven)
	}
	if len(seven.Fallbacks) != 1 || seven.Fallbacks[0] != "qwen2.5:3b" ||
		seven.DownloadURL != "https://example.com/qwen2.5-7b-q4_K_M.gguf" {
		t.Fatalf("7b fallbacks/downloadUrl 不符: %+v", seven)
	}
	three := byID["qwen2.5:3b"]
	if three.Default || three.Capability != "translate" {
		t.Fatalf("3b 不应为 default: %+v", three)
	}
	det := byID["ocr-det"]
	if !det.Companion || det.Default {
		t.Fatalf("companion 不参与默认选择: %+v", det)
	}
	rec := byID["ocr-rec"]
	if !rec.Default || rec.Capability != "ocr" || rec.Quant != "fp32" {
		t.Fatalf("ocr-rec 条目不符: %+v", rec)
	}
}

// TestModelsPin：§9.5 第一档——pin 覆盖作者 default，且持久化 registry.json
//（重启 octd 后 pin 仍生效）。
func TestModelsPin(t *testing.T) {
	// 同上：注入 OCT_VRAM_GB=24 保持 C 段 pin 语义断言（pin 前 7b default）。
	inst := startModelsOctdEnv(t, map[string]string{"OCT_VRAM_GB": "24"}, nil)
	hc := inst.client

	// pin 前：translate default = 作者 7b。
	for _, e := range modelsList(t, hc) {
		if e.Capability == "translate" && e.ID == "qwen2.5:7b" && !e.Default {
			t.Fatal("pin 前 7b 应为 default（作者 default:true）")
		}
	}

	// pin 到 3b（非作者 default）。
	resp, err := hc.call(42, "registry.models.pin", map[string]any{
		"capability": "translate", "modelId": "qwen2.5:3b",
	}, 10*time.Second)
	if err != nil {
		t.Fatalf("registry.models.pin: %v", err)
	}
	if resp.Error != nil {
		t.Fatalf("pin 返回错误: %+v", resp.Error)
	}

	// pin 后：default 解析变化。
	list := modelsList(t, hc)
	for _, e := range list {
		if e.Capability != "translate" {
			continue
		}
		if e.ID == "qwen2.5:3b" && !e.Default {
			t.Fatal("pin 后 3b 应成为 default（§9.5 第一档）")
		}
		if e.ID == "qwen2.5:7b" && e.Default {
			t.Fatal("pin 后 7b 应失去 default")
		}
	}

	// 非法 pin：跨能力 modelId → E_INVALID_PARAMS。
	resp, err = hc.call(43, "registry.models.pin", map[string]any{
		"capability": "translate", "modelId": "ocr-rec",
	}, 10*time.Second)
	if err != nil {
		t.Fatalf("非法 pin: %v", err)
	}
	if resp.Error == nil || resp.Error.Data.Diag != "E_INVALID_PARAMS" {
		t.Fatalf("跨能力 pin 应 E_INVALID_PARAMS: %+v", resp.Error)
	}

	// 持久化：关掉 octd 重启（同一 root），pin 从 registry.json 恢复。
	_ = inst.cmd.Process.Kill()
	_, _ = inst.cmd.Process.Wait()
	restarted := startOctd(t, inst.root, "normal", map[string]string{"OCT_VRAM_GB": "24"})
	list2 := modelsList(t, restarted.client)
	for _, e := range list2 {
		if e.Capability == "translate" && e.ID == "qwen2.5:3b" && !e.Default {
			t.Fatal("重启后 pin 应持久化生效（registry.json modelPins）")
		}
	}
}

// TestEnvWhitelistRealtime（M6 B2/168）：运行中改 config/user-settings.json 的
// env.* 白名单，下一次 acquire 立即生效（无需重启 octd）；同一 octd 进程内
// 连续两次 acquire 解析出不同路径；未配置/被拒变量分别给明确错误。
func TestEnvWhitelistRealtime(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "plugins", "oct.env-fixture")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{
	  "schemaVersion": 2,
	  "id": "oct.env-fixture",
	  "name": "Env Fixture",
	  "version": "0.1.0",
	  "minHostVersion": "2.0.0",
	  "kind": "tool",
	  "type": "go",
	  "entry": "modelplug.exe",
	  "maintainer": {"name": "SuperWare Team"},
	  "tags": ["example", "m6"],
	  "permissions": ["local_model"],
	  "functions": [{"name": "oct.env-fixture.acquire", "method": "acquire", "desc": "acquire with env path"}],
	  "load_mode": "lazy",
	  "limits": {"request_timeout_ms": 3000},
	  "concurrency": {"translate": 4},
	  "providesModels": [{
	    "id": "env-m1", "capability": "translate", "backend": "", "path": "env:OCT_ENV_MODELS/det.onnx",
	    "quant": "q4_K_M", "languages": ["zh", "en"], "minVramGB": 4, "coldStartMs": 3000,
	    "qualityTier": "hq", "default": true, "fallbacks": [], "companion": false,
	    "downloadUrl": "", "downloadSha256": ""
	  }]
	}`
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	exeBytes, err := os.ReadFile(modelExe)
	if err != nil {
		t.Fatalf("读 modelplug exe: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "modelplug.exe"), exeBytes, 0o755); err != nil {
		t.Fatal(err)
	}
	grantPerms(t, root, map[string][]string{"oct.env-fixture": {"local_model"}})
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client
	acquire := func(seq int) (*envelope, map[string]any) {
		resp, err := hc.call(seq, "plugin.call", map[string]any{
			"pluginId": "oct.env-fixture", "method": "acquire", "params": map[string]any{"modelId": "env-m1"},
		}, 15*time.Second)
		if err != nil {
			t.Fatalf("plugin.call acquire: %v", err)
		}
		var out map[string]any
		if resp.Error == nil {
			_ = json.Unmarshal(resp.Result, &out)
		}
		return &resp, out
	}
	// 1) 未配置 env.OCT_ENV_MODELS → E_TOOL_UNAVAILABLE（明确可读）。
	resp, _ := acquire(71)
	if resp.Error == nil {
		t.Fatalf("未配置 env 应失败，got 成功: %s", resp.Result)
	}
	// 2) 写 user-settings env.OCT_ENV_MODELS → 同一 octd 进程下一次 acquire 生效。
	dirA := filepath.Join(t.TempDir(), "models-a")
	dirB := filepath.Join(t.TempDir(), "models-b")
	writeEnv := func(v string) {
		if err := os.MkdirAll(filepath.Join(root, "config"), 0o755); err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(map[string]any{"env.OCT_ENV_MODELS": v})
		if err := os.WriteFile(filepath.Join(root, "config", "user-settings.json"), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeEnv(dirA)
	resp, out := acquire(72)
	if resp.Error != nil {
		t.Fatalf("配置 env 后 acquire 应成功: %+v", resp.Error)
	}
	wantA := filepath.Join(dirA, "det.onnx")
	if path, _ := out["path"].(string); path != wantA {
		t.Fatalf("路径 = %q（应 %q）", path, wantA)
	}
	// 3) 运行中再改 env.* → 无需重启 octd，下一次 acquire 立即换新路径。
	writeEnv(dirB)
	resp, out = acquire(73)
	if resp.Error != nil {
		t.Fatalf("改 env 后 acquire 应成功: %+v", resp.Error)
	}
	wantB := filepath.Join(dirB, "det.onnx")
	if path, _ := out["path"].(string); path != wantB {
		t.Fatalf("改配置后路径 = %q（应 %q，实时生效失败）", path, wantB)
	}
}

// TestConfigSetModelsRoot：§9.7 config.set modelsRoot → 持久化 + 重解析 +
// 迁移登记（state/models-root.map.json 记旧→新流水）。
func TestConfigSetModelsRoot(t *testing.T) {
	inst := startModelsOctd(t)
	hc := inst.client
	root := inst.root

	// 未设置时 get → value=null。
	resp, err := hc.call(51, "config.get", map[string]any{"key": "modelsRoot"}, 10*time.Second)
	if err != nil {
		t.Fatalf("config.get: %v", err)
	}
	if resp.Error != nil {
		t.Fatalf("config.get 返回错误: %+v", resp.Error)
	}
	var gv struct {
		Value any `json:"value"`
	}
	if err := json.Unmarshal(resp.Result, &gv); err != nil {
		t.Fatal(err)
	}
	if gv.Value != nil {
		t.Fatalf("未设置时 value 应为 null: %+v", gv.Value)
	}

	// set → get 回读一致 + user-settings.json 落盘。
	first := filepath.Join(t.TempDir(), "models-a")
	if _, err := hc.call(52, "config.set", map[string]any{
		"key": "modelsRoot", "value": first,
	}, 10*time.Second); err != nil {
		t.Fatalf("config.set: %v", err)
	}
	resp, err = hc.call(53, "config.get", map[string]any{"key": "modelsRoot"}, 10*time.Second)
	if err != nil {
		t.Fatalf("config.get(2): %v", err)
	}
	if err := json.Unmarshal(resp.Result, &gv); err != nil {
		t.Fatal(err)
	}
	if gv.Value != first {
		t.Fatalf("set 后 get = %v（应 %s）", gv.Value, first)
	}
	if b, err := os.ReadFile(filepath.Join(root, "config", "user-settings.json")); err != nil ||
		!strings.Contains(string(b), `"modelsRoot"`) {
		t.Fatalf("config/user-settings.json 应含 modelsRoot（err=%v）", err)
	}

	// 再次 set 不同值 → 迁移登记记旧→新流水（§9.7 引导迁移）。
	second := filepath.Join(t.TempDir(), "models-b")
	if _, err := hc.call(54, "config.set", map[string]any{
		"key": "modelsRoot", "value": second,
	}, 10*time.Second); err != nil {
		t.Fatalf("config.set(2): %v", err)
	}
	mapPath := filepath.Join(root, "state", "models-root.map.json")
	b, err := os.ReadFile(mapPath)
	if err != nil {
		t.Fatalf("迁移登记文件应生成: %v", err)
	}
	var mp struct {
		Root    string `json:"root"`
		History []struct {
			Old string `json:"old"`
			New string `json:"new"`
		} `json:"history"`
	}
	if err := json.Unmarshal(b, &mp); err != nil {
		t.Fatal(err)
	}
	if mp.Root != second {
		t.Fatalf("迁移登记 Root = %s（应 %s）", mp.Root, second)
	}
	if len(mp.History) != 1 || mp.History[0].Old != first || mp.History[0].New != second {
		t.Fatalf("迁移流水不符: %+v", mp.History)
	}

	// 未知键 → E_INVALID_PARAMS。
	resp, err = hc.call(55, "config.set", map[string]any{
		"key": "noSuchKey", "value": "x",
	}, 10*time.Second)
	if err != nil {
		t.Fatalf("config.set 未知键: %v", err)
	}
	if resp.Error == nil || resp.Error.Data.Diag != "E_INVALID_PARAMS" {
		t.Fatalf("未知键应 E_INVALID_PARAMS: %+v", resp.Error)
	}
}
