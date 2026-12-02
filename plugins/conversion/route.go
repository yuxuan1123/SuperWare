package main

// route.go：conversion.convert 编排入口（§16.1）——一跳/多跳转换与批量
// 转换全部经内核 registry.call（graph:"shortest" 多跳编排，§10.1），
// 原地能力（from==to + capability）经 capability-gateway.invoke 路由
// （§10.2 能力边不进 BFS 由网关路由）。本插件不带图数据、不自行串联
// 多跳、不做文件 IO——纯编排器客户端（M3 B 段拍板：多跳 params 原样
// 传递每一跳，最终结果 = 最后一跳返回值）。

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	sdk "superware/sdk/go"
)

// convertRequest 单次转换请求（顶层 from/to 缺省时从 params 补全——
// 参数补全语义之一，对齐老 1.0「from 缺省取输入扩展名」的意图）。
type convertRequest struct {
	From       string          `json:"from"`
	To         string          `json:"to"`
	Params     json.RawMessage `json:"params"`
	TimeoutMs  int64           `json:"timeoutMs"`
	Capability string          `json:"capability"`
}

// batchItem 是批量转换的单条目（batch 数组元素）。
type batchItem struct {
	Index      int             `json:"index"`
	From       string          `json:"from"`
	To         string          `json:"to"`
	Params     json.RawMessage `json:"params"`
	TimeoutMs  int64           `json:"timeoutMs"`
	Capability string          `json:"capability"`
}

// batchResult 批量单条结果（部分失败合法，不回整体错误帧）。
type batchResult struct {
	Index  int             `json:"index"`
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *sdk.Error      `json:"error,omitempty"`
}

// handleConvert 执行转换：batch 非空 → 并发批量；否则单次。
// 响应形态：
//
//	单次: {ok:true, from, to, result:<最终跳返回>, path:[...], cached, totalEstMs}
//	原地: {ok:true, inPlace:true, capability, provider, result}
//	批量: {ok:true, total, succeeded, failed, results:[batchResult]}
func handleConvert(params json.RawMessage, ch *sdk.Channel) (any, error) {
	var top struct {
		Batch []json.RawMessage `json:"batch"`
	}
	_ = json.Unmarshal(params, &top)
	if len(top.Batch) > 0 {
		return handleBatch(params, ch)
	}
	return handleSingle(params, ch)
}

// handleSingle 单次转换（§16.1 格式转换入口）。
func handleSingle(params json.RawMessage, ch *sdk.Channel) (any, error) {
	var p convertRequest
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, paramErr("convert: bad params")
	}
	from, to, err := completeFromTo(p.From, p.To, p.Params)
	if err != nil {
		return nil, err
	}

	// §10.2 原地能力：from==to + capability → capability-gateway.invoke。
	if from == to {
		if p.Capability != "" {
			return invokeInPlace(ch, from, p.Capability, p.Params, p.TimeoutMs)
		}
		return nil, paramErr("convert: from==to 需 capability（原地能力施加，§10.2）")
	}

	ctx, cancel := callCtx(p.TimeoutMs)
	defer cancel()
	raw, err := ch.CallGraph(ctx, from, to, json.RawMessage(p.Params), p.TimeoutMs)
	if err != nil {
		return nil, sdkCallErr("registry.call graph", err)
	}
	return map[string]any{
		"ok":         true,
		"from":       from,
		"to":         to,
		"result":     fieldOf(raw, "result"),
		"path":       fieldOf(raw, "path"),
		"cached":     boolOf(mapOf(raw), "cached"),
		"totalEstMs": totalEstOf(raw),
	}, nil
}

// invokeInPlace 原地能力施加（§10.2）：统一经 capability-gateway.invoke
// 路由（provider 选择/模型档/降级链在网关侧，编排器不直接选 provider）。
func invokeInPlace(ch *sdk.Channel, format, capability string, params json.RawMessage, timeoutMs int64) (any, error) {
	ctx, cancel := callCtx(timeoutMs)
	defer cancel()
	raw, err := ch.Call(ctx, "capability-gateway.invoke", map[string]any{
		"capability": capability,
		"method":     capabilityMethod(capability),
		"params":     json.RawMessage(params),
		"timeoutMs":  timeoutMs,
	})
	if err != nil {
		return nil, sdkCallErr("capability-gateway.invoke", err)
	}
	gw := mapOf(raw)
	res := map[string]any{
		"ok":         true,
		"inPlace":    true,
		"format":     format,
		"capability": capability,
		"provider":   gw["provider"],
		"modelId":    gw["modelId"],
		"hop":        gw["hop"],
		"result":     gw["result"],
	}
	if ok, isOK := gw["ok"].(bool); isOK && !ok {
		// 网关降级链穷尽（ok:false 响应体，E 段口径）：编排器如实转告。
		res["ok"] = false
		res["error"] = gw["error"]
		res["tried"] = gw["tried"]
	}
	return res, nil
}

// capabilityMethod 能力动作 → provider 侧方法名。ocr/stt/tts/translate 的
// provider 均以 convert 方法承载格式转换（M4 C/D 段统一契约）；translate
// 的 provider 侧方法由 F 段插件 functions 定义（此处保守回退 convert）。
func capabilityMethod(capability string) string {
	switch capability {
	case "translate":
		return "convert"
	default:
		return "convert"
	}
}

// handleBatch 批量转换：并发执行、结果按序回填（并发互不串扰——各条目
// 独立请求 id/独立产物，SDK 多路分派保证响应归位，M4 E 段）。
func handleBatch(params json.RawMessage, ch *sdk.Channel) (any, error) {
	var top struct {
		Batch []json.RawMessage `json:"batch"`
	}
	if err := json.Unmarshal(params, &top); err != nil {
		return nil, paramErr("convert: batch 解析失败")
	}
	if len(top.Batch) > 32 {
		return nil, paramErr("convert: batch 单次上限 32 条")
	}
	results := make([]batchResult, len(top.Batch))
	var wg sync.WaitGroup
	for i, raw := range top.Batch {
		wg.Add(1)
		go func(i int, raw json.RawMessage) {
			defer wg.Done()
			res, err := handleSingle(raw, ch)
			br := batchResult{Index: i, OK: err == nil}
			if err != nil {
				if ee, ok := err.(*sdk.Error); ok {
					br.Error = ee
				} else {
					br.Error = &sdk.Error{Code: -32603, Message: err.Error()}
				}
			}
			if res != nil {
				if b, merr := json.Marshal(res); merr == nil {
					br.Result = b
				}
			}
			results[i] = br
		}(i, raw)
	}
	wg.Wait()
	succeeded, failed := 0, 0
	for _, r := range results {
		if r.OK {
			succeeded++
		} else {
			failed++
		}
	}
	return map[string]any{
		"ok":        true,
		"total":     len(results),
		"succeeded": succeeded,
		"failed":    failed,
		"results":   results,
	}, nil
}

// completeFromTo 顶层 from/to 缺省时从 params 补全（参数补全语义）。
func completeFromTo(from, to string, params json.RawMessage) (string, string, error) {
	var nested struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if len(params) > 0 {
		_ = json.Unmarshal(params, &nested)
	}
	if from == "" {
		from = nested.From
	}
	if to == "" {
		to = nested.To
	}
	if from == "" || to == "" {
		return "", "", paramErr("convert: from/to required（顶层或 params 内）")
	}
	return from, to, nil
}

// callCtx 单跳编排调用的上下文超时（timeoutMs 缺省给 3 分钟预算，
// doc 链多跳各跳可能数十秒；内核 request_timeout_ms 仍兜底）。
func callCtx(timeoutMs int64) (context.Context, context.CancelFunc) {
	if timeoutMs <= 0 {
		timeoutMs = 180_000
	}
	return context.WithTimeout(context.Background(), time.Duration(timeoutMs)*time.Millisecond)
}

// totalEstOf 从 graph 编排响应取 totalEstMs（path 视图补全）。
func totalEstOf(raw any) int64 {
	m := mapOf(raw)
	hops, _ := m["path"].([]any)
	var total int64
	for _, h := range hops {
		if hm, ok := h.(map[string]any); ok {
			total += intOf(hm, "estMs")
		}
	}
	return total
}

// mapOf any → map（类型断言安全版）。
func mapOf(v any) map[string]any {
	m, _ := v.(map[string]any)
	if m == nil {
		return map[string]any{}
	}
	return m
}

// ---- 插件错误构造（§5.8 单源：code↔diag 匹配，M4 C 段口径）----

func paramErr(msg string) *sdk.Error {
	return &sdk.Error{Code: -32602, Message: msg, Data: &sdk.ErrorData{Diag: "E_INVALID_PARAMS"}}
}

// kernelErr 内核视图调用失败（透传内核错误码；网关/编排类错误不伪造）。
func kernelErr(what string, err error) *sdk.Error {
	if ee, ok := err.(*sdk.Error); ok {
		return &sdk.Error{Code: ee.Code, Message: what + ": " + ee.Message, Data: ee.Data}
	}
	return &sdk.Error{Code: -32603, Message: what + ": " + err.Error()}
}

// sdkCallErr registry.call 失败：diag 若是 §5.8 已知码（内核透传），
// 保持码一致回传；否则包装 -32016（编排无可用工具路径）。
func sdkCallErr(what string, err error) *sdk.Error {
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
