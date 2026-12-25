// batch4_cases_test.go：M5 段 G 模型 provider 3 个（opus-mt-server / sherpa-onnx /
// moss-tts-onnx）+ 降级链闭环 契约用例。
//
// 覆盖判据（PLAN-M5 §8）：
//  1. 3 插件 validate PASS + providesModels 全字段（coldStartMs/quant/languages/default）；
//  2. backend.kind=process 声明齐备，走 D 方案 infer 隧道（registry.call → CallProcessBackend）；
//  3. 真实推理复验：本机 CPU 无 AVX/AVX2（Westmere），按判据 6 用例以 stub 承载
//     推理语义（真实推理挂未验项，PROBLEMS 登记）：opus-mt batch>1 + 双方向、
//     sherpa STT/TTS + params.model 覆盖 + 音色默认、moss-tts 多块 padding 拼接；
//  4. 降级链闭环：hy-mt fallbacks → opusMT 后，能力视图 default/fallbacks 与
//     gateway warmup/invoke 双路径绿；
//  5. 每插件 ≥2 用例（正例 + 负例/边界）。
package harness

import (
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ── 公共辅助 ─────────────────────────────────────────────────────

// assemblePyProvider 装配 Python 进程型 provider 插件（manifest + main.py +
// convert.py）进临时 root（与 dev-build / ensurer 入口声明同源）。
func assemblePyProvider(t *testing.T, root, id string) {
	t.Helper()
	dst := filepath.Join(root, "plugins", id)
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"manifest.json", "main.py", "convert.py"} {
		b, err := os.ReadFile(filepath.Join(repoRoot, "plugins", id, name))
		if err != nil {
			t.Fatalf("读 %s/%s: %v", id, name, err)
		}
		if err := os.WriteFile(filepath.Join(dst, name), b, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

// registryCall 调宿主面 registry.call（name 模式）：进程型 backend 经
// CallFunc → CallProcessBackend（D 方案 infer 隧道）路由。
func registryCall(t *testing.T, hc *hostClient, id any, name string, params any, timeout time.Duration) envelope {
	t.Helper()
	resp, err := hc.call(id, "registry.call", map[string]any{"name": name, "params": params}, timeout)
	if err != nil {
		t.Fatalf("registry.call %s: %v", name, err)
	}
	return resp
}

// registryResult 解包 registry.call 成功响应（{result:{...}}）。
func registryResult(t *testing.T, resp envelope) map[string]any {
	t.Helper()
	if resp.Error != nil {
		t.Fatalf("registry.call 意外错误: code=%d msg=%s", resp.Error.Code, resp.Error.Msg)
	}
	var wrap struct {
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal(resp.Result, &wrap); err != nil {
		t.Fatalf("registry.call 结果解析: %v（%s）", err, resp.Result)
	}
	if wrap.Result == nil {
		t.Fatalf("registry.call 结果缺 result 对象: %s", resp.Result)
	}
	return wrap.Result
}

// wavInfo 是 16-bit PCM WAV（标准 44 字节头）解析结果。
type wavInfo struct {
	channels   int
	sampleRate int
	bits       int
	frames     int
	data       []byte
}

// readWAVInfo 读标准 PCM WAV 头 + data 段（wave/soundfile 同形态）。
func readWAVInfo(t *testing.T, path string) wavInfo {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读 WAV %s: %v", path, err)
	}
	if len(b) < 44 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		t.Fatalf("WAV 头非法（len=%d）", len(b))
	}
	wi := wavInfo{
		channels:   int(binary.LittleEndian.Uint16(b[22:24])),
		sampleRate: int(binary.LittleEndian.Uint32(b[24:28])),
		bits:       int(binary.LittleEndian.Uint16(b[34:36])),
	}
	if string(b[36:40]) != "data" {
		t.Fatalf("WAV 缺 data chunk: %q", string(b[36:40]))
	}
	size := int(binary.LittleEndian.Uint32(b[40:44]))
	if 44+size > len(b) {
		size = len(b) - 44
	}
	wi.data = b[44 : 44+size]
	if wi.channels > 0 && wi.bits > 0 {
		wi.frames = size / (wi.channels * wi.bits / 8)
	}
	return wi
}

// pcm16 取第 frame 帧第 channel 声道的 16-bit 采样值。
func (w wavInfo) pcm16(frame, channel int) int16 {
	off := (frame*w.channels + channel) * 2
	if off < 0 || off+2 > len(w.data) {
		return 0
	}
	return int16(binary.LittleEndian.Uint16(w.data[off : off+2]))
}

// backendParamErr 断言 backend 参数错误经内核透传（§5.8 白名单：-32602 不在
// 透传白名单 → 内核归 E_MODEL_NOT_READY(-32019)，消息保留 backend code=-32602）。
func backendParamErr(t *testing.T, resp envelope, wantMsg string) {
	t.Helper()
	if resp.Error == nil {
		t.Fatalf("应返回错误，got 成功: %s", resp.Result)
	}
	if resp.Error.Code != -32019 {
		t.Fatalf("backend 参数错误应归 E_MODEL_NOT_READY(-32019)，got %+v", resp.Error)
	}
	if !strings.Contains(resp.Error.Msg, "backend code=-32602") {
		t.Fatalf("错误消息应保留 backend code=-32602: %s", resp.Error.Msg)
	}
	if wantMsg != "" && !strings.Contains(resp.Error.Msg, wantMsg) {
		t.Fatalf("错误消息应含 %q: %s", wantMsg, resp.Error.Msg)
	}
}

// ── 静态判据（判据 1/2）─────────────────────────────────────────

// TestProvidersManifestStatic 三 provider manifest 静态判据：
//   - backend.kind=process + type=python + entry 文件在位；
//   - providesModels 全字段（id/capability/backend/path/quant/languages/
//     coldStartMs/default），path 为 models-root 相对路径（无绝对路径/盘符）；
//   - 模型 backend 与插件 id 一致（ensurer 按 backend 名定位 plugins/<backend>）。
func TestProvidersManifestStatic(t *testing.T) {
	type pm struct {
		ID          string   `json:"id"`
		Capability  string   `json:"capability"`
		Backend     string   `json:"backend"`
		Path        string   `json:"path"`
		Quant       string   `json:"quant"`
		Languages   []string `json:"languages"`
		ColdStartMs int      `json:"coldStartMs"`
		Default     *bool    `json:"default"`
	}
	cases := []struct {
		id         string
		wantModels []string
	}{
		{"opus-mt-server", []string{"opusMT-zh-en", "opusMT-en-zh"}},
		{"sherpa-onnx", []string{"SenseVoiceSmall", "kokoro"}},
		{"moss-tts-onnx", []string{"MOSS-TTS-Nano-100M-ONNX", "MOSS-Audio-Tokenizer-Nano-ONNX"}},
	}
	for _, c := range cases {
		raw, err := os.ReadFile(filepath.Join(repoRoot, "plugins", c.id, "manifest.json"))
		if err != nil {
			t.Fatalf("读 %s manifest: %v", c.id, err)
		}
		var mf struct {
			ID      string `json:"id"`
			Type    string `json:"type"`
			Entry   string `json:"entry"`
			Backend struct {
				Kind string `json:"kind"`
			} `json:"backend"`
			Models []pm `json:"providesModels"`
		}
		if err := json.Unmarshal(raw, &mf); err != nil {
			t.Fatalf("%s manifest 解析: %v", c.id, err)
		}
		if mf.ID != c.id || mf.Type != "python" || mf.Entry == "" {
			t.Fatalf("%s 基本字段不符: %+v", c.id, mf)
		}
		if mf.Backend.Kind != "process" {
			t.Fatalf("%s backend.kind 应 process，got %q", c.id, mf.Backend.Kind)
		}
		if _, err := os.Stat(filepath.Join(repoRoot, "plugins", c.id, mf.Entry)); err != nil {
			t.Fatalf("%s entry %q 不存在: %v", c.id, mf.Entry, err)
		}
		if len(mf.Models) != len(c.wantModels) {
			t.Fatalf("%s providesModels 数 = %d（应 %d）", c.id, len(mf.Models), len(c.wantModels))
		}
		got := map[string]bool{}
		for _, m := range mf.Models {
			got[m.ID] = true
			if m.Backend != c.id {
				t.Fatalf("%s 模型 %s backend 应 %q，got %q", c.id, m.ID, c.id, m.Backend)
			}
			if m.Capability == "" || m.Quant == "" || m.ColdStartMs <= 0 || m.Default == nil {
				t.Fatalf("%s 模型 %s 字段不全: %+v", c.id, m.ID, m)
			}
			if len(m.Languages) == 0 {
				t.Fatalf("%s 模型 %s 缺 languages", c.id, m.ID)
			}
			if m.Path == "" || filepath.IsAbs(m.Path) || strings.Contains(m.Path, ":") ||
				strings.HasPrefix(m.Path, "/") || strings.HasPrefix(m.Path, `\`) {
				t.Fatalf("%s 模型 %s path 应为 models-root 相对路径: %q", c.id, m.ID, m.Path)
			}
		}
		for _, w := range c.wantModels {
			if !got[w] {
				t.Fatalf("%s 缺模型 %s: %+v", c.id, w, mf.Models)
			}
		}
	}
}

// ── opus-mt-server ───────────────────────────────────────────────

// TestOpusMtBatchAndDirection 正例：双方向模型（acquired / sibling 推导）+
// batch>1（禁止逐行推理：10 行 batchSize=4 → 3 批）+ 空行保留；负例：空输入 /
// 非法方向 → backend -32602 经内核透传。
func TestOpusMtBatchAndDirection(t *testing.T) {
	root := t.TempDir()
	assemblePyProvider(t, root, "opus-mt-server")
	grantPerms(t, root, map[string][]string{})
	inst := startOctd(t, root, "normal", map[string]string{"OCT_ENSURER_STUB": "1"})
	hc := inst.client

	// 正例 1：zh→en（acquire 交付 opusMT-zh-en 路径 → modelSource=acquired）。
	zh := registryResult(t, registryCall(t, hc, 1, "opus-mt-server.convert", map[string]any{
		"text": "你好世界", "from": "zh", "to": "en",
	}, 60*time.Second))
	if zh["text"] != "OPUS:你好世界" || zh["modelId"] != "opusMT-zh-en" ||
		zh["from"] != "zh" || zh["to"] != "en" || zh["stub"] != true {
		t.Fatalf("zh→en 结果不符: %+v", zh)
	}
	if zh["modelSource"] != "acquired" {
		t.Fatalf("zh→en modelSource 应 acquired: %+v", zh)
	}

	// 正例 2：en→zh（未单独 acquire → 兄弟方向目录推导 sibling）。
	en := registryResult(t, registryCall(t, hc, 2, "opus-mt-server.convert", map[string]any{
		"text": "hello world", "from": "en", "to": "zh",
	}, 60*time.Second))
	if en["text"] != "OPUS:hello world" || en["modelId"] != "opusMT-en-zh" ||
		en["modelSource"] != "sibling" {
		t.Fatalf("en→zh 结果不符: %+v", en)
	}

	// 正例 3：batch>1（10 非空行 + batchSize=4 → 3 批；空行保留原位不送推理）。
	lines := make([]string, 0, 12)
	for i := 0; i < 10; i++ {
		lines = append(lines, "line"+string(rune('a'+i)))
	}
	lines = append(lines, "")
	lines = append(lines, "tail")
	b := registryResult(t, registryCall(t, hc, 3, "opus-mt-server.convert", map[string]any{
		"lines": lines, "from": "en", "to": "zh", "batchSize": 4,
	}, 60*time.Second))
	if b["lines"].(float64) != 11 || b["batches"].(float64) != 3 || b["batchSize"].(float64) != 4 {
		t.Fatalf("batch 语义不符（应 11 行 / 3 批 / batchSize=4）: %+v", b)
	}
	if got := strings.Count(b["text"].(string), "OPUS:"); got != 11 {
		t.Fatalf("译文 OPUS: 前缀数应 11，got %d: %+v", got, b)
	}
	if !strings.Contains(b["text"].(string), "\n\n") {
		t.Fatalf("空行应保留原位: %q", b["text"])
	}

	// 负例 1：空输入 → backend -32602。
	backendParamErr(t, registryCall(t, hc, 4, "opus-mt-server.convert", map[string]any{
		"text": "   \n  ", "from": "en", "to": "zh",
	}, 30*time.Second), "empty")

	// 负例 2：不支持的方向 → backend -32602。
	backendParamErr(t, registryCall(t, hc, 5, "opus-mt-server.convert", map[string]any{
		"text": "x", "from": "ja", "to": "en",
	}, 30*time.Second), "zh<->en")
}

// TestOpusMtOverrideAndRealMode 边界：params.model 显式覆盖生效（override）；
// 真实模式（OCT_ENSURER_STUB=0）权重缺失 → E_MODEL_NOT_READY(-32019) + state=failed。
func TestOpusMtOverrideAndRealMode(t *testing.T) {
	root := t.TempDir()
	assemblePyProvider(t, root, "opus-mt-server")
	grantPerms(t, root, map[string][]string{})
	inst := startOctd(t, root, "normal", map[string]string{"OCT_ENSURER_STUB": "1"})
	hc := inst.client

	override := filepath.Join(root, "custom-opus-en-zh-ct2")
	ov := registryResult(t, registryCall(t, hc, 1, "opus-mt-server.convert", map[string]any{
		"text": "hi", "from": "en", "to": "zh", "model": override,
	}, 60*time.Second))
	if ov["modelSource"] != "override" || ov["model"] != override {
		t.Fatalf("params.model 覆盖未生效: %+v", ov)
	}

	// 真实模式：权重缺失 → acquire E_MODEL_NOT_READY + state=failed（不加载权重）。
	root2 := t.TempDir()
	assemblePyProvider(t, root2, "opus-mt-server")
	grantPerms(t, root2, map[string][]string{})
	inst2 := startOctd(t, root2, "normal", map[string]string{"OCT_ENSURER_STUB": "0"})
	resp, err := acquireModel(t, inst2.client, "opusMT-zh-en", 30*time.Second)
	if err != nil {
		t.Fatalf("acquire 调用失败: %v", err)
	}
	if resp.Error == nil || resp.Error.Code != -32019 {
		t.Fatalf("真实模式权重缺失应 E_MODEL_NOT_READY(-32019): %+v", resp.Error)
	}
	if st := modelState(t, inst2.client, "opusMT-zh-en"); st != "failed" {
		t.Fatalf("加载失败后 state 应 failed，got %q", st)
	}
}

// ── sherpa-onnx ──────────────────────────────────────────────────

// TestSherpaSttAndTts 正例：STT（SenseVoiceSmall）与 TTS（Kokoro 24kHz 单声道
// WAV，默认音色 zf_xiaobei=45）+ 音色名/索引归一；负例：空文本 / 缺 input。
func TestSherpaSttAndTts(t *testing.T) {
	root := t.TempDir()
	assemblePyProvider(t, root, "sherpa-onnx")
	grantPerms(t, root, map[string][]string{})
	inst := startOctd(t, root, "normal", map[string]string{"OCT_ENSURER_STUB": "1"})
	hc := inst.client

	// 双模型均可 acquire（backend=sherpa-onnx）。
	if _, err := acquireModel(t, hc, "SenseVoiceSmall", 30*time.Second); err != nil {
		t.Fatalf("acquire SenseVoiceSmall: %v", err)
	}
	if _, err := acquireModel(t, hc, "kokoro", 30*time.Second); err != nil {
		t.Fatalf("acquire kokoro: %v", err)
	}
	if st := modelState(t, hc, "kokoro"); st != "ready" {
		t.Fatalf("kokoro acquire 后 state 应 ready，got %q", st)
	}

	// STT 正例（stub 语义：STT:<basename>）。
	stt := registryResult(t, registryCall(t, hc, 1, "sherpa-onnx.stt", map[string]any{
		"input": "sample.wav", "language": "zh",
	}, 60*time.Second))
	if stt["text"] != "STT:sample.wav" || stt["modelId"] != "SenseVoiceSmall" ||
		stt["modelSource"] != "acquired" || stt["sampleRate"].(float64) != 16000 || stt["stub"] != true {
		t.Fatalf("stt 结果不符: %+v", stt)
	}

	// TTS 正例：默认音色（不传 speakerId → 45 zf_xiaobei）+ 落 24kHz 单声道 WAV。
	out := filepath.Join(t.TempDir(), "kokoro.wav")
	tts := registryResult(t, registryCall(t, hc, 2, "sherpa-onnx.tts", map[string]any{
		"text": "你好世界", "output": out,
	}, 60*time.Second))
	if tts["speakerId"].(float64) != 45 || tts["speakerName"] != "zf_xiaobei" ||
		tts["sampleRate"].(float64) != 24000 || tts["modelSource"] != "acquired" || tts["stub"] != true {
		t.Fatalf("tts 默认音色结果不符: %+v", tts)
	}
	wi := readWAVInfo(t, out)
	if wi.channels != 1 || wi.sampleRate != 24000 || wi.bits != 16 || wi.frames == 0 {
		t.Fatalf("kokoro WAV 头不符（应 24kHz 单声道 16bit）: %+v", wi)
	}

	// 音色名归一：am_adam → 索引 11。
	am := registryResult(t, registryCall(t, hc, 3, "sherpa-onnx.tts", map[string]any{
		"text": "hi", "speakerId": "am_adam",
	}, 60*time.Second))
	if am["speakerId"].(float64) != 11 || am["speakerName"] != "am_adam" {
		t.Fatalf("音色名 am_adam 应归一为 11: %+v", am)
	}

	// 负例：空文本 / 缺 input → backend -32602。
	backendParamErr(t, registryCall(t, hc, 4, "sherpa-onnx.tts", map[string]any{
		"text": "   ",
	}, 30*time.Second), "empty")
	backendParamErr(t, registryCall(t, hc, 5, "sherpa-onnx.stt", map[string]any{}, 30*time.Second), "input required")
}

// TestSherpaParamsModelOverride 边界：params.model 覆盖必须生效（override >
// acquire 路径）；音色越界/未知名回退默认 45；status 自检报 53 音色。
func TestSherpaParamsModelOverride(t *testing.T) {
	root := t.TempDir()
	assemblePyProvider(t, root, "sherpa-onnx")
	grantPerms(t, root, map[string][]string{})
	inst := startOctd(t, root, "normal", map[string]string{"OCT_ENSURER_STUB": "1"})
	hc := inst.client

	if _, err := acquireModel(t, hc, "kokoro", 30*time.Second); err != nil {
		t.Fatalf("acquire kokoro: %v", err)
	}
	custom := filepath.Join(root, "my-kokoro")
	tts := registryResult(t, registryCall(t, hc, 1, "sherpa-onnx.tts", map[string]any{
		"text": "hi", "model": custom,
	}, 60*time.Second))
	if tts["modelSource"] != "override" || tts["model"] != custom {
		t.Fatalf("tts params.model 覆盖未生效: %+v", tts)
	}

	customStt := filepath.Join(root, "my-sensevoice")
	stt := registryResult(t, registryCall(t, hc, 2, "sherpa-onnx.stt", map[string]any{
		"input": "a.wav", "model": customStt,
	}, 60*time.Second))
	if stt["modelSource"] != "override" || stt["model"] != customStt {
		t.Fatalf("stt params.model 覆盖未生效: %+v", stt)
	}

	// 音色越界/未知名 → 回退默认 45（不报错）。
	for i, sid := range []any{999, "not-a-voice"} {
		r := registryResult(t, registryCall(t, hc, 10+i, "sherpa-onnx.tts", map[string]any{
			"text": "hi", "speakerId": sid,
		}, 60*time.Second))
		if r["speakerId"].(float64) != 45 {
			t.Fatalf("speakerId %v 应回退 45，got %+v", sid, r)
		}
	}

	// status 自检：53 音色 + 默认 zf_xiaobei + 双模型在 loaded。
	st := registryResult(t, registryCall(t, hc, 3, "sherpa-onnx.status", map[string]any{}, 30*time.Second))
	if st["speakers"].(float64) != 53 || st["defaultSpeaker"] != "zf_xiaobei" || st["stub"] != true {
		t.Fatalf("sherpa status 不符: %+v", st)
	}
}

// ── moss-tts-onnx ────────────────────────────────────────────────

// TestMossTtsPaddingConcat 判据核心：多块拼接用 padding，禁止 min_len 截断。
// 3 块（chunkFrames=[2400,4800,7200]）→ 每块补零对齐到最长块 7200 + 块间静音
// 11520；总帧 = 3*7200 + 2*11520 = 44640。若按 1.0 的 min_len 截断则为
// 3*2400 + 2*11520 = 30240（长块尾部标记 30000 会丢）。
func TestMossTtsPaddingConcat(t *testing.T) {
	root := t.TempDir()
	assemblePyProvider(t, root, "moss-tts-onnx")
	grantPerms(t, root, map[string][]string{})
	inst := startOctd(t, root, "normal", map[string]string{"OCT_ENSURER_STUB": "1"})
	hc := inst.client

	out := filepath.Join(t.TempDir(), "moss.wav")
	res := registryResult(t, registryCall(t, hc, 1, "moss-tts-onnx.tts", map[string]any{
		"text": "第一句。第二句。第三句。", "maxChunkTokens": 4, "output": out,
	}, 60*time.Second))

	if res["chunks"].(float64) != 3 {
		t.Fatalf("应分 3 块: %+v", res)
	}
	cf, _ := res["chunkFrames"].([]any)
	if len(cf) != 3 || cf[0].(float64) != 2400 || cf[1].(float64) != 4800 || cf[2].(float64) != 7200 {
		t.Fatalf("chunkFrames 不符: %+v", res["chunkFrames"])
	}
	if res["padFrames"].(float64) != 7200 || res["pauseFrames"].(float64) != 11520 {
		t.Fatalf("padFrames/pauseFrames 不符: %+v", res)
	}
	if res["sampleRate"].(float64) != 48000 || res["channels"].(float64) != 2 || res["stub"] != true {
		t.Fatalf("48kHz 立体声语义不符: %+v", res)
	}
	if res["voice"] != "Junhao" || res["modelSource"] != "acquired" {
		t.Fatalf("默认音色/模型来源不符: %+v", res)
	}
	frames := int(res["frames"].(float64))
	if frames != 44640 || res["durationMs"].(float64) != 930 {
		t.Fatalf("总帧应 44640（930ms），got %d / %+v", frames, res["durationMs"])
	}
	if minTrunc := 3*2400 + 2*11520; frames == minTrunc || frames < minTrunc {
		t.Fatalf("总帧 %d 等于/小于 min_len 截断口径 %d（禁止截断）", frames, minTrunc)
	}

	// WAV 实体断言：48kHz 立体声 16bit；chunk0 后为 padding 零段；chunk2 尾部
	// 非静音标记（30000）保留（截断会丢）。
	wi := readWAVInfo(t, out)
	if wi.channels != 2 || wi.sampleRate != 48000 || wi.bits != 16 || wi.frames != frames {
		t.Fatalf("WAV 头/帧数不符: %+v（want frames=%d）", wi, frames)
	}
	// 布局断言：每块占 maxLen=7200（自身音频 + 尾部 padding），块间静音 11520；
	// 块尾 30000 标记全部保留（min_len 截断会丢长块尾部）。
	cfInt := []int{2400, 4800, 7200}
	maxLen, pause := 7200, 11520
	pos := 0
	for i, n := range cfInt {
		wantAmp := int16(4000 + 2000*i)
		if v := wi.pcm16(pos, 0); v != wantAmp {
			t.Fatalf("chunk%d 起始帧（%d）应为 %d，got %d", i, pos, wantAmp, v)
		}
		if v := wi.pcm16(pos+n-1, 0); v != 30000 {
			t.Fatalf("chunk%d 尾部标记（帧 %d）应为 30000（截断会丢），got %d", i, pos+n-1, v)
		}
		if n < maxLen {
			if v := wi.pcm16(pos+n, 0); v != 0 {
				t.Fatalf("chunk%d padding 起始（帧 %d）应为 0，got %d", i, pos+n, v)
			}
			if v := wi.pcm16(pos+maxLen-1, 1); v != 0 {
				t.Fatalf("chunk%d padding 末帧（帧 %d）右声道应为 0，got %d", i, pos+maxLen-1, v)
			}
		}
		pos += maxLen
		if i < len(cfInt)-1 {
			if v := wi.pcm16(pos, 0); v != 0 {
				t.Fatalf("chunk%d 后静音起始（帧 %d）应为 0，got %d", i, pos, v)
			}
			pos += pause
		}
	}
	if pos != frames {
		t.Fatalf("布局总帧 %d != frames %d", pos, frames)
	}

	// 负例：空文本 / 未知音色 → backend -32602。
	backendParamErr(t, registryCall(t, hc, 2, "moss-tts-onnx.tts", map[string]any{
		"text": "  ",
	}, 30*time.Second), "empty")
	backendParamErr(t, registryCall(t, hc, 3, "moss-tts-onnx.tts", map[string]any{
		"text": "hi", "voice": "NoSuchVoice",
	}, 30*time.Second), "builtin voice not found")
}

// TestMossTtsCloneAndRealMode 边界：参考音频克隆（promptAudio 优先于内置音色，
// clone=true）+ params.model/codecModel 覆盖；真实模式权重缺失 → E_MODEL_NOT_READY。
func TestMossTtsCloneAndRealMode(t *testing.T) {
	root := t.TempDir()
	assemblePyProvider(t, root, "moss-tts-onnx")
	grantPerms(t, root, map[string][]string{})
	inst := startOctd(t, root, "normal", map[string]string{"OCT_ENSURER_STUB": "1"})
	hc := inst.client

	clone := registryResult(t, registryCall(t, hc, 1, "moss-tts-onnx.tts", map[string]any{
		"text": "你好", "promptAudio": "ref.wav", "voice": "Ava",
	}, 60*time.Second))
	if clone["clone"] != true || clone["promptAudio"] != "ref.wav" || clone["voice"] != "Ava" {
		t.Fatalf("克隆语义不符: %+v", clone)
	}

	ov := registryResult(t, registryCall(t, hc, 2, "moss-tts-onnx.tts", map[string]any{
		"text": "你好", "model": "custom-tts-dir", "codecModel": "custom-codec-dir",
	}, 60*time.Second))
	if ov["modelSource"] != "override" || ov["codecSource"] != "override" ||
		ov["model"] != "custom-tts-dir" || ov["codecModel"] != "custom-codec-dir" {
		t.Fatalf("model/codecModel 覆盖未生效: %+v", ov)
	}

	st := registryResult(t, registryCall(t, hc, 3, "moss-tts-onnx.status", map[string]any{}, 30*time.Second))
	if st["voices"].(float64) != 18 || st["defaultVoice"] != "Junhao" || st["concat"] != "padding" {
		t.Fatalf("moss status 不符: %+v", st)
	}

	// 真实模式：权重缺失 → acquire E_MODEL_NOT_READY + state=failed。
	root2 := t.TempDir()
	assemblePyProvider(t, root2, "moss-tts-onnx")
	grantPerms(t, root2, map[string][]string{})
	inst2 := startOctd(t, root2, "normal", map[string]string{"OCT_ENSURER_STUB": "0"})
	resp, err := acquireModel(t, inst2.client, "MOSS-TTS-Nano-100M-ONNX", 30*time.Second)
	if err != nil {
		t.Fatalf("acquire 调用失败: %v", err)
	}
	if resp.Error == nil || resp.Error.Code != -32019 {
		t.Fatalf("真实模式权重缺失应 E_MODEL_NOT_READY(-32019): %+v", resp.Error)
	}
	if st := modelState(t, inst2.client, "MOSS-TTS-Nano-100M-ONNX"); st != "failed" {
		t.Fatalf("加载失败后 state 应 failed，got %q", st)
	}
}

// ── 降级链闭环（判据 4）──────────────────────────────────────────

// assembleFallbackChain 装配真实插件集（hy-mt-server + opus-mt-server +
// capability-gateway），承载 translate 降级链闭环。
func assembleFallbackChain(t *testing.T, root string) {
	t.Helper()
	cp := func(src, dst string, mode os.FileMode) {
		b, err := os.ReadFile(src)
		if err != nil {
			t.Fatalf("读 %s: %v", src, err)
		}
		if err := os.WriteFile(dst, b, mode); err != nil {
			t.Fatal(err)
		}
	}
	hsDir := filepath.Join(root, "plugins", "hy-mt-server")
	if err := os.MkdirAll(hsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cp(filepath.Join(repoRoot, "plugins", "hy-mt-server", "manifest.json"),
		filepath.Join(hsDir, "manifest.json"), 0o644)
	cp(filepath.Join(repoRoot, "plugins", "hy-mt-server", "hy_mt_server.py"),
		filepath.Join(hsDir, "hy_mt_server.py"), 0o755)

	assemblePyProvider(t, root, "opus-mt-server")

	gwDir := filepath.Join(root, "plugins", "capability-gateway")
	if err := os.MkdirAll(gwDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cp(filepath.Join(repoRoot, "plugins", "capability-gateway", "manifest.json"),
		filepath.Join(gwDir, "manifest.json"), 0o644)
	cp(gatewayExe, filepath.Join(gwDir, "capability-gateway.exe"), 0o755)
}

// translateView 从 registry.capabilities.list 取 translate 能力视图。
func translateView(t *testing.T, hc *hostClient) (def string, fallbacks, providers []string) {
	t.Helper()
	resp, err := hc.call(1, "registry.capabilities.list", map[string]any{}, 15*time.Second)
	if err != nil {
		t.Fatalf("capabilities.list: %v", err)
	}
	if resp.Error != nil {
		t.Fatalf("capabilities.list 返回错误: %+v", resp.Error)
	}
	var caps []struct {
		Name      string   `json:"name"`
		Default   string   `json:"default"`
		Fallbacks []string `json:"fallbacks"`
		Providers []string `json:"providers"`
	}
	if err := json.Unmarshal(resp.Result, &caps); err != nil {
		t.Fatalf("能力视图解析: %v（%s）", err, resp.Result)
	}
	for _, c := range caps {
		if c.Name == "translate" {
			return c.Default, c.Fallbacks, c.Providers
		}
	}
	t.Fatalf("capabilities.list 缺 translate: %s", resp.Result)
	return "", nil, nil
}

// TestTranslateFallbackChain 降级链闭环：
//   - 显存探测成功（OCT_VRAM_GB=24）：default=hy_mt-v2（作者 default 在预算内），
//     能力视图 fallbacks 指向 opusMT 双方向模型；gateway invoke → hy-mt-server
//     （stub TR: 译文）；gateway warmup → 默认模型 hy_mt-v2 就绪。
//   - 显存探测失败（OCT_VRAM_GB 未设/空）：§9.6 MUST 退 fallbacks → default 解析
//     为 opusMT-zh-en；gateway warmup → opus-mt 进程经 manifest entry 声明驱动
//     拉起并就绪；gateway invoke → provider=opus-mt-server（hop 0）stub 译文。
func TestTranslateFallbackChain(t *testing.T) {
	// 场景 A：预算内（hy-mt 为默认），fallbacks 指向 opusMT；warmup 走 opusMT。
	root := t.TempDir()
	assembleFallbackChain(t, root)
	grantPerms(t, root, map[string][]string{"capability-gateway": {"local_model"}})
	inst := startOctd(t, root, "normal", map[string]string{
		"OCT_VRAM_GB": "24", "OCT_ENSURER_STUB": "1",
	})
	hc := inst.client

	def, fbs, providers := translateView(t, hc)
	if def != "hy_mt-v2" {
		t.Fatalf("预算内 translate default 应 hy_mt-v2，got %q", def)
	}
	if len(fbs) != 2 || fbs[0] != "opusMT-zh-en" || fbs[1] != "opusMT-en-zh" {
		t.Fatalf("translate fallbacks 应指向 opusMT 双方向: %+v", fbs)
	}
	if len(providers) != 2 || providers[0] != "hy-mt-server" || providers[1] != "opus-mt-server" {
		t.Fatalf("translate providers 应 [hy-mt-server, opus-mt-server]: %+v", providers)
	}

	// gateway invoke（不指定 modelId）→ 链首 hy-mt-server（stub TR: 译文）。
	inv := decodeResult(t, pluginCall(t, hc, 1, "capability-gateway", "invoke", map[string]any{
		"capability": "translate", "method": "convert",
		"params": map[string]any{"text": "hello", "from": "en", "to": "zh"},
	}, 60*time.Second))
	if inv["ok"] != true || inv["provider"] != "hy-mt-server" || inv["hop"].(float64) != 0 {
		t.Fatalf("预算内 invoke 应走 hy-mt-server hop0: %+v", inv)
	}
	ir, _ := inv["result"].(map[string]any)
	if ir == nil || !containsStr(ir["text"], "TR:") || ir["stub"] != true {
		t.Fatalf("hy-mt stub 译文不符: %+v", inv)
	}

	// gateway warmup（无偏好 → 能力默认模型 hy_mt-v2）→ 模型就绪。
	wu := decodeResult(t, pluginCall(t, hc, 2, "capability-gateway", "warmup", map[string]any{
		"capability": "translate",
	}, 60*time.Second))
	if wu["ok"] != true || wu["modelId"] != "hy_mt-v2" || wu["state"] != "ready" {
		t.Fatalf("warmup 应使默认模型 hy_mt-v2 就绪: %+v", wu)
	}
	if st := modelState(t, hc, "hy_mt-v2"); st != "ready" {
		t.Fatalf("warmup 后 hy_mt-v2 state 应 ready，got %q", st)
	}

	// 场景 B：显存探测失败 → §9.6 MUST 退 fallbacks（default=opusMT-zh-en）。
	root2 := t.TempDir()
	assembleFallbackChain(t, root2)
	grantPerms(t, root2, map[string][]string{"capability-gateway": {"local_model"}})
	inst2 := startOctd(t, root2, "normal", map[string]string{
		"OCT_VRAM_GB": "", "OCT_ENSURER_STUB": "1",
	})
	hc2 := inst2.client

	def2, _, providers2 := translateView(t, hc2)
	if def2 != "opusMT-zh-en" {
		t.Fatalf("探测失败 MUST 退 fallbacks（default=opusMT-zh-en），got %q", def2)
	}
	if len(providers2) == 0 || providers2[0] != "opus-mt-server" {
		t.Fatalf("探测失败后 providers 首位应 opus-mt-server: %+v", providers2)
	}

	// gateway warmup（探测失败 → 默认模型 opusMT-zh-en）→ opus-mt 进程经
	// manifest entry 声明驱动拉起并就绪（段 G ensurer 入口声明驱动闭环）。
	wu2 := decodeResult(t, pluginCall(t, hc2, 2, "capability-gateway", "warmup", map[string]any{
		"capability": "translate",
	}, 60*time.Second))
	if wu2["ok"] != true || wu2["modelId"] != "opusMT-zh-en" || wu2["state"] != "ready" {
		t.Fatalf("探测失败 warmup 应使 opusMT-zh-en 就绪: %+v", wu2)
	}
	if st := modelState(t, hc2, "opusMT-zh-en"); st != "ready" {
		t.Fatalf("warmup 后 opusMT-zh-en state 应 ready，got %q", st)
	}

	// gateway invoke（不指定 modelId）→ provider=opus-mt-server（降级链落地）。
	inv2 := decodeResult(t, pluginCall(t, hc2, 1, "capability-gateway", "invoke", map[string]any{
		"capability": "translate", "method": "convert",
		"params": map[string]any{"text": "hello", "from": "en", "to": "zh"},
	}, 60*time.Second))
	if inv2["ok"] != true || inv2["provider"] != "opus-mt-server" || inv2["hop"].(float64) != 0 {
		t.Fatalf("探测失败 invoke 应走 opus-mt-server hop0: %+v", inv2)
	}
	ir2, _ := inv2["result"].(map[string]any)
	if ir2 == nil || ir2["text"] != "OPUS:hello" || ir2["stub"] != true {
		t.Fatalf("opus-mt stub 译文不符: %+v", inv2)
	}
}
