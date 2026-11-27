package processes

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestSelfRunning 当前测试进程自身应被枚举到（原生枚举可用性冒烟）。
func TestSelfRunning(t *testing.T) {
	if runtime.GOOS == "linux" {
		// /proc comm 截断到 15 字符；测试二进制名可能超长被截断，跳过。
		t.Skip("Linux comm 截断语义，跳过自身匹配")
	}
	self := filepath.Base(os.Args[0])
	if runtime.GOOS == "windows" && !strings.HasSuffix(strings.ToLower(self), ".exe") {
		t.Skip("测试进程名无 .exe 后缀（非常规环境）")
	}
	if !Running(self) {
		t.Fatalf("原生枚举未发现自身进程 %q（可能枚举实现损坏）", self)
	}
}

// TestNonexistentName 随机不存在的名字计数为 0。
func TestNonexistentName(t *testing.T) {
	if Count("oct-no-such-proc-9f3k2") != 0 {
		t.Fatalf("不存在进程名计数应 0")
	}
}
