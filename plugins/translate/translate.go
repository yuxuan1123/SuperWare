package main

// translate.go：文本翻译 + 语言表 + 设置持久化 + 日志缓冲（§16.1 22 RPC
// 面的核心域逻辑）。全部跨插件调用经官方 SDK（registry.call/gate.*），
// 本文件零协议帧。

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	sdk "superware/sdk/go"
)

// ---- 语言表（内置；与网关能力解耦，翻译方向校验用）----

var langNames = map[string]string{
	"auto": "自动检测",
	"zh":   "中文",
	"en":   "英语",
	"ja":   "日语",
	"ko":   "韩语",
	"fr":   "法语",
	"de":   "德语",
	"es":   "西班牙语",
	"ru":   "俄语",
}

// handlePing 探活（SDK 快路径已处理 ping，此处承接函数面同名注册）。
func handlePing(_ json.RawMessage, _ *sdk.Channel) (any, error) {
	return map[string]any{"pong": true, "plugin": "translate"}, nil
}

// handleLangs 语言列表（§16.1）。
func handleLangs(_ json.RawMessage, _ *sdk.Channel) (any, error) {
	langs := make([]map[string]string, 0, len(langNames))
	for code, name := range langNames {
		langs = append(langs, map[string]string{"code": code, "name": name})
	}
	sort.Slice(langs, func(i, j int) bool { return langs[i]["code"] < langs[j]["code"] })
	return map[string]any{"langs": langs}, nil
}

// handleDirections 翻译方向：auto→任意目标 + 任意两两有向对。
func handleDirections(_ json.RawMessage, _ *sdk.Channel) (any, error) {
	codes := make([]string, 0, len(langNames))
	for c := range langNames {
		if c != "auto" {
			codes = append(codes, c)
		}
	}
	sort.Strings(codes)
	type dir struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	var dirs []dir
	for _, to := range codes {
		dirs = append(dirs, dir{From: "auto", To: to})
	}
	for _, from := range codes {
		for _, to := range codes {
			if from != to {
				dirs = append(dirs, dir{From: from, To: to})
			}
		}
	}
	return map[string]any{"directions": dirs}, nil
}

// ---- 设置持久化（translate-settings.json；engine/config 同一 store）----

type settings struct {
	Engine          string  `json:"engine"`          // 引擎偏好（provider 提示；默认 "" = 网关自选）
	SourceLang      string  `json:"sourceLang"`      // 默认 auto
	TargetLang      string  `json:"targetLang"`      // 默认 zh
	AutoDetect      bool    `json:"autoDetect"`      // 自动检测源语言
	VadRms          float64 `json:"vadRms"`          // §16.1 VAD 阈值（settingsSchema 默认 0.01）
	VoiceIntervalMs int64   `json:"voiceIntervalMs"` // 语音分句间隔（默认 4000）
}

type settingsStore struct {
	mu   sync.Mutex
	path string
	s    settings
}

var store *settingsStore

func ensureSettings(ch *sdk.Channel) *settingsStore {
	if store == nil {
		s := &settingsStore{
			path: filepath.Join(ch.DataDir(), "translate-settings.json"),
			s: settings{
				SourceLang: "auto", TargetLang: "zh", AutoDetect: true,
				VadRms: 0.01, VoiceIntervalMs: 4000,
			},
		}
		if b, err := os.ReadFile(s.path); err == nil {
			_ = json.Unmarshal(b, &s.s)
		}
		store = s
	}
	return store
}

func (s *settingsStore) save() {
	b, err := json.MarshalIndent(s.s, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(s.path, b, 0o644)
}

func (s *settingsStore) get() settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.s
}

// ---- 日志环形缓冲（100 条，进程生命周期）----

type logBuf struct {
	mu   sync.Mutex
	ring []map[string]any
}

var logs = &logBuf{}

func logf(level, msg string) {
	logs.mu.Lock()
	logs.ring = append(logs.ring, map[string]any{
		"ts": time.Now().UnixMilli(), "level": level, "msg": msg,
	})
	if len(logs.ring) > 100 {
		logs.ring = logs.ring[len(logs.ring)-100:]
	}
	logs.mu.Unlock()
}

func handleLogs(_ json.RawMessage, _ *sdk.Channel) (any, error) {
	logs.mu.Lock()
	out := make([]map[string]any, len(logs.ring))
	copy(out, logs.ring)
	logs.mu.Unlock()
	return map[string]any{"logs": out}, nil
}

// ---- engine / config 四面（§16.1；引擎偏好仅提示，provider 实际选择在网关）----

func handleEngineGet(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	return map[string]any{"engine": ensureSettings(ch).get().Engine}, nil
}

func handleEngineSet(params json.RawMessage, ch *sdk.Channel) (any, error) {
	var p struct {
		Engine string `json:"engine"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.Engine == "" {
		return nil, paramErr("engine.set: engine required")
	}
	st := ensureSettings(ch)
	st.mu.Lock()
	st.s.Engine = p.Engine
	st.mu.Unlock()
	st.save()
	logf("info", "engine.set → "+p.Engine)
	return map[string]any{"ok": true, "engine": p.Engine}, nil
}

func handleConfigGet(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	s := ensureSettings(ch).get()
	return map[string]any{
		"engine":          s.Engine,
		"sourceLang":      s.SourceLang,
		"targetLang":      s.TargetLang,
		"autoDetect":      s.AutoDetect,
		"vadRms":          s.VadRms,
		"voiceIntervalMs": s.VoiceIntervalMs,
	}, nil
}

func handleConfigSet(params json.RawMessage, ch *sdk.Channel) (any, error) {
	var p struct {
		SourceLang      *string  `json:"sourceLang"`
		TargetLang      *string  `json:"targetLang"`
		AutoDetect      *bool    `json:"autoDetect"`
		VadRms          *float64 `json:"vadRms"`
		VoiceIntervalMs *int64   `json:"voiceIntervalMs"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, paramErr("config.set: bad params")
	}
	st := ensureSettings(ch)
	st.mu.Lock()
	if p.SourceLang != nil {
		if _, ok := langNames[*p.SourceLang]; !ok {
			st.mu.Unlock()
			return nil, paramErr("config.set: sourceLang 不在语言表")
		}
		st.s.SourceLang = *p.SourceLang
	}
	if p.TargetLang != nil {
		if _, ok := langNames[*p.TargetLang]; !ok {
			st.mu.Unlock()
			return nil, paramErr("config.set: targetLang 不在语言表")
		}
		st.s.TargetLang = *p.TargetLang
	}
	if p.AutoDetect != nil {
		st.s.AutoDetect = *p.AutoDetect
	}
	if p.VadRms != nil {
		if *p.VadRms < 0 {
			st.mu.Unlock()
			return nil, paramErr("config.set: vadRms ≥ 0")
		}
		st.s.VadRms = *p.VadRms
	}
	if p.VoiceIntervalMs != nil {
		if *p.VoiceIntervalMs < 1000 {
			st.mu.Unlock()
			return nil, paramErr("config.set: voiceIntervalMs ≥ 1000")
		}
		st.s.VoiceIntervalMs = *p.VoiceIntervalMs
	}
	s := st.s
	st.mu.Unlock()
	st.save()
	logf("info", "config.set 已持久化")
	return map[string]any{
		"ok": true, "sourceLang": s.SourceLang, "targetLang": s.TargetLang,
		"autoDetect": s.AutoDetect, "vadRms": s.VadRms,
		"voiceIntervalMs": s.VoiceIntervalMs,
	}, nil
}

// ---- 文本翻译（§16.1：网关 invoke translate 能力）----

// translateRequest 是 translate.translate 的入参。
type translateRequest struct {
	Text   string `json:"text"`
	From   string `json:"from"`
	To     string `json:"to"`
	Engine string `json:"engine"`
}

// handleTranslate 文本翻译：补全 from/to（默认 auto/zh 或设置值）→
// capability-gateway.invoke {capability:"translate", method:"convert"}。
// 成功 {ok,provider,modelId,hop,result}；网关全挂 → ok:false 透传标注。
func handleTranslate(params json.RawMessage, ch *sdk.Channel) (any, error) {
	var p translateRequest
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, paramErr("translate: bad params")
	}
	if p.Text == "" {
		return nil, paramErr("translate: text required")
	}
	st := ensureSettings(ch).get()
	if p.From == "" {
		p.From = st.SourceLang
	}
	if p.To == "" {
		p.To = st.TargetLang
	}
	if p.From == "auto" {
		p.From = "auto"
	} else if _, ok := langNames[p.From]; !ok {
		return nil, paramErr("translate: from 不在语言表")
	}
	if _, ok := langNames[p.To]; !ok {
		return nil, paramErr("translate: to 不在语言表")
	}

	// 网关 provider 侧契约：translate 能力的 provider 以 convert 方法承载
	// 推理（M4 C/D 段统一契约；hy-mt 真实现后续对齐）。
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	raw, err := ch.Call(ctx, "capability-gateway.invoke", map[string]any{
		"capability": "translate",
		"method":     "convert",
		"params": map[string]any{
			"text": p.Text, "from": p.From, "to": p.To, "engine": p.Engine,
		},
		"timeoutMs": 120000,
	})
	if err != nil {
		logf("error", "translate 网关调用失败: "+err.Error())
		return nil, gatewayErr("capability-gateway.invoke translate", err)
	}
	gw := mapOf(raw)
	out := map[string]any{
		"from":     p.From,
		"to":       p.To,
		"provider": gw["provider"],
		"modelId":  gw["modelId"],
		"hop":      gw["hop"],
		"result":   gw["result"],
	}
	if ok, isOK := gw["ok"].(bool); isOK && !ok {
		// 网关降级链穷尽：ok:false 响应体（E 段口径），如实转告。
		out["ok"] = false
		out["error"] = gw["error"]
		out["tried"] = gw["tried"]
		logf("error", "translate 网关全挂（降级链穷尽）")
		return out, nil
	}
	out["ok"] = true
	logf("info", "translate ok: "+p.Text[:minInt(len(p.Text), 32)])
	return out, nil
}

// ---- models.status（缺失预警，§16.1）----

// handleModelsStatus 翻译相关模型状态：gate.model_list 全量视图 +
// requiresCapabilities[translate,ocr,stt] 逐项标注可用性（能力视图经
// registry.capabilities.list 查证）。缺失能力 → warning 列表（不崩溃）。
func handleModelsStatus(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	models, err := ch.Gate().ModelList(ctx)
	if err != nil {
		return nil, gateErr("gate.model_list", err)
	}
	// 能力视图（内核 registry.capabilities.list 插件面开放集，E 段）。
	caps, err := ch.CallKernel(ctx, "registry.capabilities.list", map[string]any{})
	if err != nil {
		return nil, kernelErr("registry.capabilities.list", err)
	}
	have := map[string]bool{}
	for _, e := range asSlice(mapOf(caps)["capabilities"]) {
		if id, ok := mapOf(e)["id"].(string); ok {
			have[id] = true
		}
	}
	var warnings []string
	for _, cap := range []string{"translate", "ocr", "stt"} {
		if !have[cap] {
			warnings = append(warnings, cap+": 无 provider（requiresCapabilities 未满足）")
		}
	}
	return map[string]any{
		"models":   models,
		"warnings": warnings,
		"ready":    len(warnings) == 0,
	}, nil
}

// ---- 小工具 ----

func mapOf(v any) map[string]any {
	m, _ := v.(map[string]any)
	if m == nil {
		return map[string]any{}
	}
	return m
}

func asSlice(v any) []any {
	s, _ := v.([]any)
	return s
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// ---- 插件错误构造（§5.8 单源：code↔diag 匹配，M4 C 段口径）----

func paramErr(msg string) *sdk.Error {
	return &sdk.Error{Code: -32602, Message: msg, Data: &sdk.ErrorData{Diag: "E_INVALID_PARAMS"}}
}

// gateErr gate.* 调用失败（透传内核错误码，不伪造）。
func gateErr(what string, err error) *sdk.Error {
	if ee, ok := err.(*sdk.Error); ok {
		return &sdk.Error{Code: ee.Code, Message: what + ": " + ee.Message, Data: ee.Data}
	}
	return &sdk.Error{Code: -32603, Message: what + ": " + err.Error()}
}

// kernelErr 内核视图调用失败（透传错误码）。
func kernelErr(what string, err error) *sdk.Error {
	if ee, ok := err.(*sdk.Error); ok {
		return &sdk.Error{Code: ee.Code, Message: what + ": " + ee.Message, Data: ee.Data}
	}
	return &sdk.Error{Code: -32603, Message: what + ": " + err.Error()}
}

// gatewayErr registry.call 失败：diag 若是 §5.8 已知码保持码一致回传；
// 否则包装 -32016（编排无可用工具路径）。
func gatewayErr(what string, err error) *sdk.Error {
	if ee, ok := err.(*sdk.Error); ok && ee.Data != nil && ee.Data.Diag != "" {
		switch ee.Data.Diag {
		case "E_TOOL_UNAVAILABLE", "E_PLUGIN_CRASHED", "E_PLUGIN_DOWN",
			"E_TIMEOUT", "E_INVALID_PARAMS", "E_IO", "E_MODEL_NOT_READY",
			"E_PLUGIN_MISSING":
			return &sdk.Error{Code: ee.Code, Message: what + ": " + ee.Message, Data: ee.Data}
		}
	}
	return &sdk.Error{Code: -32016, Message: what + ": " + err.Error(),
		Data: &sdk.ErrorData{Diag: "E_TOOL_UNAVAILABLE"}}
}
