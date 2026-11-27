//go:build !windows

// Unix 备用路径（SuperWare 平台为 Windows；本文件保证跨平台编译）。
// Linux 用 /proc 原生枚举（无外部命令）；其余 Unix 恒 0（文档外扩展：
// 进程树回收断言只跑 Windows，§6.6）。
package processes

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Count 返回名字匹配的进程数。
func Count(name string) int {
	if runtime.GOOS != "linux" {
		return 0
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if !e.IsDir() || !isDigit(e.Name()) {
			continue
		}
		b, err := os.ReadFile(filepath.Join("/proc", e.Name(), "comm"))
		if err != nil {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(string(b)), name) {
			n++
		}
	}
	return n
}

// Running 报告 name 进程当前是否在运行。
func Running(name string) bool {
	return Count(name) > 0
}

func isDigit(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return len(s) > 0
}
