// perms_panels.go：§5.6 / §13.2 权限面板四方法 handler（M5 段 F 落地）。
//
// schema/rpc.schema.json 与 docs/REFERENCE.md 自 M2 起已声明
// perms.list / perms.authorize / perms.revoke / perms.audit，但 IPC 路由
// 一直缺 handler（-32601）。段 F napi_rs_tool 判据要求「越权调用被拒且留
// 审计」需可观测审计，本文件按既有声明接线（非文档外扩展）：
//   - list：全部已登记插件的 declared/granted（permsRow）；
//   - authorize/revoke：仅已声明位可授权（§13.2 声明-授权分离），持久化；
//   - audit：perms.Gate 内存审计（每插件最近 20 条，§13.2）。
package lifecycle

import (
	"sort"

	"superware/kernel/internal/errs"
	"superware/kernel/internal/perms"
	"superware/kernel/pkg/protocol"
)

// PermsList 返回全部已登记插件的权限声明/授权行（§5.6 perms.list）。
func (m *Manager) PermsList() []map[string]any {
	m.mu.Lock()
	ids := make([]string, 0, len(m.plugins))
	for id := range m.plugins {
		ids = append(ids, id)
	}
	m.mu.Unlock()
	sort.Strings(ids)
	out := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		declared := m.gate.Declared(id)
		granted := m.gate.Granted(id)
		if declared == nil {
			declared = []string{}
		}
		if granted == nil {
			granted = []string{}
		}
		out = append(out, map[string]any{
			"pluginId": id,
			"declared": declared,
			"granted":  granted,
		})
	}
	return out
}

// PermsAudit 返回插件权限审计（§13.2，最多 20 条）。
func (m *Manager) PermsAudit(id string) ([]perms.AuditEvent, *errs.Error) {
	if m.get(id) == nil {
		return nil, errs.PluginMissing(id)
	}
	ev := m.gate.Audit(id)
	if ev == nil {
		ev = []perms.AuditEvent{}
	}
	return ev, nil
}

// PermsAuthorize 授权已声明权限位（§13.2；高危位二次确认由宿主流程负责）。
func (m *Manager) PermsAuthorize(id, perm string) (map[string]any, *errs.Error) {
	if m.get(id) == nil {
		return nil, errs.PluginMissing(id)
	}
	if err := m.gate.Authorize(id, perm); err != nil {
		return nil, asPermErr(err)
	}
	return map[string]any{"ok": true, "pluginId": id, "permission": perm,
		"highRisk": m.gate.IsHighRisk(perm)}, nil
}

// PermsRevoke 撤销授权（即时生效，§13.2）。
func (m *Manager) PermsRevoke(id, perm string) (map[string]any, *errs.Error) {
	if m.get(id) == nil {
		return nil, errs.PluginMissing(id)
	}
	if err := m.gate.Revoke(id, perm); err != nil {
		return nil, asPermErr(err)
	}
	return map[string]any{"ok": true, "pluginId": id, "permission": perm}, nil
}

// asPermErr 把 perms.Gate 的 error 归一为 *errs.Error（保留原码）。
func asPermErr(err error) *errs.Error {
	if ee, ok := err.(*errs.Error); ok && ee != nil {
		return ee
	}
	return errs.New(protocol.CodeEPermissionDenied, protocol.DiagEPermissionDenied, err.Error())
}
