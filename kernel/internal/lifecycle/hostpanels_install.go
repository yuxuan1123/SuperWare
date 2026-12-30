// hostpanels_install.go：E′ 面板七方法 handler 之二（PLAN-M4 §7）。
//
// 本文件：ImportPlugin / RemovePlugin / removeRegisteredLocked /
// RegistryList / CommandList / HotkeysGet / HotkeysSet / readHotkeys /
// UIGetSettings / UISetSettings。详情/契约/设置与通用帮助见 hostpanels.go。
// （§12.1 每文件 <500 行：G 段 568 行拆分回落，uicheck 零豁免。）
package lifecycle

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"superware/kernel/internal/config"
	"superware/kernel/internal/errs"
	"superware/kernel/internal/registry"
	"superware/kernel/internal/validate"
)

// pluginIDRe 插件 id 形态（§7.2；与 manifest.schema.json id.pattern 同口径）。
var pluginIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

// ---- plugin.import / plugin.remove ----

// ImportPlugin 安装插件（M5 段 A：支持 .octx 分发包与插件目录两种来源）：
// 解包（.octx）/ 直读目录 → 双 hash 校验（裁决 3：整包 + manifest）→ 加载期校验
// → 归档当前版本（裁决 4）→ 拷贝 state/plugins-installed/<id>/ → 登记
// （gate 声明 + graph/models/functions 重建）→ registry 落盘 + 审计。
// 同 id 已登记 → 覆盖安装（先按卸载语义移除旧登记，数据默认保留）。
func (m *Manager) ImportPlugin(path, contentSha256, packageSha256 string) (map[string]any, *errs.Error) {
	return m.importPlugin(path, contentSha256, packageSha256, false)
}

// importPlugin 是 ImportPlugin 本体：allowDowngrade=false（普通 import）拒绝
// 版本降级（M6 C1：§4.5 版本策略）；仅 plugin.rollback 以 allowDowngrade=true
// 旁路。其余校验/归档/登记语义不变。
func (m *Manager) importPlugin(path, contentSha256, packageSha256 string, allowDowngrade bool) (map[string]any, *errs.Error) {
	srcDir := filepath.Clean(path)
	cleanup := func() {}
	var pkgHash string
	if IsOctxPath(srcDir) {
		tmp := filepath.Join(config.StateDir(m.root), "tmp", "octx-"+strconv.FormatInt(time.Now().UnixNano(), 36))
		info, err := UnpackOctx(srcDir, tmp)
		if err != nil {
			_ = os.RemoveAll(tmp)
			return nil, errs.InvalidParams("octx 解包失败: " + err.Error())
		}
		if packageSha256 != "" && !strings.EqualFold(packageSha256, info.PackageSHA256) {
			_ = os.RemoveAll(tmp)
			return nil, errs.InstallHashMismatch("packageSha256 与 .octx 整包实际哈希不一致")
		}
		pkgHash = info.PackageSHA256
		srcDir = tmp
		cleanup = func() { _ = os.RemoveAll(tmp) }
	}
	defer cleanup()
	mfPath := filepath.Join(srcDir, "manifest.json")
	raw, err := os.ReadFile(mfPath)
	if err != nil {
		return nil, errs.IO("插件目录 manifest.json 不可读: " + err.Error())
	}
	sum := sha256.Sum256(raw)
	if hex.EncodeToString(sum[:]) != contentSha256 {
		return nil, errs.InstallHashMismatch("contentSha256 与 manifest.json 实际哈希不一致")
	}
	res := validate.ValidateBatch([]string{srcDir}, validate.ModeLoad)
	if r := res[srcDir]; r.HasError() {
		return nil, errs.InvalidParams("插件校验失败（§7.4 加载期 MUST）: " + joinIssues(r.Errors()))
	}
	mf, err := LoadManifest(srcDir)
	if err != nil {
		return nil, errs.InvalidParams("manifest 解析失败: " + err.Error())
	}
	// id 合法性（§7.2 全局唯一 + 形态约束；manifest.schema.json pattern
	// 同口径，此处防御性复核，M4 G 段裁决 #1）。
	if !pluginIDRe.MatchString(mf.ID) {
		return nil, errs.InvalidParams("manifest.id 非法（§7.2：^[a-z0-9][a-z0-9._-]*$）: " + mf.ID)
	}
	// M6 C1：普通 import 拒绝版本降级；rollback 走 allowDowngrade 旁路。
	if !allowDowngrade {
		if e := m.rejectDowngrade(mf.ID, mf.Version); e != nil {
			return nil, e
		}
	}
	// 覆盖安装：先归档当前版本（裁决 4，数据区不动），归档 IO 失败则中止安装
	// （不得静默丢历史）；再移除旧登记。
	m.mu.Lock()
	existing := m.plugins[mf.ID] != nil
	m.mu.Unlock()
	if existing {
		if e := m.archiveCurrentVersion(mf.ID); e != nil {
			return nil, e
		}
		if e := m.removeRegisteredLocked(mf.ID, false); e != nil {
			return nil, e
		}
	}
	destDir := filepath.Join(m.installedPluginsDir(), mf.ID)
	// 先落 state/tmp 暂存再 rename（停点 2 裁决 3）：拷贝半途失败清理残留，
	// 不破坏已装目录（rename 为原子替换前的清理）。
	stage := filepath.Join(config.StateDir(m.root), "tmp", "install-"+strconv.FormatInt(time.Now().UnixNano(), 36))
	if err := copyTree(srcDir, stage); err != nil {
		_ = os.RemoveAll(stage)
		return nil, errs.IO("插件暂存拷贝失败: " + err.Error())
	}
	if err := os.MkdirAll(filepath.Dir(destDir), 0o755); err != nil {
		_ = os.RemoveAll(stage)
		return nil, errs.IO("创建安装目录失败: " + err.Error())
	}
	if err := removeAllRetry(destDir, 2*time.Second); err != nil {
		_ = os.RemoveAll(stage)
		return nil, errs.IO("清理旧安装目录失败: " + err.Error())
	}
	if err := os.Rename(stage, destDir); err != nil {
		_ = os.RemoveAll(stage)
		return nil, errs.IO("安装目录落地失败: " + err.Error())
	}
	p := NewPlugin(*mf, destDir, m)
	m.mu.Lock()
	m.plugins[mf.ID] = p
	m.gate.SetDeclared(mf.ID, mf.Permissions)
	m.rebuildGraphLocked()
	m.rebuildModelsLocked()
	m.rebuildFuncsLocked()
	m.mu.Unlock()
	if err := m.reg.Mutate(func(data *registry.Data) error {
		rec := data.Plugins[mf.ID]
		rec.Version = mf.Version
		rec.Path = destDir
		rec.DepsState = "ready"
		rec.State = "installed" // 重装复位 installed（M4 G 段裁决 #2）
		rec.InstalledAt = time.Now()
		if mf.HasCodeDeps() {
			rec.DepsState = "missing"
		}
		rec.ManifestHash = hex.EncodeToString(sum[:])
		// 每次安装都重写 packageHash：.octx 来源取新整包 hash，目录/归档来源置空
		// （停点 2 裁决：回滚后 packageHash 仍为旧版本整包 hash 属陈旧数据）。
		rec.PackageHash = pkgHash
		// 回滚/覆盖后：历史版本里去掉与当前版本同号的条目（裁决 4）。
		rec.Versions = filterVersions(rec.Versions, mf.Version)
		registry.AppendAudit(&rec, "imported", "plugin.import 安装登记（§5.6）")
		data.Plugins[mf.ID] = rec
		return nil
	}); err != nil {
		return nil, errs.IO("registry 登记失败: " + err.Error())
	}
	m.pruneVersions(mf.ID)
	m.log.Infof("插件 %s 已安装登记（path=%s, version=%s）", mf.ID, destDir, mf.Version)
	return map[string]any{"pluginId": mf.ID, "state": p.State().String(), "version": mf.Version}, nil
}

// RemovePlugin 卸载插件（§5.6 plugin.remove）：停止 → 注销（gate 收回声明 +
// 图/模型/函数重建）→ 删除安装目录 → registry 条目置 removed + 审计。
// deleteData=false（默认）保留 state/plugins/<id>/（§4.3 卸载默认保留数据）。
func (m *Manager) RemovePlugin(id string, deleteData bool) (map[string]any, *errs.Error) {
	m.mu.Lock()
	p := m.plugins[id]
	m.mu.Unlock()
	if p == nil {
		// 仅 registry 有登记（运行未加载）：只落 registry 移除审计。
		snap := m.reg.Snapshot()
		if _, ok := snap.Plugins[id]; !ok {
			return nil, errs.PluginMissing(id)
		}
		if err := m.reg.Mutate(func(data *registry.Data) error {
			rec := data.Plugins[id]
			registry.AppendAudit(&rec, "removed", "plugin.remove 卸载登记（§5.6）")
			rec.State = "removed"
			data.Plugins[id] = rec
			return nil
		}); err != nil {
			return nil, errs.IO("registry 卸载登记失败: " + err.Error())
		}
		return map[string]any{"removed": true}, nil
	}
	if e := m.removeRegisteredLocked(id, deleteData); e != nil {
		return nil, e
	}
	return map[string]any{"removed": true}, nil
}

// removeRegisteredLocked 卸载已登记插件（调用方决定是否持锁无关——本函数
// 自行加锁，不在持锁上下文内调用）。
func (m *Manager) removeRegisteredLocked(id string, deleteData bool) *errs.Error {
	m.mu.Lock()
	p := m.plugins[id]
	if p == nil {
		m.mu.Unlock()
		return errs.PluginMissing(id)
	}
	m.mu.Unlock()
	// 停止运行态（状态机保证幂等：非运行态直接过渡）。
	stopSent := m.Stop(id) == nil
	if !stopSent {
		m.log.Warnf("卸载前停止 %s 未投递 EvStop（当前态 %s，继续卸载）", id, p.State())
	}
	// M5 段 A 修复：Stop 仅投递 EvStop，进程退出异步（draining → EvExit/EvDrainTimeout
	// → stopped）。删安装目录前必须等进程真正退出并释放 exe 句柄——否则 Windows 上
	// 覆盖安装/回滚/卸载运行中的插件会 unlinkat … Access is denied（-32010）。
	m.waitPluginStopped(p, stopSent, 5*time.Second)
	m.mu.Lock()
	delete(m.plugins, id)
	m.gate.SetDeclared(id, nil) // §13.2 声明移除自动收回授权
	m.rebuildGraphLocked()
	m.rebuildModelsLocked()
	m.rebuildFuncsLocked()
	m.mu.Unlock()
	// 删除安装目录（源码插件 plugins/<id>/ 不删仓库目录，仅删登记）。
	instDir := filepath.Join(m.installedPluginsDir(), id)
	if err := removeAllRetry(instDir, 2*time.Second); err != nil {
		return errs.IO("安装目录删除失败: " + err.Error())
	}
	if deleteData {
		// §4.3 deleteData=true：连数据区一起删。
		if err := os.RemoveAll(filepath.Join(config.StateDir(m.root), "plugins", id)); err != nil {
			return errs.IO("插件数据区删除失败: " + err.Error())
		}
	}
	if err := m.reg.Mutate(func(data *registry.Data) error {
		rec := data.Plugins[id]
		registry.AppendAudit(&rec, "removed", "plugin.remove 卸载登记（§5.6）")
		rec.State = "removed"
		data.Plugins[id] = rec
		return nil
	}); err != nil {
		return errs.IO("registry 卸载登记失败: " + err.Error())
	}
	m.log.Infof("插件 %s 已卸载（deleteData=%v）", id, deleteData)
	return nil
}

// ---- registry.list / command.list ----

// RegistryList 返回 registry.json 快照行（§5.6 registry.list：
// [{id,name,version,path,...}]，按 id 稳定排序）。
func (m *Manager) RegistryList() []map[string]any {
	snap := m.reg.Snapshot()
	m.mu.Lock()
	names := map[string]string{}
	for id, p := range m.plugins {
		names[id] = p.Manifest.Name
	}
	m.mu.Unlock()
	out := make([]map[string]any, 0, len(snap.Plugins))
	for id, rec := range snap.Plugins {
		name := names[id]
		if name == "" {
			name = id
		}
		row := map[string]any{
			"id":           id,
			"name":         name,
			"version":      rec.Version,
			"path":         rec.Path,
			"state":        rec.State,
			"depsState":    rec.DepsState,
			"manifestHash": rec.ManifestHash,
			"audit":        rec.Audit,
		}
		if !rec.InstalledAt.IsZero() {
			row["installedAt"] = rec.InstalledAt
		}
		if rec.PackageHash != "" {
			row["packageHash"] = rec.PackageHash
		}
		if len(rec.Versions) > 0 {
			row["versions"] = rec.Versions
		}
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool { return out[i]["id"].(string) < out[j]["id"].(string) })
	return out
}

// CommandList 聚合全部插件 manifest.commands（§5.6 command.list /
// §12.5 命令面板数据源），按 pluginId+name 稳定排序。
func (m *Manager) CommandList() []map[string]any {
	m.mu.Lock()
	ids := make([]string, 0, len(m.plugins))
	for id := range m.plugins {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := []map[string]any{}
	for _, id := range ids {
		p := m.plugins[id]
		for _, c := range p.Manifest.Commands {
			if c.Method == "" {
				continue
			}
			out = append(out, map[string]any{
				"pluginId": id,
				"name":     c.Name,
				"desc":     c.Desc,
				"method":   c.Method,
				"params":   c.Params,
			})
		}
	}
	m.mu.Unlock()
	return out
}

// ---- hotkeys.get / set ----

// hotkeysFile state/hotkeys.json（§12.5：用户覆盖经内核 RPC，宿主不直写）。
func (m *Manager) hotkeysFile() string {
	return filepath.Join(config.StateDir(m.root), "hotkeys.json")
}

type hotkeysData struct {
	SchemaVersion int               `json:"schemaVersion"`
	Overrides     map[string]string `json:"overrides"`
}

// HotkeysGet 返回热键覆盖表（key = pluginId::hotkeyId）。
func (m *Manager) HotkeysGet() (map[string]string, *errs.Error) {
	d, e := m.readHotkeys()
	if e != nil {
		return nil, e
	}
	out := map[string]string{}
	for k, v := range d.Overrides {
		out[k] = v
	}
	return out, nil
}

// HotkeysSet 用户覆盖（§12.5）：combo 空 → 清除覆盖（回 manifest 默认）；
// 非空 → 归一化（§12.5 单源，M4 G 段裁决 #4）→ 与其余条目（其他覆盖 +
// manifest 声明）冲突检测 → E_HOTKEY_CONFLICT。
func (m *Manager) HotkeysSet(pluginID, hotkeyID, combo string) (map[string]any, *errs.Error) {
	m.mu.Lock()
	p := m.plugins[pluginID]
	m.mu.Unlock()
	if p == nil {
		return nil, errs.PluginMissing(pluginID)
	}
	d, e := m.readHotkeys()
	if e != nil {
		return nil, e
	}
	key := pluginID + "::" + hotkeyID
	if combo == "" {
		delete(d.Overrides, key)
	} else {
		norm, ok := normalizeCombo(combo)
		if !ok {
			return nil, errs.InvalidParams("combo 非法（§12.5 归一化规则）: " + combo)
		}
		// 冲突检测：同条目重设不算冲突；跨条目同 combo（归一化后）冲突。
		for k, v := range d.Overrides {
			if k != key && v == norm {
				return nil, errs.HotkeyConflict(fmt.Sprintf("combo %q 已被 %s 占用", norm, k))
			}
		}
		for _, hk := range p.Manifest.Hotkeys {
			other := pluginID + "::" + hk.ID
			decl, okDecl := normalizeCombo(hk.Combo)
			if other != key && okDecl && decl == norm {
				return nil, errs.HotkeyConflict(fmt.Sprintf("combo %q 与 %s 声明默认值冲突", norm, other))
			}
		}
		d.Overrides[key] = norm
	}
	if err := writeJSONAtomic(m.hotkeysFile(), d); err != nil {
		return nil, errs.IO("hotkeys.json 写入失败: " + err.Error())
	}
	return map[string]any{"ok": true}, nil
}

// readHotkeys 读取覆盖表（不存在 → 空表）。
func (m *Manager) readHotkeys() (*hotkeysData, *errs.Error) {
	d := &hotkeysData{SchemaVersion: 1, Overrides: map[string]string{}}
	raw, err := os.ReadFile(m.hotkeysFile())
	if err != nil {
		if os.IsNotExist(err) {
			return d, nil
		}
		return nil, errs.IO("hotkeys.json 读取失败: " + err.Error())
	}
	if err := json.Unmarshal(raw, d); err != nil {
		return nil, errs.IO("hotkeys.json 解析失败: " + err.Error())
	}
	if d.Overrides == nil {
		d.Overrides = map[string]string{}
	}
	return d, nil
}

// ---- ui.getSettings / setSettings ----

// UIGetSettings 返回 UI 偏好（§5.6：{sidebarOrder,defaultPlugin}，持久化于
// config/user-settings.json 的 ui 键——§4 目录树唯一人工可写配置）。
func (m *Manager) UIGetSettings() (map[string]any, *errs.Error) {
	all, err := config.LoadUserSettings(m.root)
	if err != nil {
		return nil, errs.IO("user-settings.json 读取失败: " + err.Error())
	}
	ui, _ := all["ui"].(map[string]any)
	out := map[string]any{"sidebarOrder": []string{}, "defaultPlugin": ""}
	if ui != nil {
		if v, ok := ui["sidebarOrder"].([]any); ok {
			out["sidebarOrder"] = v
		}
		if v, ok := ui["defaultPlugin"].(string); ok {
			out["defaultPlugin"] = v
		}
	}
	return out, nil
}

// UISetSettings 合并写 UI 偏好（只接受 schema 声明的两键）。
func (m *Manager) UISetSettings(sidebarOrder []string, defaultPlugin string) *errs.Error {
	all, err := config.LoadUserSettings(m.root)
	if err != nil {
		return errs.IO("user-settings.json 读取失败: " + err.Error())
	}
	if all == nil {
		all = map[string]any{}
	}
	ui, _ := all["ui"].(map[string]any)
	if ui == nil {
		ui = map[string]any{}
	}
	if sidebarOrder != nil {
		ui["sidebarOrder"] = sidebarOrder
	}
	if defaultPlugin != "" || ui["defaultPlugin"] != nil {
		ui["defaultPlugin"] = defaultPlugin
	}
	all["ui"] = ui
	if err := config.SaveUserSettings(m.root, all); err != nil {
		return errs.IO("user-settings.json 写入失败: " + err.Error())
	}
	return nil
}

// waitPluginStopped 等待插件进程退出到终态（stopped/registered/idle）。
// stopSent=true 表示调用方已投递 EvStop（running 态）；starting 态在 §6.2 表内无
// EvStop 转移行，故握手完成进入 running 后由本函数补投一次（只投一次，避免重复
// EvStop 在 draining 态触发非法转移计数）。超时兜底 kill 进程树再等 ≤1s 收尾。
func (m *Manager) waitPluginStopped(p *Plugin, stopSent bool, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for {
		switch p.State() {
		case StateStopped, StateRegistered, StateIdle:
			return
		case StateRunning:
			if !stopSent {
				p.fsm.Send(EvStop, EventArg{})
				stopSent = true
			}
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	p.kill()
	deadline = time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if st := p.State(); st == StateStopped || st == StateRegistered || st == StateIdle {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	m.log.Warnf("等待插件 %s 退出超时（态 %s），继续删除安装目录", p.ID, p.State())
}

// removeAllRetry 删除目录，对 Windows 句柄延迟释放（进程刚退出时 Access is denied）
// 做短暂重试；超时后返回最后一次错误。
func removeAllRetry(dir string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		err := os.RemoveAll(dir)
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return err
		}
		time.Sleep(50 * time.Millisecond)
	}
}
