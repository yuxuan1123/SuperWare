//go:build windows

// stray_windows.go：harness 兜底扫杀（M4 A 段 oversize 竞态修复）。
//
// 背景：插件 spawn 走严格序（CreateProcess CREATE_SUSPENDED → Assign
// 前 Resume），octd 被 Kill 时恰处「挂起窗口」的插件进程未入 Job，不
// 受 KILL_ON_JOB_CLOSE 回收；且挂起进程无人 Resume 即永久残留（曾致
// TempDir RemoveAll Access denied）。octd 死亡后 PPID 链仍是唯一可靠
// 的归属证据，故按 PPID 递归枚举后代并 Terminate（挂起态进程同样可
// 被 TerminateProcess 终止）。
//
// 复用 kernel/pkg/processes 的先例（CreateToolhelp32Snapshot 原生
// 枚举，无外部命令依赖）。
package harness

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// killDescendants 递归终止 pid 的全部后代进程（PPID 链 BFS）。
func killDescendants(pid int) {
	if pid <= 0 {
		return
	}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return
	}
	defer windows.CloseHandle(snap)
	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	type rec struct{ pid, ppid uint32 }
	var all []rec
	for err := windows.Process32First(snap, &pe); err == nil; err = windows.Process32Next(snap, &pe) {
		all = append(all, rec{pe.ProcessID, pe.ParentProcessID})
		pe.Size = uint32(unsafe.Sizeof(pe)) // 每次调用前重置（系统要求）
	}
	children := map[uint32]bool{}
	queue := []uint32{uint32(pid)}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, r := range all {
			if r.ppid == cur && !children[r.pid] {
				children[r.pid] = true
				queue = append(queue, r.pid)
			}
		}
	}
	for c := range children {
		h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, c)
		if err != nil {
			continue
		}
		_ = windows.TerminateProcess(h, 1)
		_ = windows.CloseHandle(h)
	}
}
