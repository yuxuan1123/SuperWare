//go:build windows

// Package processes 提供原生进程枚举（无外部命令依赖，精简 PATH 安全）。
// M1 收尾：替代测试断言中的 tasklist 调用（§6.6 进程树回收断言）。
package processes

import (
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Count 返回名字匹配的进程数（大小写不敏感）。
// 用 CreateToolhelp32Snapshot 原生枚举（快照遍历，x/sys/windows）。
func Count(name string) int {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(snap)
	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	n := 0
	for err := windows.Process32First(snap, &pe); err == nil; err = windows.Process32Next(snap, &pe) {
		if strings.EqualFold(windows.UTF16ToString(pe.ExeFile[:]), name) {
			n++
		}
		pe.Size = uint32(unsafe.Sizeof(pe)) // 每次调用前重置（系统要求）
	}
	return n
}

// Running 报告 name 进程当前是否在运行（Count > 0）。
func Running(name string) bool {
	return Count(name) > 0
}
