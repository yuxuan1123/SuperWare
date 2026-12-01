//go:build !windows

// stray_unix.go：harness 兜底扫杀的非 Windows 实现（/proc 扫描 PPID 链，
// SIGKILL 后代）。语义与 stray_windows.go 一致（M4 A 段 oversize 竞态修复）。
package harness

import (
	"os"
	"strconv"
	"strings"
)

// killDescendants 递归终止 pid 的全部后代进程（/proc/*/stat 的 ppid 字段）。
func killDescendants(pid int) {
	if pid <= 0 {
		return
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return
	}
	ppidOf := map[int]int{} // child → parent
	for _, e := range entries {
		p, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		b, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		// stat 格式：pid (comm) state ppid ...；comm 可含空格与括号，
		// 取最后一个 ')' 之后的字段（第 3 个起）。
		s := string(b)
		i := strings.LastIndexByte(s, ')')
		if i < 0 {
			continue
		}
		f := strings.Fields(s[i+1:])
		if len(f) < 2 {
			continue
		}
		parent, err := strconv.Atoi(f[1])
		if err != nil {
			continue
		}
		ppidOf[p] = parent
	}
	// BFS 收敛后代集（快照内多轮，覆盖深层链）。
	children := map[int]bool{}
	for changed := true; changed; {
		changed = false
		for c, parent := range ppidOf {
			if children[c] {
				continue
			}
			if parent == pid || children[parent] {
				children[c] = true
				changed = true
			}
		}
	}
	for c := range children {
		if proc, err := os.FindProcess(c); err == nil {
			_ = proc.Kill()
		}
	}
}
