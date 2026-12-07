package lifecycle

// procbackend.go：进程型 backend 身份声明视图（M4 收口 D 方案，文档外扩展）。
//
// 后端身份由 manifest 的 backend.kind 声明决定（§9.4/§9.7 归属语义），
// 禁止按「plugins/ 目录有脚本」探测。视图在 rebuildModelsLocked 时重建，
// 读者（resolver / registry.call 隧道）无锁原子读——resolver 在 Ensure 深栈
// 被调用，走 m.mu 会重入死锁。
//
// 从 models.go 拆出（§12.1 每文件 <500 行）。

import "strings"

// procBackendView 是进程型 backend 身份声明快照：
// byPlugin 插件 id → backend 名（取 providesModels[].backend，default 优先）；
// names 被声明为 process 的 backend 名集合（resolver 侧按 backend 名反查——
// models.Info 不含插件 id）。
type procBackendView struct {
	byPlugin map[string]string
	names    map[string]bool
}

// rebuildProcBackendsLocked 从 manifest 的 backend.kind 声明重建进程型
// backend 视图（调用方须已持 m.mu；与模型视图同路径聚合，热插拔即时反映）。
func (m *Manager) rebuildProcBackendsLocked() {
	v := procBackendView{byPlugin: map[string]string{}, names: map[string]bool{}}
	for _, p := range m.plugins {
		if strings.ToLower(strings.TrimSpace(p.Manifest.Backend.Kind)) != "process" {
			continue
		}
		backend := ""
		for _, pm := range p.Manifest.ProvidesModels {
			b := strings.TrimSpace(pm.Backend)
			if b == "" {
				continue
			}
			if pm.Default {
				backend = b
				break
			}
			if backend == "" {
				backend = b
			}
		}
		if backend == "" {
			continue
		}
		v.byPlugin[p.ID] = backend
		v.names[backend] = true
	}
	m.procBackends.Store(v)
}

// procBackendView 读当前快照（原子读；缺省返回空视图——未装配/单测场景）。
func (m *Manager) procBackendView() procBackendView {
	if v, ok := m.procBackends.Load().(procBackendView); ok {
		return v
	}
	return procBackendView{byPlugin: map[string]string{}, names: map[string]bool{}}
}

// ProcessBackendOf 返回插件声明为 process 的 backend 名（registry.call
// 隧道判定：provider 声明为进程型 backend → 走 ensurer infer 隧道）。
func (m *Manager) ProcessBackendOf(pluginID string) (string, bool) {
	b, ok := m.procBackendView().byPlugin[pluginID]
	return b, ok
}

// isProcessBackend 判断 backend 名是否被某已登记插件声明为 process
// （resolver 用：Info.Backend 命中声明集合才交给进程型 ensurer）。
func (m *Manager) isProcessBackend(name string) bool {
	return m.procBackendView().names[strings.TrimSpace(name)]
}
