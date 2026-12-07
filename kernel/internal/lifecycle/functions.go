package lifecycle

// functions.go：functions 注册表（§5.6.2 functions[].name = <pluginId>.<method>，
// §5.6 registry.call name 模式跨插件调用）。登记时聚合（rebuildFuncsLocked），
// 与 graph/models 同处热插拔重建路径（RegisterAll）。
//
// M4 E 段落地（此前 registry.call name 模式挂账 M4、内核 -32601；见
// docs/PROBLEMS.md E 段条目）。重名冲突策略（文档外扩展）：后登记的
// 覆盖先登记，并记 warn 审计（§5.6.2 未规定 name 唯一性；manifest 校验层
// 保证 name 含插件 id 前缀，不同插件间 name 天然不冲突，同插件内重复
// name 属 manifest 错误——覆盖 + 告警是确定性兜底）。

import (
	"encoding/json"
	"strings"

	"superware/kernel/internal/errs"
)

// fnEntry 是 functions 注册表条目（name → 目标插件 + 方法）。
type fnEntry struct {
	PluginID string
	Method   string
}

// rebuildFuncsLocked 从已登记插件聚合 functions 注册表（§5.6.2）。
// 调用方须已持 m.mu。name 不含插件 id 前缀的条目跳过并告警
// （格式非法由 validate 层把关，此处兜底）。
func (m *Manager) rebuildFuncsLocked() {
	next := make(map[string]fnEntry, len(m.plugins)*2)
	for _, p := range m.plugins {
		for _, f := range p.Manifest.Functions {
			name := strings.TrimSpace(f.Name)
			if name == "" {
				continue
			}
			prefix := p.ID + "."
			if !strings.HasPrefix(name, prefix) {
				m.log.WarnFields(map[string]any{"pluginId": p.ID, "fnName": name},
					"functions.name %q 缺插件 id 前缀 %q，跳过聚合（§5.6.2）", name, prefix)
				continue
			}
			if old, dup := next[name]; dup && (old.PluginID != p.ID || old.Method != f.Method) {
				m.log.WarnFields(map[string]any{"pluginId": p.ID, "fnName": name, "prev": old},
					"functions 重名 %q：%s/%s 覆盖 %s/%s", name, p.ID, f.Method, old.PluginID, old.Method)
			}
			next[name] = fnEntry{PluginID: p.ID, Method: f.Method}
		}
	}
	m.funcs = next
}

// CallFunc 跨插件调用（registry.call name 模式，§5.6）：解析 functions
// 注册表 → 复用 CallPlugin（lazy 插件经 ensureRunning 自动拉起，§7.3）。
// name 未登记 → 若前缀命中「声明 backend.kind=process」的已登记插件，
// 转 ensurer infer 隧道（M4 收口 D 方案，backend_call.go）；否则
// E_PLUGIN_MISSING（§5.6 registry.call 错误面）。
func (m *Manager) CallFunc(name string, params json.RawMessage,
	timeoutMs int64) (json.RawMessage, *errs.Error) {
	name = strings.TrimSpace(name)
	m.mu.Lock()
	fn, ok := m.funcs[name]
	m.mu.Unlock()
	if ok {
		return m.CallPlugin(fn.PluginID, fn.Method, params, timeoutMs)
	}
	if pluginID, method, isProc := m.splitProcessProvider(name); isProc {
		backend, declared := m.ProcessBackendOf(pluginID)
		if declared {
			return m.CallProcessBackend(pluginID, backend, method, params, timeoutMs)
		}
	}
	return nil, errs.PluginMissing(name)
}

// FuncRegistered 判断 function name 是否已登记（诊断/测试用）。
func (m *Manager) FuncRegistered(name string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.funcs[name]
	return ok
}
