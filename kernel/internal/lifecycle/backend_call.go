package lifecycle

// backend_call.go：进程型 backend 的 infer 调用隧道（M4 收口 D 方案）。
//
// 背景（文档外扩展，PROBLEMS 登记）：M4 B 段就绪协议只有 ready/acquire/
// release/shutdown 控制面，没有推理调用面；capability-gateway 的 invoke 走
// registry.call(name=<provider>.<method>)，对 load_mode=disabled 的进程型
// backend 直接 E_PLUGIN_DOWN——能力视图有 provider、实际调不动。
//
// 口径（用户拍板 2026-12-04，D 方案；A/B/C 方案作废）：
//   - registry.call name 未命中 functions 注册表时，若 name 前缀命中「已登记
//     且声明 backend.kind=process」的插件 → 转 ensurer.BackendCall；
//   - 未 ensure 自动 ensure；ensure 失败 → E_MODEL_NOT_READY；
//   - infer 超时 → E_TIMEOUT；backend EOF → 在途全部 E_MODEL_NOT_READY
//     （ensurer 侧 failAll 已保证）。
//   - 网关零改动（硬判据：git diff --stat -- plugins/capability-gateway 为空）。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"superware/kernel/internal/errs"
)

// splitProcessProvider 按「已登记且声明 process backend」的插件 id 切分
// registry.call name（<pluginID>.<method>）。取最长前缀匹配（插件 id 允许
// 含点，避免短 id 误吞长 id）。
func (m *Manager) splitProcessProvider(name string) (pluginID, method string, ok bool) {
	v := m.procBackendView()
	best := ""
	for id := range v.byPlugin {
		if strings.HasPrefix(name, id+".") && len(id) > len(best) {
			best = id
		}
	}
	if best == "" {
		return "", "", false
	}
	rest := strings.TrimPrefix(name, best+".")
	if rest == "" {
		return "", "", false
	}
	return best, rest, true
}

// defaultModelOf 取插件声明给该 backend 的 default 模型（无 default 取第一条
// 声明），用于 infer 前自动 ensure。
func (m *Manager) defaultModelOf(pluginID, backend string) string {
	m.mu.Lock()
	var decls []ProvidedModel
	if p := m.plugins[pluginID]; p != nil {
		decls = p.Manifest.ProvidesModels
	}
	m.mu.Unlock()
	first := ""
	for _, pm := range decls {
		if strings.TrimSpace(pm.Backend) != backend {
			continue
		}
		if first == "" {
			first = pm.ID
		}
		if pm.Default {
			return pm.ID
		}
	}
	return first
}

// ensureMargin 是 ensure 预算在 coldStartMs 之上的余量（进程拉起 + 就绪
// 握手 + 宿主调度抖动）。PROBLEMS 215：原实现让 Ensure 与 infer 共用
// request_timeout_ms，接真实推理时「冷启动 15s + 推理耗时」必顶穿 30s。
const ensureMargin = 5 * time.Second

// coldStartOf 取模型声明的冷启动预算（coldStartMs）。未声明或未找到模型时
// 返回 0，调用方按「与 infer 同预算」的旧口径兜底。
func (m *Manager) coldStartOf(pluginID, backend, modelID string) time.Duration {
	m.mu.Lock()
	var decls []ProvidedModel
	if p := m.plugins[pluginID]; p != nil {
		decls = p.Manifest.ProvidesModels
	}
	m.mu.Unlock()
	for _, pm := range decls {
		if pm.ID != modelID || strings.TrimSpace(pm.Backend) != backend {
			continue
		}
		if pm.ColdStartMs > 0 {
			return time.Duration(pm.ColdStartMs) * time.Millisecond
		}
		return 0
	}
	return 0
}

// CallProcessBackend 经 ensurer infer 隧道调用进程型 backend（错误语义见
// 文件头）。timeoutMs<=0 时取插件 manifest 的 request_timeout_ms。
//
// 超时预算（PROBLEMS 215，M5 段 0）：ensure 与 infer 分账——
// ensure 用 coldStartMs + ensureMargin（缺声明时退化为 infer 预算），
// infer 用 request_timeout_ms。两者互不挤占。
func (m *Manager) CallProcessBackend(pluginID, backend, method string,
	params json.RawMessage, timeoutMs int64) (json.RawMessage, *errs.Error) {
	modelID := m.defaultModelOf(pluginID, backend)
	if modelID == "" {
		return nil, errs.ModelNotReady(fmt.Sprintf("%s 未声明 backend %s 的模型（providesModels 空）", pluginID, backend))
	}
	if m.ens == nil {
		return nil, errs.PluginDown(pluginID)
	}
	if timeoutMs <= 0 {
		m.mu.Lock()
		if p := m.plugins[pluginID]; p != nil {
			timeoutMs = p.Manifest.RequestTimeoutMs()
		}
		m.mu.Unlock()
		if timeoutMs <= 0 {
			timeoutMs = 30000
		}
	}
	timeout := time.Duration(timeoutMs) * time.Millisecond

	// 未 ensure 自动 ensure（进程型 ensurer 内 acquire 帧幂等）。
	// ensure 独立预算：冷启动可能远长于单次推理超时。
	ensureBudget := m.coldStartOf(pluginID, backend, modelID) + ensureMargin
	if ensureBudget <= ensureMargin {
		ensureBudget = timeout // 未声明 coldStartMs：沿用 infer 预算（旧口径）
	}
	ensureCtx, cancelEnsure := context.WithTimeout(context.Background(), ensureBudget)
	err := m.ens.Ensure(ensureCtx, modelID)
	cancelEnsure()
	if err != nil {
		return nil, errs.ModelNotReady(fmt.Sprintf("%s（ensure %s 失败: %v）", pluginID, modelID, err))
	}

	inferCtx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	res, ee := m.ens.BackendCall(inferCtx, backend, method, params, timeout)
	if ee != nil {
		return nil, ee
	}
	return res, nil
}
