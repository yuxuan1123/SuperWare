// plugin_versions.go：插件历史版本归档与回滚（M5 段 A，裁决 4）。
//
// 口径（用户拍板 2026-12-09）：
//   - 覆盖安装前把「当前已装版本」整目录归档到
//     state/plugin-versions/<id>/<version>/；
//   - 每插件最多保留 **2 个历史版本**（registry.Versions 新→旧），更旧的目录删除；
//   - **数据区不回滚**（state/plugins/<id>/ 一律保留，避免误删用户数据）；
//   - plugin.rollback 取「最近一个非当前版本」重装（等同目录安装，双 hash 沿用）。
package lifecycle

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"superware/kernel/internal/config"
	"superware/kernel/internal/errs"
	"superware/kernel/internal/registry"
)

// maxKeptVersions 是保留的历史版本数（裁决 4：最近 2 版）。
const maxKeptVersions = 2

// versionsDir 返回某插件的历史版本根目录。
func (m *Manager) versionsDir(id string) string {
	return filepath.Join(config.StateDir(m.root), "plugin-versions", id)
}

// archiveCurrentVersion 把当前已装目录归档为历史版本并写 registry.Versions。
// 口径（停点 2 裁决收口 2026-12-21）：
//   - 同版本重复覆盖安装 → 跳过（不重复归档、不入链、不更新 registry）；
//   - 源码态/无安装目录（rec.Path 不存在）→ 跳过（可接受，非 IO 错）；
//   - 归档 IO 失败（mkdir/copyTree/Mutate）→ 返回 errs.IO，由调用方中止安装，
//     不得吞掉导致历史静默丢失。
func (m *Manager) archiveCurrentVersion(id string) *errs.Error {
	snap := m.reg.Snapshot()
	rec, ok := snap.Plugins[id]
	if !ok || rec.State == "removed" {
		return nil
	}
	cur := rec.Version
	if cur == "" {
		return nil
	}
	// 同版本重复覆盖：不入链（裁决 1）。
	for _, v := range rec.Versions {
		if v.Version == cur {
			return nil
		}
	}
	if _, err := os.Stat(rec.Path); err != nil {
		// 源码态/无安装目录：无可归档内容（可跳过，不算 IO 失败）。
		return nil
	}
	dir := filepath.Join(m.versionsDir(id), cur)
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return errs.IO("创建历史版本目录失败: " + err.Error())
	}
	if _, err := os.Stat(dir); err != nil {
		if err := copyTree(rec.Path, dir); err != nil {
			return errs.IO("归档当前版本失败: " + err.Error())
		}
	}
	if err := m.reg.Mutate(func(data *registry.Data) error {
		r := data.Plugins[id]
		r.Versions = prependVersion(r.Versions, registry.VersionRec{
			Version:      cur,
			Path:         dir,
			ManifestHash: rec.ManifestHash,
			PackageHash:  rec.PackageHash,
			ArchivedAt:   time.Now(),
		})
		registry.AppendAudit(&r, "version-archived", "覆盖安装前归档当前版本 "+cur)
		data.Plugins[id] = r
		return nil
	}); err != nil {
		return errs.IO("registry 历史版本登记失败: " + err.Error())
	}
	m.pruneVersions(id)
	return nil
}

// prependVersion 去重后前置（新→旧），超出上限的尾部丢弃。
func prependVersion(list []registry.VersionRec, v registry.VersionRec) []registry.VersionRec {
	out := []registry.VersionRec{v}
	for _, it := range list {
		if it.Version == v.Version {
			continue
		}
		out = append(out, it)
	}
	if len(out) > maxKeptVersions {
		out = out[:maxKeptVersions]
	}
	return out
}

// pruneVersions 删除 registry 中不再保留的历史版本目录（尽力而为）。
func (m *Manager) pruneVersions(id string) {
	snap := m.reg.Snapshot()
	rec, ok := snap.Plugins[id]
	if !ok {
		return
	}
	keep := map[string]bool{}
	for _, v := range rec.Versions {
		keep[v.Version] = true
	}
	entries, err := os.ReadDir(m.versionsDir(id))
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() || keep[e.Name()] || e.Name() == rec.Version {
			continue
		}
		_ = os.RemoveAll(filepath.Join(m.versionsDir(id), e.Name()))
	}
}

// filterVersions 去掉与当前安装版本同号的历史条目（回滚后避免自我重复）。
func filterVersions(list []registry.VersionRec, current string) []registry.VersionRec {
	out := make([]registry.VersionRec, 0, len(list))
	for _, it := range list {
		if it.Version == current {
			continue
		}
		out = append(out, it)
	}
	return out
}

// compareSemver 比较语义版本（主.次.修订；预发布/构建后缀忽略，缺失段按 0）。
// 返回 -1 / 0 / 1；任一侧某段无法解析为数字时，整体退化为 a/b 原串字典序比较
// （与行为一致；仅用于异常版本号，正常 x.y.z 走数值比较）。
func compareSemver(a, b string) int {
	parse := func(v string) []string {
		v = filepath.Base(strings.TrimSpace(v))
		v = strings.TrimPrefix(v, "v")
		if i := strings.IndexAny(v, "-+"); i >= 0 {
			v = v[:i]
		}
		return strings.Split(v, ".")
	}
	pa, pb := parse(a), parse(b)
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		var x, y int
		var erx, ery error
		if i < len(pa) {
			x, erx = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, ery = strconv.Atoi(pb[i])
		}
		if erx != nil || ery != nil {
			if a < b {
				return -1
			}
			if a > b {
				return 1
			}
			return 0
		}
		if x < y {
			return -1
		}
		if x > y {
			return 1
		}
	}
	return 0
}

// rejectDowngrade（M6 C1）：普通 import 拒绝版本降级；同版本覆盖允许。
// 回滚经 importPlugin(..., allowDowngrade=true) 旁路。
func (m *Manager) rejectDowngrade(id, incoming string) *errs.Error {
	cur := ""
	m.mu.Lock()
	if p := m.plugins[id]; p != nil {
		cur = p.Manifest.Version
	}
	m.mu.Unlock()
	if cur == "" {
		if rec, ok := m.reg.Snapshot().Plugins[id]; ok && rec.State != "removed" {
			cur = rec.Version
		}
	}
	if cur != "" && compareSemver(incoming, cur) < 0 {
		return errs.InvalidParams(fmt.Sprintf(
			"插件 %s 版本降级被拒绝（当前 %s → 导入 %s；普通 plugin.import 不允许降级，回滚请用 plugin.rollback）",
			id, cur, incoming))
	}
	return nil
}

// RollbackPlugin 回滚到最近一个历史版本（裁决 4）。数据区不动；
// 回滚本身也会把「回滚前版本」归档，因此可再回滚回去（双向）。
func (m *Manager) RollbackPlugin(id string) (map[string]any, *errs.Error) {
	snap := m.reg.Snapshot()
	rec, ok := snap.Plugins[id]
	if !ok {
		return nil, errs.PluginMissing(id)
	}
	var target *registry.VersionRec
	for i := range rec.Versions {
		v := rec.Versions[i]
		if v.Version == rec.Version {
			continue
		}
		if st, err := os.Stat(filepath.Join(v.Path, "manifest.json")); err == nil && !st.IsDir() {
			target = &v
			break
		}
	}
	if target == nil {
		return nil, errs.InvalidParams("插件 " + id + " 无可用历史版本（至少需一次覆盖安装）")
	}
	// 回滚目标必然 < 当前版本 → 走 allowDowngrade 旁路（M6 C1）。
	res, e := m.importPlugin(target.Path, target.ManifestHash, "", true)
	if e != nil {
		return nil, e
	}
	m.log.Infof("插件 %s 已回滚到 %s", id, target.Version)
	res["version"] = target.Version
	res["rolledBack"] = true
	return res, nil
}
