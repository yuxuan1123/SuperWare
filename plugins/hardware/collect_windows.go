//go:build windows

// collect_windows.go：Windows 平台采集实现（平台分支唯一落点）。
//
// OS/CPU/内存/磁盘/GPU 走 x/sys/windows 原生 API（不依赖外部命令，快且稳）；
// 系统报错日志（events）经 gate.execute_command 调 powershell 读取
// System 日志的严重/错误/警告条目（声明 execute_command，受授权与审计约束；
// 失败时降级为空列表 + Warnings 记一条，不影响其余字段）。
package main

import (
	"context"
	"encoding/json"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	sdk "superware/sdk/go"
)

var (
	modKernel32              = windows.NewLazySystemDLL("kernel32.dll")
	procGlobalMemoryStatusEx = modKernel32.NewProc("GlobalMemoryStatusEx")
	procGetTickCount64       = modKernel32.NewProc("GetTickCount64")
	procGetSystemTimes       = modKernel32.NewProc("GetSystemTimes")
	procGetDiskFreeSpaceExW  = modKernel32.NewProc("GetDiskFreeSpaceExW")
)

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

type filetime struct {
	Low  uint32
	High uint32
}

func (f filetime) u64() uint64 { return uint64(f.High)<<32 | uint64(f.Low) }

func collectHost(ctx context.Context, ch *sdk.Channel) (*Snapshot, error) {
	s := &Snapshot{
		OS: OSInfo{
			Hostname:  hostName(),
			Arch:      runtime.GOARCH,
			UptimeSec: uptimeSec(),
		},
		CPU: CPUInfo{Logical: runtime.NumCPU()},
	}
	s.OS.Name, s.OS.Version, s.OS.Build = windowsOSVersion()
	s.CPU.Model = windowsCPUModel()
	s.CPU.Cores = windowsCPUCores(s.CPU.Logical)
	s.CPU.UsagePercent = windowsCPUUsage()
	s.Memory = windowsMemory()
	s.Disks = windowsDisks()
	s.GPU = windowsGPU()
	ev, warn := windowsEvents(ctx, ch)
	s.Events = ev
	if warn != "" {
		s.Warnings = append(s.Warnings, warn)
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
	r, _, _ := procGetTickCount64.Call()
	if r == 0 {
		return 0
	}
	return int64(r / 1000)
}

func windowsOSVersion() (name, version, build string) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion`, registry.QUERY_VALUE)
	if err != nil {
		return runtime.GOOS, "", ""
	}
	defer k.Close()
	if v, _, e := k.GetStringValue("ProductName"); e == nil {
		name = v
	}
	if v, _, e := k.GetStringValue("CurrentBuild"); e == nil {
		build = v
	}
	if v, _, e := k.GetStringValue("DisplayVersion"); e == nil && v != "" {
		version = v
	} else if v, _, e := k.GetStringValue("ReleaseId"); e == nil {
		version = v
	}
	return name, version, build
}

func windowsCPUModel() string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `HARDWARE\DESCRIPTION\System\CentralProcessor\0`, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	v, _, err := k.GetStringValue("ProcessorNameString")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(v)
}

// windowsCPUCores 物理核数：registry ~NumberOfCores 不可靠时退化为逻辑核。
func windowsCPUCores(logical int) int {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `HARDWARE\DESCRIPTION\System\CentralProcessor\0`, registry.QUERY_VALUE)
	if err != nil {
		return logical
	}
	defer k.Close()
	if v, _, e := k.GetIntegerValue("~NumberOfCores"); e == nil && v > 0 {
		return int(v)
	}
	return logical
}

// windowsCPUUsage 用 GetSystemTimes 两次采样（200ms 窗口）算总体占用率。
func windowsCPUUsage() float64 {
	idle1, kern1, user1, ok := systemTimes()
	if !ok {
		return 0
	}
	time.Sleep(200 * time.Millisecond)
	idle2, kern2, user2, ok := systemTimes()
	if !ok {
		return 0
	}
	dIdle := float64(idle2 - idle1)
	dKern := float64(kern2 - kern1)
	dUser := float64(user2 - user1)
	total := dKern + dUser // kernel 时间已含 idle
	if total <= 0 {
		return 0
	}
	v := (1 - dIdle/total) * 100
	if v < 0 {
		v = 0
	}
	if v > 100 {
		v = 100
	}
	return float64(int(v*10+0.5)) / 10
}

func systemTimes() (idle, kernel, user uint64, ok bool) {
	var i, k, u filetime
	r, _, _ := procGetSystemTimes.Call(
		uintptr(unsafe.Pointer(&i)),
		uintptr(unsafe.Pointer(&k)),
		uintptr(unsafe.Pointer(&u)),
	)
	if r == 0 {
		return 0, 0, 0, false
	}
	return i.u64(), k.u64(), u.u64(), true
}

func windowsMemory() MemInfo {
	var m memoryStatusEx
	m.Length = uint32(unsafe.Sizeof(m))
	r, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&m)))
	if r == 0 {
		return MemInfo{}
	}
	total := int64(m.TotalPhys)
	free := int64(m.AvailPhys)
	used := total - free
	return MemInfo{
		TotalBytes:  total,
		UsedBytes:   used,
		FreeBytes:   free,
		UsedPercent: pct(used, total),
	}
}

func windowsDisks() []DiskInfo {
	out := []DiskInfo{}
	for c := 'A'; c <= 'Z'; c++ {
		root := string(c) + ":\\"
		p, err := windows.UTF16PtrFromString(root)
		if err != nil {
			continue
		}
		var freeAvail, total, free uint64
		r, _, _ := procGetDiskFreeSpaceExW.Call(
			uintptr(unsafe.Pointer(p)),
			uintptr(unsafe.Pointer(&freeAvail)),
			uintptr(unsafe.Pointer(&total)),
			uintptr(unsafe.Pointer(&free)),
		)
		if r == 0 || total == 0 {
			continue // 空光驱 / 未挂载盘符
		}
		out = append(out, DiskInfo{
			Mount:       string(c) + ":",
			TotalBytes:  int64(total),
			FreeBytes:   int64(free),
			UsedPercent: pct(int64(total-free), int64(total)),
		})
	}
	return out
}

func windowsGPU() []GPUInfo {
	const cls = `SYSTEM\CurrentControlSet\Control\Class\{4d36e968-e325-11ce-bfc1-08002be10318}`
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, cls, registry.ENUMERATE_SUB_KEYS|registry.QUERY_VALUE)
	if err != nil {
		return []GPUInfo{}
	}
	defer k.Close()
	names, err := k.ReadSubKeyNames(-1)
	if err != nil {
		return []GPUInfo{}
	}
	out := []GPUInfo{}
	for _, sub := range names {
		sk, err := registry.OpenKey(registry.LOCAL_MACHINE, cls+`\`+sub, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		name, _, e := sk.GetStringValue("DriverDesc")
		if e != nil || strings.TrimSpace(name) == "" {
			sk.Close()
			continue
		}
		var mem int64
		buf := make([]byte, 8)
		if n, typ, e := sk.GetValue("HardwareInformation.qwMemorySize", buf); e == nil && n > 0 {
			switch typ {
			case registry.QWORD:
				v := uint64(0)
				for i := n - 1; i >= 0; i-- {
					v = v<<8 | uint64(buf[i])
				}
				mem = int64(v)
			case registry.SZ:
				mem, _ = strconv.ParseInt(strings.TrimRight(string(buf[:n]), "\x00"), 10, 64)
			}
		}
		sk.Close()
		out = append(out, GPUInfo{Name: strings.TrimSpace(name), MemoryBytes: mem})
	}
	return out
}

// psEvents 读取 System 日志最近 10 条 级别 1/2/3（严重/错误/警告）事件。
const psEvents = `$ErrorActionPreference='SilentlyContinue';[Console]::OutputEncoding=[System.Text.Encoding]::UTF8;$ev=@();try{$ev=@(Get-WinEvent -FilterHashtable @{LogName='System';Level=1,2,3} -MaxEvents 10 | ForEach-Object { @{ time=$_.TimeCreated.ToString('o'); level=[string]$_.LevelDisplayName; source=[string]$_.ProviderName; msg=[string]$_.Message } })}catch{};@($ev) | ConvertTo-Json -Depth 4 -Compress`

func windowsEvents(ctx context.Context, ch *sdk.Channel) ([]EventInfo, string) {
	res, err := ch.Gate().Exec(ctx, []string{
		"powershell", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", psEvents,
	}, 20000)
	if err != nil {
		return []EventInfo{}, "events 采集失败: " + err.Error()
	}
	b, _ := json.Marshal(res)
	var out struct {
		ExitCode int    `json:"exitCode"`
		Stdout   string `json:"stdout"`
		Stderr   string `json:"stderr"`
	}
	_ = json.Unmarshal(b, &out)
	if out.ExitCode != 0 {
		return []EventInfo{}, "events 采集退出码 " + strconv.Itoa(out.ExitCode)
	}
	raw := strings.TrimSpace(out.Stdout)
	if raw == "" || raw == "[]" {
		return []EventInfo{}, ""
	}
	type psEv struct {
		Time   string `json:"time"`
		Level  string `json:"level"`
		Source string `json:"source"`
		Msg    string `json:"msg"`
	}
	var rows []psEv
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		// 单条时 ConvertTo-Json 可能退化为对象
		var one psEv
		if e2 := json.Unmarshal([]byte(raw), &one); e2 != nil {
			return []EventInfo{}, "events JSON 解析失败: " + err.Error()
		}
		rows = []psEv{one}
	}
	ev := make([]EventInfo, 0, len(rows))
	for _, r := range rows {
		ev = append(ev, EventInfo{
			Time:    r.Time,
			Level:   r.Level,
			Source:  r.Source,
			Message: truncRunes(strings.TrimSpace(r.Msg), 300),
		})
	}
	return ev, ""
}
