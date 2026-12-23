//go:build !windows

// collect_other.go：非 Windows 平台采集实现（平台分支唯一落点）。
//
// 读 /proc（Linux）与 syscall.Statfs 采集 OS/CPU/内存/磁盘；GPU 与系统事件
// 不采集（返回空列表，Warnings 记一条说明）。macOS 等无 /proc 的平台降级
// 为仅 runtime 信息 + 空列表，不报错。
package main

import (
	"bufio"
	"context"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	sdk "superware/sdk/go"
)

func collectHost(_ context.Context, _ *sdk.Channel) (*Snapshot, error) {
	s := &Snapshot{
		OS: OSInfo{
			Name:      runtime.GOOS,
			Hostname:  hostName(),
			Arch:      runtime.GOARCH,
			UptimeSec: uptimeSec(),
		},
		CPU:    CPUInfo{Logical: runtime.NumCPU()},
		Disks:  []DiskInfo{},
		GPU:    []GPUInfo{},
		Events: []EventInfo{},
	}
	if v, err := os.ReadFile("/etc/os-release"); err == nil {
		for _, ln := range strings.Split(string(v), "\n") {
			if strings.HasPrefix(ln, "PRETTY_NAME=") {
				s.OS.Name = strings.Trim(strings.TrimPrefix(ln, "PRETTY_NAME="), `"`)
				break
			}
		}
	}
	if v, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		for _, ln := range strings.Split(string(v), "\n") {
			if strings.HasPrefix(ln, "model name") {
				if i := strings.Index(ln, ":"); i >= 0 {
					s.CPU.Model = strings.TrimSpace(ln[i+1:])
				}
				break
			}
		}
	}
	s.Memory = procMemory()
	s.Disks = statfsDisks()
	if runtime.GOOS != "linux" {
		s.Warnings = append(s.Warnings, "非 Linux 平台：内存/磁盘/系统事件未采集")
	}
	return s, nil
}

func hostName() string {
	h, err := os.Hostname()
	if err != nil {
		return ""
	}
	return h
}

func uptimeSec() int64 {
	v, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	f := strings.Fields(string(v))
	if len(f) == 0 {
		return 0
	}
	sec, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return 0
	}
	return int64(sec)
}

func procMemory() MemInfo {
	v, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return MemInfo{}
	}
	var total, avail int64
	sc := bufio.NewScanner(strings.NewReader(string(v)))
	for sc.Scan() {
		ln := sc.Text()
		f := strings.Fields(ln)
		if len(f) < 2 {
			continue
		}
		n, _ := strconv.ParseInt(f[1], 10, 64)
		switch f[0] {
		case "MemTotal:":
			total = n * 1024
		case "MemAvailable:":
			avail = n * 1024
		}
	}
	if total == 0 {
		return MemInfo{}
	}
	used := total - avail
	return MemInfo{TotalBytes: total, UsedBytes: used, FreeBytes: avail, UsedPercent: pct(used, total)}
}

func statfsDisks() []DiskInfo {
	out := []DiskInfo{}
	seen := map[string]bool{}
	data, err := os.ReadFile("/proc/mounts")
	if err != nil {
		return out
	}
	for _, ln := range strings.Split(string(data), "\n") {
		f := strings.Fields(ln)
		if len(f) < 3 || !strings.HasPrefix(f[0], "/dev/") || seen[f[1]] {
			continue
		}
		seen[f[1]] = true
		var st syscall.Statfs_t
		if err := syscall.Statfs(f[1], &st); err != nil {
			continue
		}
		total := int64(st.Blocks) * int64(st.Bsize)
		free := int64(st.Bavail) * int64(st.Bsize)
		if total <= 0 {
			continue
		}
		out = append(out, DiskInfo{
			Mount:       f[1],
			TotalBytes:  total,
			FreeBytes:   free,
			UsedPercent: pct(total-free, total),
		})
	}
	return out
}
