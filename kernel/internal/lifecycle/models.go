// models.go：§9.5/§9.7 模型登记接线——providesModels 聚合视图、用户 pin、
// config.get/set 的 modelsRoot 键（set 触发重解析 + 迁移登记）。
package lifecycle

import (
	"fmt"
	"os"
	"path/filepath"

	"superware/kernel/internal/config"
	"superware/kernel/internal/errs"
	"superware/kernel/internal/models"
	"superware/kernel/internal/registry"
)

// rebuildModelsLocked 聚合全部已登记插件的 providesModels（§9.5 宿主登记）。
// 调用方须已持 m.mu。热插拔：RegisterAll 重建时一并刷新。
// 先从 registry.json 恢复用户 pin（§9.5 第一档持久化），再聚合重建。
func (m *Manager) rebuildModelsLocked() {
	m.models.SetPins(m.reg.Snapshot().ModelPins)
	var decls []models.Decl
	for _, p := range m.plugins {
		for _, pm := range p.Manifest.ProvidesModels {
			decls = append(decls, models.Decl{
				PluginID:    p.ID,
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
