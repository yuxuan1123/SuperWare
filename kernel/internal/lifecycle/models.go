// models.go：§9.5/§9.6/§9.7 模型治理接线——providesModels 聚合视图、
// 用户 pin、config.get/set 的 modelsRoot 键（set 触发重解析 + 迁移登记）、
// D 段能力信号量/acquire-release/switch-handover（§9.6）。
package lifecycle

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"superware/kernel/internal/config"
	"superware/kernel/internal/errs"
	"superware/kernel/internal/models"
	"superware/kernel/internal/registry"
	"superware/kernel/internal/resources"
	"superware/kernel/pkg/protocol"
)

// HostModelOpTimeout 宿主面模型操作（acquire/switch 排队、加载）超时预算。
// §7.3 的 request_timeout_ms 是插件调用方预算，宿主调用无该字段——文档外
// 扩展取固定 30s（与 §7.2 示例默认 request_timeout_ms=30000 对齐），
// PROBLEMS 已登记。ipc 层同源引用（禁止两处各写）。
const HostModelOpTimeout = 30 * time.Second

// rebuildModelsLocked 聚合全部已登记插件的 providesModels（§9.5 宿主登记）。
// 调用方须已持 m.mu。热插拔：RegisterAll 重建时一并刷新。
// 先从 registry.json 恢复用户 pin（§9.5 第一档持久化），再聚合重建；
// 同时注册模型资源到 ResourceMap（§9.1 kind:model；backend 级联随 M4 真
// 对接——D 段 mock 面注册空 backend，PROBLEMS 已登记）并按聚合的
// concurrency 声明重设能力信号量上限（§9.6）。
func (m *Manager) rebuildModelsLocked() {
	m.models.SetPins(m.reg.Snapshot().ModelPins)
	var decls []models.Decl
	for _, p := range m.plugins {
		for _, pm := range p.Manifest.ProvidesModels {
			decls = append(decls, models.Decl{
				PluginID:    p.ID,
				PluginDir:   p.Dir,
				ID:          pm.ID,
				Capability:  pm.Capability,
				Backend:     pm.Backend,
				Path:        pm.Path,
				Quant:       pm.Quant,
				Languages:   pm.Languages,
				MinVramGB:   pm.MinVramGB,
				ColdStartMs: pm.ColdStartMs,
				QualityTier: pm.QualityTier,
				Default:     pm.Default,
				Fallbacks:   pm.Fallbacks,
				Companion:   pm.Companion,
				DownloadURL: pm.DownloadURL,
				DownloadSHA: pm.DownloadSHA,
			})
		}
	}
	m.models.Rebuild(decls, m.modelStates())
	// ResourceMap 模型登记（幂等更新；backend 传空——级联 M4）。
	for _, d := range decls {
		if _, err := m.res.Register(d.ID, resources.KindModel, resources.StopPolicy{}, ""); err != nil {
			m.log.Warnf("models: 模型资源登记失败 %s: %v", d.ID, err)
		}
	}
	// 能力信号量上限：各提供者 concurrency 声明取 min（缺省 1，§9.6；
	// 多提供者口径 PROBLEMS 已登记）。
	limits := map[string]int{}
	for _, p := range m.plugins {
		for cap, n := range p.Manifest.Concurrency {
			if cur, ok := limits[cap]; !ok || n < cur {
				limits[cap] = n
			}
		}
	}
	m.caps.SetLimits(limits)
	m.rebuildProcBackendsLocked()
}

// 进程型 backend 身份视图见 procbackend.go（M4 收口 D 方案）。

// syncModelState 同步模型加载态：models Store 视图 + registry.json 资源段
// （§6.8 resources 段是最近态缓存，重启经 modelStates 恢复）。
func (m *Manager) syncModelState(id, state string) {
	m.models.SetState(id, state)
	if err := m.reg.Mutate(func(d *registry.Data) error {
		rec := d.Resources[id]
		rec.Kind = "model"
		rec.State = state
		d.Resources[id] = rec
		return nil
	}); err != nil {
		m.log.Warnf("models: 状态同步 %s=%s 持久化失败: %v", id, state, err)
	}
}

// AcquireModel 获取模型（§5.6 registry.models.acquire + gate.model_acquire
// 共用）：能力信号量排队（§9.6 超限排队，ctx 超时 E_TIMEOUT）→ ResourceMap
// Acquire（mock ensurer 就绪）→ 状态同步。返回就绪后的 state。
func (m *Manager) AcquireModel(ctx context.Context, modelID string) (string, *errs.Error) {
	info, ok := m.models.Lookup(modelID)
	if !ok {
		return "", errs.InvalidParams(fmt.Sprintf("模型不存在: %s", modelID))
	}
	if err := m.caps.Acquire(ctx, info.Capability); err != nil {
		if ee, isErr := err.(*errs.Error); isErr {
			return "", ee
		}
		return "", errs.IO(err.Error())
	}
	acquired := false
	defer func() {
		if !acquired {
			m.caps.Release(info.Capability)
		}
	}()
	if _, err := m.res.Acquire(ctx, modelID); err != nil {
		m.syncModelState(modelID, "failed")
		if ee, isErr := err.(*errs.Error); isErr {
			return "", ee
		}
		return "", errs.IO(fmt.Sprintf("模型加载失败 %s: %v", modelID, err))
	}
	acquired = true
	m.syncModelState(modelID, "ready")
	return "ready", nil
}

// ReleaseModel 释放模型（§5.6 registry.models.release + gate.model_release
// 共用）：ResourceMap Release（refCount 归零按 §9.3 策略卸载）→ 释放能力
// 信号量 → 状态同步（unload 后 unregistered）。
func (m *Manager) ReleaseModel(modelID string) {
	info, ok := m.models.Lookup(modelID)
	if !ok {
		m.log.Warnf("models: Release 未知模型 %s", modelID)
		return
	}
	m.res.Release(modelID)
	m.caps.Release(info.Capability)
	// 状态随资源实况回读（resident 保持 ready；onDemand 卸载回 unregistered）。
	if e, err := m.resEntry(modelID); err == nil {
		if st, ok := e.State().(resources.ModelState); ok {
			m.syncModelState(modelID, st.String())
		}
	}
}

// resEntry 取资源条目（ResourceMap 内部可见性辅助）。
func (m *Manager) resEntry(id string) (*resources.Entry, error) {
	for _, e := range m.res.Entries() {
		if e.ID == id {
			return e, nil
		}
	}
	return nil, fmt.Errorf("resources: 未知资源 %s", id)
}

// ModelState 回读模型当前加载态（registry.models.release 响应用）。
// 资源层为准；未登记资源回落 Store 视图状态。
func (m *Manager) ModelState(id string) string {
	if e, err := m.resEntry(id); err == nil {
		if st, ok := e.State().(resources.ModelState); ok {
			return st.String()
		}
	}
	if info, ok := m.models.Lookup(id); ok {
		return info.State
	}
	return "unregistered"
}

// SwitchResult 是 registry.models.switch 响应 handover 段（§5.6）。
type SwitchResult struct {
	Mode  string `json:"mode"`
	Phase string `json:"phase"`
}

// SwitchModel 换模型（§9.6 handover）：开窗前算显存账（OCT_VRAM_GB 未设或
// 超预算 → serial）；窗口 = max(10s, coldStartMs+5s) 硬上限 300s；窗口内
// 二次 switch → E_HANDOVER_BUSY；中间态经独立 phase 字段 + 事件广播表达
//（不动 Entry 状态枚举——拍板）。成功后 toModelId 成为运行时 default
//（Store.SetActive，高于 pin、不持久化——PROBLEMS 已登记）。
//
// 返回立即响应 {mode, phase:"preparing"}，推进经 models.handover.* 事件广播
//（§5.7）。serial 语义：先尽力卸载 from（§9.3 refCount>0 不卸载硬约束
// 保持，卸载失败仅 warn——文档外扩展，PROBLEMS 已登记）。
func (m *Manager) SwitchModel(capability, toModelID string) (SwitchResult, *errs.Error) {
	to, ok := m.models.Lookup(toModelID)
	if !ok || to.Capability != capability {
		return SwitchResult{}, errs.InvalidParams(fmt.Sprintf("模型 %s 不属于能力 %s", toModelID, capability))
	}
	from, ok := m.models.ResolveFor(capability)
	if !ok || from.ID == toModelID {
		// 无 from（目标即默认）：直接置 active，无需 handover 窗口。
		_ = m.models.SetActive(capability, toModelID)
		m.ensureLoaded(to)
		return SwitchResult{Mode: models.HandoverModeOverlap, Phase: "ready"}, nil
	}
	m.handoverMu.Lock()
	if m.handoverBusy {
		m.handoverMu.Unlock()
		return SwitchResult{}, errs.New(protocol.CodeEHandoverBusy, protocol.DiagEHandoverBusy,
			fmt.Sprintf("能力 %s 交接窗口内不可切换（§9.6）", capability))
	}
	m.handoverBusy = true
	m.handoverMu.Unlock()

	fromInfo, _ := m.models.Lookup(from.ID)
	need := models.VramNeed(fromInfo.MinVramGB, to.MinVramGB)
	budget, probed := models.ProbeBudget()
	if !probed {
		budget = -1 // OCT_VRAM_GB 未设 → serial（§9.6 显存未知不得猜测）
	}
	mode := models.HandoverMode(budget, need)
	window := models.HandoverWindow(to.ColdStartMs)
	m.log.Infof("models: switch %s %s→%s mode=%s window=%v（need=%dG budget=%d）",
		capability, from.ID, to.ID, mode, window, need, budget)

	emit := func(evType, phase string) {
		data, _ := json.Marshal(map[string]any{
			"capability": capability, "from": from.ID, "to": to.ID, "phase": phase,
		})
		if m.emit != nil {
			m.emit(protocol.EventParams{Source: "kernel", Type: evType, Data: data})
		}
	}
	emit("models.handover.started", "preparing")

	go func() {
		defer func() {
			m.handoverMu.Lock()
			m.handoverBusy = false
			m.handoverMu.Unlock()
		}()
		if mode == models.HandoverModeSerial {
			// 尽力卸载 from（refCount>0 时 Release 仅减计数不卸载，§9.3）。
			m.res.Release(from.ID)
			m.caps.Release(fromInfo.Capability)
			m.log.Infof("models: handover serial 卸载 from %s（refCount>0 时 §9.3 保持）", from.ID)
		}
		ctx, cancel := context.WithTimeout(context.Background(), window)
		defer cancel()
		if _, e := m.res.Acquire(ctx, to.ID); e != nil {
			m.syncModelState(to.ID, "failed")
			emit("models.handover.failed", "failed")
			m.log.Warnf("models: handover %s→%s 失败: %v", capability, to.ID, e)
			return
		}
		// switch 就绪一次不长期持有（resident 保持 ready，§9.3）。
		m.res.Release(to.ID)
		if err := m.models.SetActive(capability, to.ID); err != nil {
			emit("models.handover.failed", "failed")
			m.log.Warnf("models: handover SetActive 失败: %v", err)
			return
		}
		m.syncModelState(to.ID, "ready")
		emit("models.handover.ready", "ready")
		m.log.Infof("models: handover 完成 %s→%s（mode=%s）", from.ID, to.ID, mode)
	}()
	return SwitchResult{Mode: mode, Phase: "preparing"}, nil
}

// ensureLoaded 轻量就绪一次（ResolveFor 无 from 的直通路径；失败仅告警，
// 不阻断 active 切换——模型自身状态后续由 acquire 驱动）。
func (m *Manager) ensureLoaded(to models.Info) {
	ctx, cancel := context.WithTimeout(context.Background(), HostModelOpTimeout)
	defer cancel()
	if _, err := m.res.Acquire(ctx, to.ID); err != nil {
		m.log.Warnf("models: 直通加载 %s 失败: %v", to.ID, err)
		return
	}
	m.res.Release(to.ID)
	m.syncModelState(to.ID, "ready")
}

// CapabilitiesList 能力视图（§5.6 registry.capabilities.list）：
// name/default/fallbacks + limit（信号量上限，缺省 1）。
func (m *Manager) CapabilitiesList() []models.CapView {
	views := m.models.Capabilities()
	limits := m.caps.Limits()
	for i := range views {
		views[i].Limit = limits[views[i].Name]
		if views[i].Limit < 1 {
			views[i].Limit = 1
		}
	}
	return views
}

// modelStates 从 registry.json 资源段恢复模型加载态（§9.1 kind:model；
// 缺省 unregistered）。Registry 是最近态缓存（§2.2），重启即以此恢复。
func (m *Manager) modelStates() map[string]string {
	snap := m.reg.Snapshot()
	states := make(map[string]string, len(snap.Resources))
	for id, rec := range snap.Resources {
		if rec.Kind == "model" && rec.State != "" {
			states[id] = rec.State
		}
	}
	return states
}

// AttachProcessEnsurer 构造进程型 ensurer 并注入 resources.Manager
// （M4 B 段：替换 D 段 mock；须在 Run/任何 Acquire 前调用）。resolver
// 闭包延迟捕获 m.models/m.modelsRoot（Lookup 发生在 Ensure 时，此时
// RegisterAll 已重建模型视图）。
func (m *Manager) AttachProcessEnsurer() {
	ens := resources.NewProcessEnsurer(m.log, filepath.Join(m.root, "plugins"), m.buildModelResolver())
	m.res.SetEnsurer(ens)
	m.ens = ens
	m.log.Infof("models: 进程型 ensurer 已装配（plugins/ backend 就绪协议）")
}

// buildModelResolver 构造进程型 ensurer 的模型解析器：路径解析单一来源
// resolveModelPath（M4 D 段重构），再包 ModelRef。
func (m *Manager) buildModelResolver() resources.ModelResolver {
	return func(id string) (resources.ModelRef, *errs.Error) {
		p, perr := m.resolveModelPath(id)
		if perr != nil {
			return resources.ModelRef{}, perr
		}
		info, _ := m.models.Lookup(id)
		// 进程型 backend 由声明决定（backend.kind=process，M4 收口 D 方案）；
		// 未声明的外置 backend 交空 Backend 直通（级联未实现，§9.4）。
		backend := ""
		if m.isProcessBackend(info.Backend) {
			backend = strings.TrimSpace(info.Backend)
		}
		return resources.ModelRef{Backend: backend, Path: p, Quant: info.Quant}, nil
	}
}

// resolveModelPath 把模型 id 解析为模型文件绝对路径（§9.7 归属语义）。
// env: 白名单 = 用户设置 env.* 键 + 保留枚举（OCT_MODELS_ROOT），M4 B 段
// 拍板；系统保留变量黑名单 → E_PERMISSION_DENIED，未配置 → E_TOOL_
// UNAVAILABLE。ensurer 模型解析与 gate.model_acquire 的 path 响应
// （M4 D 段文档外扩展，PROBLEMS 登记）共用本方法，禁止两处各自实现。
func (m *Manager) resolveModelPath(id string) (string, *errs.Error) {
	info, ok := m.models.Lookup(id)
	if !ok {
		return "", errs.ModelNotReady(id)
	}
	us, err := config.LoadUserSettings(m.root)
	if err != nil {
		us = map[string]any{}
	}
	env := func(key string) (string, bool) {
		v, ok := us["env."+key]
		s, isStr := v.(string)
		if !ok || !isStr || s == "" {
			return "", false
		}
		return s, true
	}
	p, perr := models.ResolveModelPath(m.modelsRoot, info.PluginDir, info.Path, env)
	if perr != nil {
		if ref, isRef := perr.(*models.EnvRefError); isRef {
			if ref.Denied {
				return "", errs.New(protocol.CodeEPermissionDenied, protocol.DiagEPermissionDenied,
					fmt.Sprintf("模型 %s 路径引用系统保留变量 env:%s（越权，M4 B 段白名单）", id, ref.Key))
			}
			return "", errs.New(protocol.CodeEToolUnavailable, protocol.DiagEToolUnavailable,
				fmt.Sprintf("模型 %s 引用未授权 env 变量 %s（请在用户设置配置 env.%s）", id, ref.Key, ref.Key))
		}
		return "", errs.IO(fmt.Sprintf("模型 %s 路径解析失败: %v", id, perr))
	}
	return p, nil
}

// resolveModelsRoot 按 §9.7 四级序解析当前生效 models-root。
func (m *Manager) resolveModelsRoot() models.Root {
	settings := ""
	if us, err := config.LoadUserSettings(m.root); err == nil {
		if s, ok := us["modelsRoot"].(string); ok {
			settings = s
		}
	}
	mp, err := models.LoadMap(filepath.Join(m.root, "state"))
	if err != nil {
		m.log.Warnf("models: 读迁移登记失败，降级忽略: %v", err)
		mp = nil
	}
	return models.Resolve(m.root, settings, os.Getenv("OCT_MODELS_ROOT"), mp)
}

// ModelsList 返回全量模型条目（§5.6 registry.models.list）。
func (m *Manager) ModelsList() []models.Entry {
	return m.models.List()
}

// PinModel 设用户 pin（§9.5 第一档）并持久化到 registry.json（§6.8 唯一写入方）。
func (m *Manager) PinModel(capability, modelID string) *errs.Error {
	if err := m.models.Pin(capability, modelID); err != nil {
		return errs.InvalidParams(err.Error())
	}
	pins := m.models.Pins()
	if err := m.reg.Mutate(func(d *registry.Data) error {
		d.ModelPins = pins
		return nil
	}); err != nil {
		m.log.Warnf("models: pin 持久化失败: %v", err)
		return errs.IO(fmt.Sprintf("pin 持久化失败: %v", err))
	}
	m.log.Infof("模型 pin：%s → %s（§9.5 第一档）", capability, modelID)
	return nil
}

// GetConfig 读 config 键（§5.6 config.get；C 段范围 = modelsRoot）。
func (m *Manager) GetConfig(key string) (any, *errs.Error) {
	switch key {
	case "modelsRoot":
		us, err := config.LoadUserSettings(m.root)
		if err != nil {
			return nil, errs.IO(fmt.Sprintf("读 user-settings 失败: %v", err))
		}
		return us["modelsRoot"], nil // 未设 → nil（result.value 允许 null）
	default:
		return nil, errs.InvalidParams(fmt.Sprintf("未知 config 键: %s（M3 仅 modelsRoot）", key))
	}
}

// SetConfig 写 config 键（§5.6 config.set；C 段范围 = modelsRoot）。
// modelsRoot：持久化 → 迁移登记（§9.7）→ 重解析 → 重聚合模型视图。
func (m *Manager) SetConfig(key string, value any) *errs.Error {
	switch key {
	case "modelsRoot":
		s, ok := value.(string)
		if !ok {
			return errs.InvalidParams("config.set modelsRoot 的值须为字符串")
		}
		// 迁移登记：取旧生效 root（写盘前，旧设置仍生效）→ 写盘 → 新 root
		// （§9.7：旧有真实来源且路径不同才记流水）。
		old := m.resolveModelsRoot()
		us, err := config.LoadUserSettings(m.root)
		if err != nil {
			return errs.IO(fmt.Sprintf("读 user-settings 失败: %v", err))
		}
		us["modelsRoot"] = s
		if err := config.SaveUserSettings(m.root, us); err != nil {
			return errs.IO(fmt.Sprintf("写 user-settings 失败: %v", err))
		}
		newRoot := models.Resolve(m.root, s, os.Getenv("OCT_MODELS_ROOT"), nil)
		if old.Source != models.SourceDefault && old.Dir != newRoot.Dir {
			if _, err := models.RegisterMigration(filepath.Join(m.root, "state"), old.Dir, newRoot.Dir); err != nil {
				m.log.Warnf("models: 迁移登记失败: %v", err)
			}
		}
		m.modelsRoot = newRoot
		m.log.Infof("models-root 重解析：%s（source=%s）", newRoot.Dir, newRoot.Source)
		m.mu.Lock()
		m.rebuildModelsLocked()
		m.mu.Unlock()
		return nil
	default:
		return errs.InvalidParams(fmt.Sprintf("未知 config 键: %s（M3 仅 modelsRoot）", key))
	}
}
