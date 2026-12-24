// Package perms 实现 §13.2 权限引擎（§6.1 ③ perms.NewGate）。
//
// 八权限位（§13.2）：file_read / file_write / network / execute_command /
// local_model / spawn_process / screen / mic；高危位：file_write /
// execute_command / spawn_process（IsHighRisk 有真实调用点）。
//
// 语义（§13.2）：
//   - 声明-授权分离：插件不能靠自声明获得授权；Check 校验「已声明 + 已授权」。
//   - 声明移除自动收回授权（SetDeclared 时对比并 Revoke）。
//   - 撤销即时生效；授权/撤销持久化到 state/perms.json（原子写）。
//   - 高危位二次确认由宿主 UI 弹层完成（M2）；内核侧 IsHighRisk 供
//     Authorize 前的宿主流程与审计标注使用。
package perms

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"superware/kernel/internal/errs"
	"superware/kernel/pkg/protocol"
)

// 八权限位（§13.2 白名单，与 manifest.schema.json 枚举一致）。
const (
	PermFileRead       = "file_read"
	PermFileWrite      = "file_write"
	PermNetwork        = "network"
	PermExecuteCommand = "execute_command"
	PermLocalModel     = "local_model"
	PermSpawnProcess   = "spawn_process"
	PermScreen         = "screen"
	PermMic            = "mic"
)

// AllPerms 八位全集（wiring 静态检查与校验共用）。
var AllPerms = []string{
	PermFileRead, PermFileWrite, PermNetwork, PermExecuteCommand,
	PermLocalModel, PermSpawnProcess, PermScreen, PermMic,
}

// highRisk 高危位（§13.2：file_write/execute_command/spawn_process）。
var highRisk = map[string]bool{
	PermFileWrite:      true,
	PermExecuteCommand: true,
	PermSpawnProcess:   true,
}

// auditKeep 每插件保留审计条数（§13.2 Audit；与 §6.8 registry 审计同量级）。
const auditKeep = 20

// AuditEvent 权限审计事件（§13.2 Audit）。
type AuditEvent struct {
	TS       string `json:"ts"`
	PluginID string `json:"pluginId"`
	Action   string `json:"action"` // check_denied | check_ok | authorize | revoke
	Perm     string `json:"perm"`
	Detail   string `json:"detail,omitempty"`
}

// Gate 是权限门（§13.2）。
type Gate struct {
	path string // state/perms.json（持久化）

	mu       sync.RWMutex
	grants   map[string][]string // pluginId → 已授权权限位
	declared map[string][]string // pluginId → manifest 声明权限位
	audit    map[string][]AuditEvent
}

// permDoc 是 perms.json 持久化结构。
type permDoc struct {
	Grants map[string][]string `json:"grants"`
}

// New 打开（或初始化）state/perms.json。缺失时为空表（未授权任何权限）。
func New(path string) (*Gate, error) {
	g := &Gate{
		path:     path,
		grants:   map[string][]string{},
		declared: map[string][]string{},
		audit:    map[string][]AuditEvent{},
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return g, nil
		}
		return nil, fmt.Errorf("perms: 读取 %s: %w", path, err)
	}
	var d permDoc
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, fmt.Errorf("perms: 解析 %s: %w", path, err)
	}
	if d.Grants != nil {
		g.grants = d.Grants
	}
	return g, nil
}

// SetDeclared 登记 manifest 声明权限位（§13.2 声明-授权分离）。
// 声明移除自动收回授权（§13.2 最小权限）。
func (g *Gate) SetDeclared(pluginID string, perms []string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.declared[pluginID] = append([]string(nil), perms...)
	// 已授权但不再声明的位 → 收回。
	kept := map[string]bool{}
	for _, p := range perms {
		kept[p] = true
	}
	var next []string
	for _, p := range g.grants[pluginID] {
		if kept[p] {
			next = append(next, p)
			continue
		}
		g.appendAuditLocked(pluginID, AuditEvent{
			TS: time.Now().Format(time.RFC3339), PluginID: pluginID,
			Action: "revoke", Perm: p, Detail: "声明移除自动收回（§13.2）",
		})
	}
	g.grants[pluginID] = next
}

// IsHighRisk 高危位判断（§13.2：二次确认 UI 与审计标注的真实调用点）。
func (g *Gate) IsHighRisk(perm string) bool {
	return highRisk[perm]
}

// IsKnownPerm 是否八位白名单（§13.2 非法位校验期已拒，运行时兜底）。
func IsKnownPerm(perm string) bool {
	for _, p := range AllPerms {
		if p == perm {
			return true
		}
	}
	return false
}

// CheckDeclared 校验权限位在 manifest 声明中（§13.2）。
func (g *Gate) CheckDeclared(pluginID, perm string) error {
	g.mu.RLock()
	defer g.mu.RUnlock()
	for _, p := range g.declared[pluginID] {
		if p == perm {
			return nil
		}
	}
	return errs.New(protocol.CodeEPermissionDenied, protocol.DiagEPermissionDenied,
		fmt.Sprintf("插件 %s 未声明权限 %s（§13.2 声明-授权分离）", pluginID, perm))
}

// Check 权限检查（§13.2：已声明 + 已授权；非法位直接拒绝）。
// 结果记审计（denied/ok）。
func (g *Gate) Check(pluginID, perm string) error {
	if !IsKnownPerm(perm) {
		return errs.New(protocol.CodeEPermissionDenied, protocol.DiagEPermissionDenied,
			fmt.Sprintf("非法权限位 %q（§13.2 八位白名单）", perm))
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	declared := false
	for _, p := range g.declared[pluginID] {
		if p == perm {
			declared = true
			break
		}
	}
	if !declared {
		g.appendAuditLocked(pluginID, AuditEvent{
			TS: time.Now().Format(time.RFC3339), PluginID: pluginID,
			Action: "check_denied", Perm: perm, Detail: "未声明",
		})
		return errs.New(protocol.CodeEPermissionDenied, protocol.DiagEPermissionDenied,
			fmt.Sprintf("插件 %s 未声明权限 %s（§13.2 声明-授权分离）", pluginID, perm))
	}
	for _, p := range g.grants[pluginID] {
		if p == perm {
			g.appendAuditLocked(pluginID, AuditEvent{
				TS: time.Now().Format(time.RFC3339), PluginID: pluginID,
				Action: "check_ok", Perm: perm,
			})
			return nil
		}
	}
	g.appendAuditLocked(pluginID, AuditEvent{
		TS: time.Now().Format(time.RFC3339), PluginID: pluginID,
		Action: "check_denied", Perm: perm, Detail: "未授权",
	})
	return errs.New(protocol.CodeEPermissionDenied, protocol.DiagEPermissionDenied,
		fmt.Sprintf("插件 %s 权限 %s 已声明未授权（§13.2；高危位需用户二次确认）", pluginID, perm))
}

// Authorize 授权（仅限已声明项，§13.2）。持久化 + 审计。
func (g *Gate) Authorize(pluginID, perm string) error {
	if err := g.CheckDeclared(pluginID, perm); err != nil {
		return err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, p := range g.grants[pluginID] {
		if p == perm {
			return nil // 已授权，幂等
		}
	}
	g.grants[pluginID] = append(g.grants[pluginID], perm)
	g.appendAuditLocked(pluginID, AuditEvent{
		TS: time.Now().Format(time.RFC3339), PluginID: pluginID,
		Action: "authorize", Perm: perm,
		Detail: map[bool]string{true: "高危位（二次确认后）", false: ""}[g.IsHighRisk(perm)],
	})
	return g.saveLocked()
}

// Revoke 撤销授权（即时生效，§13.2）。持久化 + 审计。
func (g *Gate) Revoke(pluginID, perm string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	var next []string
	removed := false
	for _, p := range g.grants[pluginID] {
		if p == perm {
			removed = true
			continue
		}
		next = append(next, p)
	}
	if !removed {
		return nil // 幂等
	}
	g.grants[pluginID] = next
	g.appendAuditLocked(pluginID, AuditEvent{
		TS: time.Now().Format(time.RFC3339), PluginID: pluginID,
		Action: "revoke", Perm: perm,
	})
	return g.saveLocked()
}

// Audit 返回插件权限审计（§13.2，最多 20 条）。
func (g *Gate) Audit(pluginID string) []AuditEvent {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return append([]AuditEvent(nil), g.audit[pluginID]...)
}

// Granted 返回插件已授权权限位（§13.2）。
func (g *Gate) Granted(pluginID string) []string {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return append([]string(nil), g.grants[pluginID]...)
}

// Declared 返回插件 manifest 声明权限位（§13.2；perms.list 用，M5 段 F）。
func (g *Gate) Declared(pluginID string) []string {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return append([]string(nil), g.declared[pluginID]...)
}

// Has 判断插件是否持有授权（§13.2；不含声明校验）。
func (g *Gate) Has(pluginID, perm string) bool {
	g.mu.RLock()
	defer g.mu.RUnlock()
	for _, p := range g.grants[pluginID] {
		if p == perm {
			return true
		}
	}
	return false
}

// ---- 内部 ----

// appendAuditLocked 追加审计（调用方持写锁）。
func (g *Gate) appendAuditLocked(pluginID string, e AuditEvent) {
	lst := g.audit[pluginID]
	lst = append(lst, e)
	if len(lst) > auditKeep {
		lst = lst[len(lst)-auditKeep:]
	}
	g.audit[pluginID] = lst
}

// saveLocked 原子写 perms.json（调用方持写锁）。
func (g *Gate) saveLocked() error {
	if g.path == "" {
		return nil
	}
	b, err := json.MarshalIndent(permDoc{Grants: g.grants}, "", "  ")
	if err != nil {
		return err
	}
	tmp := g.path + ".tmp"
	if err := os.MkdirAll(filepath.Dir(g.path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, g.path)
}
