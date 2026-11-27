package lifecycle

// A 段（P1）错误注入测试：§6.6「任一步失败 MUST 中止启动，不得降级裸跑」。

import (
	"errors"
	"runtime"
	"testing"

	"superware/kernel/internal/jobobj"
	"superware/kernel/internal/logx"
	rtx "superware/kernel/internal/runtime"
)

// TestSpawnAssignFailureAborts：Assign 注入失败 → spawn 返回 error、
// 挂起进程被清理（KillProc + Wait），不登记 cmd/session（无裸跑）。
func TestSpawnAssignFailureAborts(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Job Object 严格序在 Windows 验证（Unix 分支编译期保证）")
	}
	jobobj.SetAssignHookForTest(func(uintptr) error { return errors.New("注入：Assign 失败") })
	defer jobobj.SetAssignHookForTest(nil)

	log, err := logx.New("") // 仅 stderr
	if err != nil {
		t.Fatalf("logx.New: %v", err)
	}
	defer log.Close()
	mgr := &Manager{log: log, rt: rtx.New("", "")}
	mf := Manifest{ID: "oct.test-inject", Type: "python", Entry: "main.py"}
	p := NewPlugin(mf, t.TempDir(), mgr)

	if err := p.spawn(); err == nil {
		t.Fatalf("Assign 注入失败时 spawn 必须中止启动")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cmd != nil || p.session != nil || p.job != nil {
		t.Fatalf("spawn 失败路径不得登记 cmd/session/job（降级裸跑）")
	}
}
