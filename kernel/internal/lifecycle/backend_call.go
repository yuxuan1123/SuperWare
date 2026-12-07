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

// CallProcessBackend 经 ensurer infer 隧道调用进程型 backend（错误语义见
// 文件头）。timeoutMs<=0 时取插件 manifest 的 request_timeout_ms。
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
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	// 未 ensure 自动 ensure（进程型 ensurer 内 acquire 帧幂等）。
	if err := m.ens.Ensure(ctx, modelID); err != nil {
		return nil, errs.ModelNotReady(fmt.Sprintf("%s（ensure %s 失败: %v）", pluginID, modelID, err))
	}
	res, ee := m.ens.BackendCall(ctx, backend, method, params, timeout)
	if ee != nil {
		return nil, ee
	}
	return res, nil
}
