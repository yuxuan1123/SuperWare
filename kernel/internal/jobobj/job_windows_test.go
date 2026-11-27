//go:build windows

package jobobj

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"superware/kernel/pkg/processes"
)

// spawnSuspended 以挂起状态派生当前测试二进制为子进程并纳入 Job（§6.6 严格序）。
func spawnSuspended(t *testing.T, helperEnv string) (*exec.Cmd, *Job) {
	t.Helper()
	j, err := New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=TestHelperProc")
	a := &syscall.SysProcAttr{}
	PrepareAttrs(a)
	cmd.SysProcAttr = a
	cmd.Env = append(os.Environ(), "JOB_TEST_HELPER="+helperEnv)
	if err := cmd.Start(); err != nil {
		j.Close()
		t.Fatalf("Start: %v", err)
	}
	proc, release, err := OpenProc(cmd.Process.Pid)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		j.Close()
		t.Fatalf("OpenProc: %v", err)
	}
	defer release()
	if err := j.Assign(proc); err != nil {
		_ = KillProc(proc)
		_ = cmd.Wait()
		j.Close()
		t.Fatalf("Assign: %v", err)
	}
	// proc 句柄在 spawnSuspended 返回前关闭：Job 已纳管（Assign 完成），
	// 后续 Resume 在调用方用自行打开的句柄。
	return cmd, j
}

// resumeSuspended 打开进程句柄并 Resume（§6.6 严格序最后一步）。
func resumeSuspended(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	proc, release, err := OpenProc(cmd.Process.Pid)
	if err != nil {
		t.Fatalf("OpenProc: %v", err)
	}
	defer release()
	if err := Resume(proc); err != nil {
		t.Fatalf("Resume: %v", err)
	}
}

// TestAssignResume：挂起派生 → Assign → Resume → 子进程正常跑完（严格序通路）。
func TestAssignResume(t *testing.T) {
	cmd, j := spawnSuspended(t, "spawn")
	defer j.Close()
	resumeSuspended(t, cmd)
	if err := cmd.Wait(); err != nil {
		t.Fatalf("子进程应正常退出: %v", err)
	}
}

// TestCloseKillsTree：KILL_ON_JOB_CLOSE 兜底——Job 句柄关闭时清掉
// 仍在运行的子孙进程（孙进程 = 测试二进制自身派生的 grandchild，
// 零外部命令，PROBLEMS.md P7）。
// 注意：CloseHandle 触发 KILL_ON_JOB_CLOSE 的退出码为 0（Wait 返回 nil），
// 断言用「限时退出」而非退出码。
func TestCloseKillsTree(t *testing.T) {
	base := helperBinCount(t)
	cmd, j := spawnSuspended(t, "tree")
	resumeSuspended(t, cmd)
	waitHelper(t, func(c int) bool { return c > base }, 15*time.Second)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	j.Close() // 子进程（测试二进制）仍在运行 → KILL_ON_JOB_CLOSE 应杀全家
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("Close 后 10s 内子进程未退出（KILL_ON_JOB_CLOSE 未生效）")
	}
	waitHelper(t, func(c int) bool { return c <= base }, 10*time.Second)
}

// TestTerminateKillsTree：显式 TerminateJobObject 路径（与 Close 兜底并列）。
func TestTerminateKillsTree(t *testing.T) {
	base := helperBinCount(t)
	cmd, j := spawnSuspended(t, "tree")
	defer j.Close()
	resumeSuspended(t, cmd)
	waitHelper(t, func(c int) bool { return c > base }, 15*time.Second)
	j.Terminate()
	if err := cmd.Wait(); err == nil {
		t.Fatalf("子进程应被 Terminate 终止")
	}
	waitHelper(t, func(c int) bool { return c <= base }, 10*time.Second)
}

// TestMemLimit：mem_bytes>0 叠加 Job 内存上限（§6.6：上限是 Job 可选属性）。
// 子进程（python）在 64MB commit 上限下 malloc 192MB → MemoryError 退出、
// marker 不出现（go test 二进制做内存验证会挂起，改用 python，见注释）。
func TestMemLimit(t *testing.T) {
	if _, err := exec.LookPath("python"); err != nil {
		t.Skip("本机缺 python（内存上限验证用）")
	}
	marker := filepath.Join(t.TempDir(), "memhog-done.marker")
	script := `
import os
try:
    b = bytearray(192 * 1024 * 1024)
    open(os.environ["JOB_TEST_MARKER"], "w").write("done")
    os._exit(0)
except MemoryError:
    os._exit(3)
`
	j, err := New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer j.Close()
	cmd := exec.Command("python", "-c", script)
	a := &syscall.SysProcAttr{}
	PrepareAttrs(a)
	cmd.SysProcAttr = a
	cmd.Env = append(os.Environ(), "JOB_TEST_MARKER="+marker)
	if err := cmd.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	proc, release, err := OpenProc(cmd.Process.Pid)
	if err != nil {
		t.Fatalf("OpenProc: %v", err)
	}
	defer release()
	if err := j.Assign(proc); err != nil {
		t.Fatalf("Assign: %v", err)
	}
	if err := j.SetMemLimit(64 << 20); err != nil {
		t.Fatalf("SetMemLimit: %v", err)
	}
	if err := Resume(proc); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if err := cmd.Wait(); err != nil {
		// MemoryError → exit 3 属预期；其他非零码也视为「未完成分配」。
	} else if _, err := os.Stat(marker); err == nil {
		t.Fatalf("64MB 上限下 192MB 分配成功（Job 内存上限未生效）")
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatalf("64MB 上限下 marker 不应出现（Job 内存上限未生效）")
	}
}

// TestAssignInvalidHandle：错误注入（已关闭/无效句柄）→ Assign 报错
// （「任一步失败中止启动」的底层依据，§6.6）。
func TestAssignInvalidHandle(t *testing.T) {
	j, err := New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer j.Close()
	if err := j.Assign(0); err == nil {
		t.Fatalf("无效进程句柄应报错")
	}
}

// TestAssignHook：测试注入钩子生效（lifecycle 错误注入测试的依赖）。
func TestAssignHook(t *testing.T) {
	SetAssignHookForTest(func(uintptr) error { return errors.New("注入：Assign 失败") })
	defer SetAssignHookForTest(nil)
	j, err := New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer j.Close()
	if err := j.Assign(1); err == nil || err.Error() != "注入：Assign 失败" {
		t.Fatalf("钩子注入应生效: %v", err)
	}
}

// ---- helper 子进程（-test.run=TestHelperProc + JOB_TEST_HELPER env）----

func TestHelperProc(t *testing.T) {
	switch os.Getenv("JOB_TEST_HELPER") {
	case "spawn":
		time.Sleep(500 * time.Millisecond)
		os.Exit(0)
	case "tree":
		// 孙进程 = 测试二进制自身派生（零外部命令，PROBLEMS.md P7：
		// 弃用 cmd.exe/ping.exe，夹具自包含）。
		null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
		if err != nil {
			os.Exit(9)
		}
		child := exec.Command(os.Args[0], "-test.run=TestHelperProc")
		child.Env = append(os.Environ(), "JOB_TEST_HELPER=grandchild")
		child.Stdout, child.Stderr, child.Stdin = null, null, null
		if err := child.Start(); err != nil {
			os.Exit(9)
		}
		time.Sleep(60 * time.Second)
		os.Exit(0)
	case "grandchild":
		time.Sleep(60 * time.Second) // 孙进程存活（Job 回收断言靶子）
		os.Exit(0)
	}
}

// ---- 断言辅助 ----

// helperBinCount 统计测试二进制自身进程数（子/孙进程同二进制，
// 基线含测试主进程自身；spawn 后 +1（子），子再派生后 +1（孙））。
// 原生枚举（CreateToolhelp32Snapshot），不依赖外部命令（§6.6 测试自包含）。
func helperBinCount(t *testing.T) int {
	t.Helper()
	return processes.Count(filepath.Base(os.Args[0]))
}

func waitHelper(t *testing.T, cond func(int) bool, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond(helperBinCount(t)) {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("%v 内测试二进制计数未达预期（当前 %d）", timeout, helperBinCount(t))
}
