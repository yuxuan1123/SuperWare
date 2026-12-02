// capability-gateway：ocr/stt/tts/translate 四能力统一路由（§16.2 tool/Go）——
// provider 选择（registry.capabilities.list + 本地偏好）、降级链（providerChain
// 依次重试）、fast/slow/lowPower 三档（handover/量化档语义，§9.6）、
// warmup（gate.model_ensure）、status 自检。错误码使用 §5.8 全表。
//
// E 段口径（文档外扩展，docs/PROBLEMS.md 登记）：
//   - 偏好持久化落 OCT_PLUGIN_DATA/gateway-preferences.json（插件数据区，
//     §6 布局；user-settings.json 是内核 config 目录文件，插件无通道定位
//     内核 root，且 §12.5 设置写回经内核 RPC——G 段 plugin.setSettings
//     落地后由宿主把表单值推给本插件）。
//   - invoke 全挂返回 ok:false 响应体（tried/provider/hop 标注），错误帧
//     仅用于网关自身参数错误——§5.8 错误帧 data 只透传 diag，降级链
//     标注走响应体更完整。
//   - 降级触发条件 = provider 调用失败且 diag ∈ 降级集合（down/crashed/
//     timeout/missing/model_not_ready）；业务错误（参数/IO/工具缺失等）
//     直接回传不降级（换 provider 无意义）。
package main

import (
	"encoding/json"
	"strings"
	"time"
)

// preference 是单能力的网关偏好（settingsSchema 语义，§16.2）。
type preference struct {
	PreferredProvider string `json:"preferredProvider,omitempty"`
	ProviderChain     string `json:"providerChain,omitempty"`
	HandoverStrategy  string `json:"handoverStrategy,omitempty"`
	Fast              string `json:"fast,omitempty"`     // provider:model
	Slow              string `json:"slow,omitempty"`     // provider:model
	LowPower          string `json:"lowPower,omitempty"` // provider:model
	AllowVramDegrade  bool   `json:"allowVramDegrade"`
}

// capabilities 常量（§16.2 四能力）。
var gatewayCapabilities = []string{"translate", "ocr", "stt", "tts"}

// isGatewayCapability 判断是否网关管理的四能力。
func isGatewayCapability(c string) bool {
	for _, v := range gatewayCapabilities {
		if c == v {
			return true
		}
	}
	return false
}

// parseChain 解析 provider 降级链（逗号分隔，去空白、去空项）。
func parseChain(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		p := strings.TrimSpace(part)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// modelOfTier 解析 "provider:model" 档位字符串 → modelId（无冒号时整体
// 视为 modelId；空 → 空）。
func modelOfTier(tier string) string {
	t := strings.TrimSpace(tier)
	if t == "" {
		return ""
	}
	if i := strings.LastIndex(t, ":"); i >= 0 {
		return strings.TrimSpace(t[i+1:])
	}
	return t
}

// diagDowngrades 是触发降级的诊断码集合（provider 不可用类）。业务错误
// 不在此列（换 provider 无意义，直接回传）。
var diagDowngrades = map[string]bool{
	"E_PLUGIN_DOWN":        true,
	"E_PLUGIN_CRASHED":     true,
	"E_TIMEOUT":            true,
	"E_PLUGIN_MISSING":     true,
	"E_MODEL_NOT_READY":    true,
	"E_MODEL_LOAD_TIMEOUT": true,
	"E_VRAM_INSUFFICIENT":  true,
}

// shouldDowngrade 判断错误是否触发降级。
func shouldDowngrade(diag string) bool {
	return diagDowngrades[diag]
}

// dedupe 去重保序。
func dedupe(list []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range list {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// capabilityView 是 registry.capabilities.list 条目视图。
type capabilityView struct {
	Name      string   `json:"name"`
	Default   string   `json:"default"`
	Fallbacks []string `json:"fallbacks"`
	Limit     int      `json:"limit"`
	Providers []string `json:"providers"` // 提供模型的插件 id（default 模型所属插件排最前，E 段扩展）
}

// marshal 序列化（内部数据保证合法）。
func marshal(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage("null")
	}
	return b
}

// kernelViewTimeout 内核视图调用的统一超时（内存级短路径）。
const kernelViewTimeout = 10 * time.Second

// ---- any 视图提取小工具（SDK CallKernel 返回 any）----

// fieldOf 从 map[string]any 里取字段；非 map 返回 nil。
func fieldOf(v any, key string) any {
	if m, ok := v.(map[string]any); ok {
		return m[key]
	}
	return nil
}

func strOf(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

func intOf(m map[string]any, key string) int64 {
	switch v := m[key].(type) {
	case float64:
		return int64(v)
	case json.Number:
		i, _ := v.Int64()
		return i
	}
	return 0
}

func boolOf(m map[string]any, key string) bool {
	b, _ := m[key].(bool)
	return b
}
