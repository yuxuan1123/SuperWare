package main

// main.go：五方法 handlers（invoke/capabilities/setPreference/status/warmup，
// §16.2）与 invoke 路由主逻辑（provider 链 + 降级）。

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	sdk "superware/sdk/go"
)

// gateway 全局偏好 store（进程级单例；OCT_PLUGIN_DATA 注入）。
var store *prefsStore

func main() {
	sdk.Main(map[string]sdk.Handler{
		"invoke":        handleInvoke,
		"capabilities":  handleCapabilities,
		"setPreference": handleSetPreference,
		"status":        handleStatus,
		"warmup":        handleWarmup,
	}, sdk.MainOpts{})
}

// ensureStore 懒初始化偏好 store（OnReady 时机更早，但 handler 首调用
// 时 DataDir 已注入，惰性即可）。
func ensureStore(ch *sdk.Channel) {
	if store == nil {
		store = newPrefsStore(ch.DataDir())
	}
}

// gatewayCallTimeout invoke 内单次 provider 调用预算。
const gatewayCallTimeout = 2 * time.Minute

// invokeParams 是 invoke 请求（§16.2 统一入口）。
type invokeParams struct {
	Capability string          `json:"capability"`
	Method     string          `json:"method"`
	Params     json.RawMessage `json:"params"`
	ModelID    string          `json:"modelId"`
	TimeoutMs  int64           `json:"timeoutMs"`
}

// handleCapabilities 列出各能力的 provider 候选与生效偏好：
// registry.capabilities.list（name/default/fallbacks/limit）+ 本地偏好叠加。
func handleCapabilities(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	ensureStore(ch)
	ctx, cancel := context.WithTimeout(context.Background(), kernelViewTimeout)
	defer cancel()
	raw, err := ch.CallKernel(ctx, "registry.capabilities.list", map[string]any{})
	if err != nil {
		return nil, kernelErr("registry.capabilities.list", err)
	}
	// registry.capabilities.list 响应 = 能力视图数组（§5.6）。
	list, _ := raw.([]any)
	prefs := store.all()
	out := make([]map[string]any, 0, len(list))
	for _, item := range list {
		im, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name := strOf(im, "name")
		if !isGatewayCapability(name) {
			continue
		}
		entry := map[string]any{
			"name":      name,
			"default":   strOf(im, "default"),
			"fallbacks": fieldOf(im, "fallbacks"),
			"limit":     intOf(im, "limit"),
		}
		if p, ok := prefs[name]; ok {
			entry["preference"] = p
		} else {
			entry["preference"] = preference{}
		}
		out = append(out, entry)
	}
	return map[string]any{"ok": true, "capabilities": out}, nil
}

// handleSetPreference 写回网关偏好（§16.2）：校验能力存在（网关四能力 +
// capabilities.list 可见）→ 合并持久化 → 回读生效值。
func handleSetPreference(params json.RawMessage, ch *sdk.Channel) (any, error) {
	ensureStore(ch)
	var p struct {
		Capability string     `json:"capability"`
		Preference preference `json:"preference"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, paramErr("setPreference: bad params")
	}
	if !isGatewayCapability(p.Capability) {
		return nil, paramErr("setPreference: capability " + p.Capability + " 不在网关四能力（translate/ocr/stt/tts）")
	}
	if err := store.put(p.Capability, p.Preference); err != nil {
		return nil, ioErr("setPreference: 偏好持久化失败: " + err.Error())
	}
	return map[string]any{
		"ok": true, "capability": p.Capability, "preference": store.get(p.Capability),
	}, nil
}

// handleStatus 自检：全部偏好 + 各能力生效 provider 链 + 最近 invoke 记录。
func handleStatus(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	ensureStore(ch)
	ctx, cancel := context.WithTimeout(context.Background(), kernelViewTimeout)
	defer cancel()
	raw, err := ch.CallKernel(ctx, "registry.capabilities.list", map[string]any{})
	if err != nil {
		return nil, kernelErr("registry.capabilities.list", err)
	}
	views := viewMap(raw)
	prefs := store.all()
	summary := map[string]any{}
	for _, cap := range gatewayCapabilities {
		chain := resolveChain(cap, prefs[cap], views[cap])
		summary[cap] = map[string]any{
			"chain":           chain,
			"preference":      prefs[cap],
			"defaultProvider": defaultOf(views[cap]),
		}
	}
	res := map[string]any{
		"ok": true, "capabilities": summary, "preferences": prefs,
	}
	if last := store.lastInvoke(); last != nil {
		res["lastInvoke"] = last
	}
	return res, nil
}

// handleWarmup 预热（§16.2）：解析能力 fast/lowPower 档模型（偏好 →
// 默认模型回退）→ gate.model_ensure。响应 {ok,capability,modelId,state}。
func handleWarmup(params json.RawMessage, ch *sdk.Channel) (any, error) {
	ensureStore(ch)
	var p struct {
		Capability string `json:"capability"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, paramErr("warmup: bad params")
	}
	if !isGatewayCapability(p.Capability) {
		return nil, paramErr("warmup: capability " + p.Capability + " 不在网关四能力（translate/ocr/stt/tts）")
	}
	modelID := modelOfTier(store.get(p.Capability).Fast)
	if modelID == "" {
		// 回退：该能力默认模型（registry.models.list default 标记）。
		ctx, cancel := context.WithTimeout(context.Background(), kernelViewTimeout)
		defer cancel()
		raw, err := ch.CallKernel(ctx, "registry.models.list", map[string]any{})
		if err != nil {
			return nil, kernelErr("registry.models.list", err)
		}
		if list, ok := raw.([]any); ok {
			for _, item := range list {
				im, _ := item.(map[string]any)
				if strOf(im, "capability") == p.Capability && boolOf(im, "default") {
					modelID = strOf(im, "id")
					break
				}
			}
		}
	}
	if modelID == "" {
		return nil, &sdk.Error{Code: -32019, Message: "warmup: 能力 " + p.Capability + " 无可用模型",
			Data: &sdk.ErrorData{Diag: "E_MODEL_NOT_READY"}}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if _, err := ch.Gate().ModelEnsure(ctx, map[string]any{"modelId": modelID}); err != nil {
		return nil, gateErr("gate.model_ensure", err)
	}
	return map[string]any{
		"ok": true, "capability": p.Capability, "modelId": modelID, "state": "ready",
	}, nil
}

// handleInvoke 统一入口（§16.2）：按偏好/能力视图解析 provider 链，
// 逐个经 registry.call name 模式调 provider 的 method；失败按降级集合
// 依次重试。成功 → {ok,capability,provider,hop,modelId,result}；
// 全挂 → {ok:false,...,tried,error}（E 段口径，PROBLEMS 登记）。
func handleInvoke(params json.RawMessage, ch *sdk.Channel) (any, error) {
	ensureStore(ch)
	var p invokeParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, paramErr("invoke: bad params")
	}
	if !isGatewayCapability(p.Capability) {
		return nil, paramErr("invoke: capability " + p.Capability + " 不在网关四能力（translate/ocr/stt/tts）")
	}
	if p.Method == "" {
		return nil, paramErr("invoke: method required（provider 侧方法名）")
	}

	// 能力视图：default + fallbacks。
	ctx, cancel := context.WithTimeout(context.Background(), kernelViewTimeout)
	defer cancel()
	raw, err := ch.CallKernel(ctx, "registry.capabilities.list", map[string]any{})
	if err != nil {
		return nil, kernelErr("registry.capabilities.list", err)
	}
	views := viewMap(raw)
	chain := resolveChain(p.Capability, store.get(p.Capability), views[p.Capability])
	if len(chain) == 0 {
		// 无 provider：ok:false 响应体（与降级穷尽同形态，E 段口径）。
		return map[string]any{
			"ok": false, "capability": p.Capability, "tried": []string{},
			"error": map[string]any{
				"code": -32016, "diag": "E_TOOL_UNAVAILABLE",
				"message": fmt.Sprintf("invoke: 能力 %s 无 provider（registry.capabilities.list 无 providers）", p.Capability),
			},
		}, nil
	}

	// 显式 modelId：先 ensure（handover 前奏，§9.6）；失败不降级
	// （模型显式指定，换 provider 无意义）。
	if p.ModelID != "" {
		ectx, ecancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer ecancel()
		if _, err := ch.Gate().ModelEnsure(ectx, map[string]any{"modelId": p.ModelID}); err != nil {
			return nil, gateErr("gate.model_ensure", err)
		}
	}

	tried := make([]string, 0, len(chain))
	for i, provider := range chain {
		tried = append(tried, provider)
		pctx, pcancel := ctxForInvoke(p.TimeoutMs)
		res, err := callProvider(pctx, ch, provider, p.Method, p.Params, p.TimeoutMs)
		pcancel()
		if err == nil {
			rec := lastInvokeRec{
				Capability: p.Capability, Provider: provider,
				ModelID: p.ModelID, At: time.Now().Format(time.RFC3339),
			}
			_ = store.recordInvoke(rec)
			out := map[string]any{
				"ok": true, "capability": p.Capability,
				"provider": provider, "hop": i, "tried": tried, "result": res,
			}
			if p.ModelID != "" {
				out["modelId"] = p.ModelID
			}
			return out, nil
		}
		ee, ok := err.(*sdk.Error)
		if !ok {
			ee = &sdk.Error{Code: -32603, Message: err.Error()}
		}
		diag := ""
		if ee.Data != nil {
			diag = ee.Data.Diag
		}
		if !shouldDowngrade(diag) {
			// 业务错误：不降级。同样回 ok:false 响应体（tried/hop 标注
			// 可断言「未尝试下一家」，E 段口径）——错误帧仅用于网关自身
			// 参数错误。
			return map[string]any{
				"ok": false, "capability": p.Capability,
				"provider": provider, "hop": i, "tried": tried,
				"error": map[string]any{
					"code":    errCodeOr(ee, -32016),
					"diag":    diag,
					"message": ee.Message,
				},
			}, nil
		}
	}
	// 降级链穷尽：ok:false 响应体（tried/provider/hop 标注，E 段口径）。
	return map[string]any{
		"ok": false, "capability": p.Capability,
		"provider": chain[len(chain)-1], "hop": len(chain) - 1,
		"tried": tried,
		"error": map[string]any{
			"code": -32016, "diag": "E_TOOL_UNAVAILABLE",
			"message": fmt.Sprintf("invoke %s: providerChain 穷尽（tried %d）", p.Capability, len(tried)),
		},
	}, nil
}

// errCodeOr 错误码兜底（插件业务错误可能缺码，§5.8 数字码必须落在
// 内核区间外时由内核 CallPlugin 单源校验兜底）。
func errCodeOr(ee *sdk.Error, def int) int {
	if ee != nil && ee.Code != 0 {
		return ee.Code
	}
	return def
}

// callProvider 经 registry.call name 模式调 provider 插件方法（§5.6/§11.4）。
// 返回 provider 的 result；错误保留 diag（SDK Call M4 E 段起透出 diag）。
func callProvider(ctx context.Context, ch *sdk.Channel, provider, method string, params json.RawMessage, timeoutMs int64) (any, error) {
	if params == nil {
		params = json.RawMessage("{}")
	}
	return ch.Call(ctx, provider+"."+method, json.RawMessage(params))
}

// resolveChain 解析生效 provider 链：偏好 providerChain → preferredProvider
// → 能力视图 providers（default 模型所属插件排最前；fallbacks 是模型 id
// 不做 provider 展开——E 段口径，PROBLEMS 登记）。保序去重。
func resolveChain(capability string, p preference, view *capabilityView) []string {
	if chain := parseChain(p.ProviderChain); len(chain) > 0 {
		return dedupe(chain)
	}
	var out []string
	if p.PreferredProvider != "" {
		out = append(out, p.PreferredProvider)
	}
	if view != nil {
		out = append(out, view.Providers...)
	}
	return dedupe(out)
}

// ctxForInvoke invoke 内 provider 调用上下文预算。
func ctxForInvoke(timeoutMs int64) (context.Context, context.CancelFunc) {
	if timeoutMs <= 0 {
		timeoutMs = gatewayCallTimeout.Milliseconds()
	}
	return context.WithTimeout(context.Background(), time.Duration(timeoutMs)*time.Millisecond)
}

// viewMap 解析 capabilities.list 数组 → map[name]*capabilityView。
func viewMap(raw any) map[string]*capabilityView {
	out := map[string]*capabilityView{}
	var list []any
	switch v := raw.(type) {
	case []any:
		list = v
	case map[string]any:
		list, _ = v["capabilities"].([]any)
	}
	for _, item := range list {
		im, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name := strOf(im, "name")
		if name == "" {
			continue
		}
		v := &capabilityView{Name: name, Default: strOf(im, "default")}
		if fb, ok := fieldOf(im, "fallbacks").([]any); ok {
			for _, f := range fb {
				if s, ok := f.(string); ok {
					v.Fallbacks = append(v.Fallbacks, s)
				}
			}
		}
		if pv, ok := fieldOf(im, "providers").([]any); ok {
			for _, f := range pv {
				if s, ok := f.(string); ok {
					v.Providers = append(v.Providers, s)
				}
			}
		}
		out[name] = v
	}
	return out
}

func defaultOf(v *capabilityView) string {
	if v == nil {
		return ""
	}
	return v.Default
}

// gateErr gate.* 失败包装（diag 透传，§5.8 单源）。
func gateErr(what string, err error) *sdk.Error {
	if ee, ok := err.(*sdk.Error); ok && ee.Data != nil && ee.Data.Diag != "" {
		return &sdk.Error{Code: ee.Code, Message: what + ": " + ee.Message, Data: ee.Data}
	}
	return &sdk.Error{Code: -32603, Message: what + ": " + err.Error()}
}

// kernelErr 内核视图调用失败包装（diag 透传）。
func kernelErr(what string, err error) *sdk.Error {
	if ee, ok := err.(*sdk.Error); ok && ee.Data != nil && ee.Data.Diag != "" {
		return &sdk.Error{Code: ee.Code, Message: what + ": " + ee.Message, Data: ee.Data}
	}
	return &sdk.Error{Code: -32603, Message: what + ": " + err.Error()}
}

func paramErr(msg string) *sdk.Error {
	return &sdk.Error{Code: -32602, Message: msg, Data: &sdk.ErrorData{Diag: "E_INVALID_PARAMS"}}
}

func ioErr(msg string) *sdk.Error {
	return &sdk.Error{Code: -32010, Message: msg, Data: &sdk.ErrorData{Diag: "E_IO"}}
}
