package perms

// §13.2 权限引擎单测：声明-授权分离、撤销即时生效、声明移除自动收回、
// 高危位、审计、持久化 round-trip。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func newTestGate(t *testing.T) *Gate {
	t.Helper()
	g, err := New(filepath.Join(t.TempDir(), "perms.json"))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return g
}

func TestCheckDeclaredAuthorized(t *testing.T) {
	g := newTestGate(t)
	g.SetDeclared("oct.a", []string{PermFileRead})
	// 未授权 → denied。
	if err := g.Check("oct.a", PermFileRead); err == nil {
		t.Fatalf("已声明未授权应拒绝（§13.2 声明-授权分离）")
	}
	if err := g.Authorize("oct.a", PermFileRead); err != nil {
		t.Fatalf("Authorize: %v", err)
	}
	if err := g.Check("oct.a", PermFileRead); err != nil {
		t.Fatalf("授权后应放行: %v", err)
	}
}

func TestCheckUndeclared(t *testing.T) {
	g := newTestGate(t)
	g.SetDeclared("oct.a", nil)
	if err := g.Check("oct.a", PermNetwork); err == nil {
		t.Fatalf("未声明应拒绝（不能靠自声明获得授权，§13.2）")
	}
	// 即使直接 Authorize 未声明位也被拒。
	if err := g.Authorize("oct.a", PermNetwork); err == nil {
		t.Fatalf("Authorize 仅限已声明项（§13.2）")
	}
}

func TestRevokeImmediate(t *testing.T) {
	g := newTestGate(t)
	g.SetDeclared("oct.a", []string{PermFileRead, PermFileWrite})
	if err := g.Authorize("oct.a", PermFileRead); err != nil {
		t.Fatal(err)
	}
	if err := g.Revoke("oct.a", PermFileRead); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if err := g.Check("oct.a", PermFileRead); err == nil {
		t.Fatalf("撤销后应即时拒绝（§13.2）")
	}
}

func TestDeclaredRemovalAutoRevoke(t *testing.T) {
	g := newTestGate(t)
	g.SetDeclared("oct.a", []string{PermFileRead, PermFileWrite})
	if err := g.Authorize("oct.a", PermFileRead); err != nil {
		t.Fatal(err)
	}
	if err := g.Authorize("oct.a", PermFileWrite); err != nil {
		t.Fatal(err)
	}
	// 声明移除 file_read → 授权自动收回（§13.2 最小权限）。
	g.SetDeclared("oct.a", []string{PermFileWrite})
	if g.Has("oct.a", PermFileRead) {
		t.Fatalf("声明移除应自动收回授权")
	}
	if err := g.Check("oct.a", PermFileRead); err == nil {
		t.Fatalf("收回后应拒绝")
	}
	if err := g.Check("oct.a", PermFileWrite); err != nil {
		t.Fatalf("仍声明的位不受影响: %v", err)
	}
}

func TestHighRisk(t *testing.T) {
	g := newTestGate(t)
	for _, p := range []string{PermFileWrite, PermExecuteCommand, PermSpawnProcess} {
		if !g.IsHighRisk(p) {
			t.Fatalf("%s 应为高危位（§13.2）", p)
		}
	}
	for _, p := range []string{PermFileRead, PermNetwork, PermLocalModel, PermScreen, PermMic} {
		if g.IsHighRisk(p) {
			t.Fatalf("%s 不应为高危位", p)
		}
	}
}

func TestUnknownPermRejected(t *testing.T) {
	g := newTestGate(t)
	g.SetDeclared("oct.a", []string{"state"})
	if err := g.Check("oct.a", "state"); err == nil {
		t.Fatalf("非法权限位应拒绝（§13.2 八位白名单）")
	}
}

func TestAuditKeepsEvents(t *testing.T) {
	g := newTestGate(t)
	g.SetDeclared("oct.a", []string{PermFileRead})
	_ = g.Check("oct.a", PermFileRead) // denied 审计
	if err := g.Authorize("oct.a", PermFileRead); err != nil {
		t.Fatal(err)
	}
	_ = g.Check("oct.a", PermFileRead) // ok 审计
	evs := g.Audit("oct.a")
	if len(evs) != 3 {
		t.Fatalf("审计应记 3 条（denied/authorize/ok），got %d", len(evs))
	}
	if evs[0].Action != "check_denied" || evs[1].Action != "authorize" || evs[2].Action != "check_ok" {
		t.Fatalf("审计顺序不符: %+v", evs)
	}
}

func TestPersistenceRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "perms.json")
	g, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	g.SetDeclared("oct.a", []string{PermNetwork})
	if err := g.Authorize("oct.a", PermNetwork); err != nil {
		t.Fatal(err)
	}
	// 重新打开：授权持久化生效。
	g2, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	g2.SetDeclared("oct.a", []string{PermNetwork})
	if err := g2.Check("oct.a", PermNetwork); err != nil {
		t.Fatalf("持久化授权应生效: %v", err)
	}
	// 文件格式：{"grants": ...}。
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var d struct {
		Grants map[string][]string `json:"grants"`
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatalf("perms.json 格式: %v", err)
	}
	if len(d.Grants["oct.a"]) != 1 || d.Grants["oct.a"][0] != PermNetwork {
		t.Fatalf("grants 内容不符: %+v", d.Grants)
	}
}
