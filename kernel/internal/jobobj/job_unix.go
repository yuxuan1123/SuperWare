//go:build !windows

package jobobj

import (
	"sync"
	"syscall"
)

// Job 是 Unix 进程组封装（§6.6 备用路径：Setpgid + kill(-pgid)）。
type Job struct {
	mu     sync.Mutex
	pgid   int
	closed bool
}

// New 创建进程组句柄（实际派生时由 Setpgid 生效）。
func New() (*Job, error) { return &Job{pgid: -1}, nil }

// PrepareAttrs 设置派生属性：Unix 用 Setpgid 使子进程自建进程组（§6.6）。
func PrepareAttrs(a *syscall.SysProcAttr) {
	a.Setpgid = true
}

// OpenProc Unix 无句柄语义，用 pid 充当（进程组 id）。
func OpenProc(pid int) (proc uintptr, release func(), err error) {
	return uintptr(pid), func() {}, nil
}

// Assign 记录进程组 id（Setpgid 下 pgid == 子进程 pid）。
func (j *Job) Assign(proc uintptr) error {
	if assignHook != nil {
		if err := assignHook(proc); err != nil {
			return err
		}
	}
	j.mu.Lock()
	j.pgid = int(proc)
	j.mu.Unlock()
	return nil
}

// SetMemLimit Unix 无 Job 内存上限语义（§6.6 只规定 Windows 叠加；
// Unix 资源限制不在本里程碑范围），noop。
func (j *Job) SetMemLimit(int64) error { return nil }

// Resume Unix 无挂起语义（Setpgid 不挂起），noop。
func Resume(uintptr) error { return nil }

// KillProc 直接终止单个进程。
func KillProc(proc uintptr) error {
	return syscall.Kill(int(proc), syscall.SIGKILL)
}

// Terminate 终止整个进程组（进程树回收，§6.6）。
func (j *Job) Terminate() {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.pgid > 0 {
		_ = syscall.Kill(-j.pgid, syscall.SIGKILL)
	}
}

// Close 释放（幂等；Unix 无句柄可关）。
func (j *Job) Close() {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.closed = true
	j.pgid = -1
}

// QueryMemory Unix 无 Job 内存统计语义（§6.6 备用路径无 Job 句柄），
// 返回 0 + nil（文档外扩展：stats.memBytes 在 Unix 下恒 0）。
func (j *Job) QueryMemory() (int64, error) { return 0, nil }
