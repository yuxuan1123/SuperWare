package lifecycle

// stats.go：kernel.stats 聚合（从 manager.go/plugin.go 拆出，M3 A 段）。

import (
	"strings"
	"time"

	"superware/kernel/internal/registry"
)

// KernelStats 是 kernel.stats 响应体（§5.6 表）。
type KernelStats struct {
	Plugins    int   `json:"plugins"`
	Running    int   `json:"running"`
	Crashes24h int   `json:"crashes24h"`
	MemBytes   int64 `json:"memBytes"`
}

// Stats 汇总 kernel.stats（§5.6，M1 G 段）。
// 口径（文档外扩展，自设计）：plugins = 登记插件数；running = fsm
// StateRunning 数（starting/idle 不计——idle 进程已停止）；crashes24h =
// registry 审计 24h 窗口内终止类条目（crashed 或 E_* 前缀）计数；
// memBytes = running 插件 Job 峰值内存聚合（Unix 备用路径恒 0）。
func (m *Manager) Stats() KernelStats {
	now := time.Now()
	st := KernelStats{}
	m.mu.Lock()
	st.Plugins = len(m.plugins)
	for _, p := range m.plugins {
		if p.fsm.Snapshot().State != StateRunning {
			continue
		}
		st.Running++
		st.MemBytes += p.MemBytes()
	}
	m.mu.Unlock()
	_ = m.reg.Mutate(func(d *registry.Data) error {
		for _, rec := range d.Plugins {
			for _, a := range rec.Audit {
				if !within24h(now, a.Ts) {
					continue
				}
				if a.Evt == "crashed" || strings.HasPrefix(a.Evt, "E_") {
					st.Crashes24h++
				}
			}
		}
		return nil
	})
	return st
}

// within24h 判断 ts 落在 now 前 24h 窗口内（§5.6 crashes24h 窗口语义）。
func within24h(now, ts time.Time) bool {
	d := now.Sub(ts)
	return d >= 0 && d < 24*time.Hour
}

// MemBytes 返回插件进程树峰值内存（§5.6 kernel.stats.memBytes 数据源；
// Job 未建/查询失败时 0——Unix 备用路径无 Job 内存语义，文档外扩展）。
func (p *Plugin) MemBytes() int64 {
	p.mu.Lock()
	job := p.job
	p.mu.Unlock()
	if job == nil {
		return 0
	}
	n, err := job.QueryMemory()
	if err != nil {
		p.mgr.log.WarnFields(map[string]any{"pluginId": p.ID},
			"查询插件 %s Job 内存失败: %v", p.ID, err)
		return 0
	}
	return n
}
