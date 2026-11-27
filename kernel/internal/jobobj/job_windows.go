//go:build windows

package jobobj

import (
	"fmt"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modNtdll            = windows.NewLazySystemDLL("ntdll.dll")
	procNtResumeProcess = modNtdll.NewProc("NtResumeProcess")
)

// Job 是 Windows Job Object 封装（§6.6：无条件建 Job + KILL_ON_JOB_CLOSE）。
type Job struct {
	mu     sync.Mutex
	handle windows.Handle
	closed bool
}

// New 创建 Job Object 并启用 KILL_ON_JOB_CLOSE（§6.6 无条件建 Job）。
// 失败返回 error——调用方必须中止启动，不得降级裸跑。
func New() (*Job, error) {
	h, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, fmt.Errorf("jobobj: CreateJobObject: %w", err)
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(
		h, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)),
	); err != nil {
		windows.CloseHandle(h)
		return nil, fmt.Errorf("jobobj: SetInformationJobObject(KILL_ON_JOB_CLOSE): %w", err)
	}
	return &Job{handle: h}, nil
}

// PrepareAttrs 设置派生属性：Windows 用 CREATE_SUSPENDED 挂起（§6.6 严格序第一步）。
func PrepareAttrs(a *syscall.SysProcAttr) {
	a.CreationFlags |= windows.CREATE_SUSPENDED
}

// OpenProc 经 pid 打开进程句柄（§6.6：CreateProcess 返回的 hProcess 由 Go
// runtime 私有持有，内核须自开句柄；权限 = Assign 所需的 PROCESS_SET_QUOTA |
// 终止清理所需的 PROCESS_TERMINATE | Resume 所需的 PROCESS_SUSPEND_RESUME）。
// 返回的 release 用于用毕关闭句柄。
func OpenProc(pid int) (proc uintptr, release func(), err error) {
	h, err := windows.OpenProcess(
		windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE|windows.PROCESS_SUSPEND_RESUME,
		false, uint32(pid),
	)
	if err != nil {
		return 0, func() {}, fmt.Errorf("jobobj: OpenProcess(%d): %w", pid, err)
	}
	return uintptr(h), func() { _ = windows.CloseHandle(h) }, nil
}

// Assign 将挂起进程纳入 Job（§6.6 严格序：必须早于 Resume）。
func (j *Job) Assign(proc uintptr) error {
	if assignHook != nil {
		if err := assignHook(proc); err != nil {
			return err
		}
	}
	if err := windows.AssignProcessToJobObject(j.handle, windows.Handle(proc)); err != nil {
		return fmt.Errorf("jobobj: AssignProcessToJobObject: %w", err)
	}
	return nil
}

// SetMemLimit 叠加 Job 内存上限（§6.6：仅 mem_bytes>0 时调用；
// SetInformationJobObject 是整结构覆盖，须同时重设 KILL_ON_JOB_CLOSE）。
func (j *Job) SetMemLimit(bytes int64) error {
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags =
		windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_PROCESS_MEMORY
	info.ProcessMemoryLimit = uintptr(bytes)
	if _, err := windows.SetInformationJobObject(
		j.handle, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)),
	); err != nil {
		return fmt.Errorf("jobobj: SetInformationJobObject(mem limit): %w", err)
	}
	return nil
}

// Resume 经 ntdll NtResumeProcess 恢复主线程（§6.6 严格序最后一步；
// 对进程句柄操作，无需 CreateProcess 已关闭的 thread 句柄）。
func Resume(proc uintptr) error {
	r1, _, _ := procNtResumeProcess.Call(proc)
	if nt := windows.NTStatus(r1); nt != windows.STATUS_SUCCESS {
		// NTSTATUS 直接入诊断（x/sys v0.34 无 RtlNtStatusToDosError 封装）。
		return fmt.Errorf("jobobj: NtResumeProcess: NTSTATUS 0x%08x", uint32(nt))
	}
	return nil
}

// KillProc 直接终止单个进程（spawn 失败路径清理挂起进程；挂起进程
// 尚未纳入 Job，TerminateJobObject 对它无效）。
func KillProc(proc uintptr) error {
	if err := windows.TerminateProcess(windows.Handle(proc), 1); err != nil {
		return fmt.Errorf("jobobj: TerminateProcess: %w", err)
	}
	return nil
}

// Terminate 终止 Job 内全部进程（进程树回收；§6.6 Job 句柄由内核持有）。
func (j *Job) Terminate() {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed || j.handle == 0 {
		return
	}
	_ = windows.TerminateJobObject(j.handle, 1)
}

// Close 关闭 Job 句柄（幂等）。句柄关闭时 KILL_ON_JOB_CLOSE 兜底清除
// Job 内残留的子孙进程（插件已退但孙进程仍在的场景，§6.6）。
func (j *Job) Close() {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed || j.handle == 0 {
		return
	}
	j.closed = true
	_ = windows.CloseHandle(j.handle)
	j.handle = 0
}

// QueryMemory 查询 Job 峰值内存（PeakJobMemoryUsed，字节；§5.6
// kernel.stats.memBytes 数据源，M1 G 段）。
func (j *Job) QueryMemory() (int64, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed || j.handle == 0 {
		return 0, fmt.Errorf("jobobj: Job 已关闭")
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	var retlen uint32
	if err := windows.QueryInformationJobObject(
		j.handle, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), &retlen,
	); err != nil {
		return 0, fmt.Errorf("jobobj: QueryInformationJobObject: %w", err)
	}
	return int64(info.PeakJobMemoryUsed), nil
}
