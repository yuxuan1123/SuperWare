// Package jobobj 实现 §6.6 进程树回收的平台细节：
//
//	Windows（MUST 严格按序）：
//	  CreateProcess(CREATE_SUSPENDED)
//	    → AssignProcessToJobObject(job)   # 无条件建 Job（KILL_ON_JOB_CLOSE），
//	    → NtResumeProcess                 #   内存上限只是 Job 的可选属性
//
//	Unix（备用）：Setpgid + kill(-pgid)（比 PR_SET_PDEATHSIG 可靠，§6.6）。
//
// 生命周期约束（§6.6）：
//   - 任一步失败 MUST 中止启动，不得降级裸跑（先 Start 后 Assign 存在孙进程逃逸窗口）。
//   - Job 句柄由内核持有至进程退出；句柄关闭时 KILL_ON_JOB_CLOSE 兜底清树。
//   - mem_bytes > 0 时叠加 Job 内存上限（不是建 Job 的条件）。
package jobobj

// assignHook 是 Assign 的测试注入点（错误注入验证「任一步失败中止启动」）。
// 生产代码零调用；仅 lifecycle 测试通过 SetAssignHookForTest 注入。
var assignHook func(proc uintptr) error

// SetAssignHookForTest 注入 Assign 失败钩子（nil 恢复）。仅测试使用。
func SetAssignHookForTest(fn func(proc uintptr) error) {
	assignHook = fn
}
