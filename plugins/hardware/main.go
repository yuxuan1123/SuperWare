// hardware：硬件信息 app 插件（§16.1，M5 段 D 迁移）。
//
// 方法（§16.1）：overview（OS/主机名/开机时长）、cpu、memory、disk、gpu、
// events（最近 N 条系统报错日志）、snapshot（一次性全量，面板首屏）。
//
// 平台分支收敛在一处：collectHost 按构建标签分 windows / 其他两份实现，
// 业务 handler 不感知平台。Windows 侧 OS/CPU/内存/磁盘/GPU 走 x/sys/windows
// 原生 API；系统报错日志经 gate.execute_command 调 powershell 采集（声明
// execute_command，受授权与审计约束）；整份快照 3s 内缓存，避免逐方法重复采集。
package main

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	sdk "superware/sdk/go"
)

type OSInfo struct {
	Name      string `json:"name"`
	Version   string `json:"version"`
	Build     string `json:"build,omitempty"`
	Hostname  string `json:"hostname"`
	Arch      string `json:"arch"`
	UptimeSec int64  `json:"uptimeSec"`
}

type CPUInfo struct {
	Model        string  `json:"model"`
	Cores        int     `json:"cores"`
	Logical      int     `json:"logical"`
	UsagePercent float64 `json:"usagePercent"`
}

type MemInfo struct {
	TotalBytes  int64   `json:"totalBytes"`
	UsedBytes   int64   `json:"usedBytes"`
	FreeBytes   int64   `json:"freeBytes"`
	UsedPercent float64 `json:"usedPercent"`
}

type DiskInfo struct {
	Mount       string  `json:"mount"`
	TotalBytes  int64   `json:"totalBytes"`
	FreeBytes   int64   `json:"freeBytes"`
	UsedPercent float64 `json:"usedPercent"`
}

type GPUInfo struct {
	Name        string `json:"name"`
	MemoryBytes int64  `json:"memoryBytes"`
}

type EventInfo struct {
	Time    string `json:"time"`
	Level   string `json:"level"`
	Source  string `json:"source"`
	Message string `json:"message"`
}

type Snapshot struct {
	OS        OSInfo      `json:"os"`
	CPU       CPUInfo     `json:"cpu"`
	Memory    MemInfo     `json:"memory"`
	Disks     []DiskInfo  `json:"disks"`
	GPU       []GPUInfo   `json:"gpu"`
	Events    []EventInfo `json:"events"`
	Warnings  []string    `json:"warnings,omitempty"`
	Collected string      `json:"collectedAt"`
}

var cache struct {
	mu   sync.Mutex
	at   time.Time
	snap *Snapshot
}

const cacheTTL = 3 * time.Second

func getSnapshot(ch *sdk.Channel) (*Snapshot, error) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.snap != nil && time.Since(cache.at) < cacheTTL {
		return cache.snap, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	s, err := collectHost(ctx, ch)
	if err != nil {
		return nil, err
	}
	s.Collected = time.Now().Format(time.RFC3339)
	cache.snap, cache.at = s, time.Now()
	return s, nil
}

func main() {
	sdk.Main(map[string]sdk.Handler{
		"overview": handleOverview,
		"cpu":      handleCPU,
		"memory":   handleMemory,
		"disk":     handleDisk,
		"gpu":      handleGPU,
		"events":   handleEvents,
		"snapshot": handleSnapshot,
	}, sdk.MainOpts{})
}

func handleOverview(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	s, err := getSnapshot(ch)
	if err != nil {
		return nil, err
	}
	return s.OS, nil
}

func handleCPU(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	s, err := getSnapshot(ch)
	if err != nil {
		return nil, err
	}
	return s.CPU, nil
}

func handleMemory(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	s, err := getSnapshot(ch)
	if err != nil {
		return nil, err
	}
	return s.Memory, nil
}

func handleDisk(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	s, err := getSnapshot(ch)
	if err != nil {
		return nil, err
	}
	return map[string]any{"disks": s.Disks}, nil
}

func handleGPU(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	s, err := getSnapshot(ch)
	if err != nil {
		return nil, err
	}
	return map[string]any{"gpu": s.GPU}, nil
}

func handleEvents(params json.RawMessage, ch *sdk.Channel) (any, error) {
	var q struct {
		Limit int `json:"limit"`
	}
	_ = json.Unmarshal(params, &q)
	s, err := getSnapshot(ch)
	if err != nil {
		return nil, err
	}
	ev := s.Events
	if q.Limit > 0 && q.Limit < len(ev) {
		ev = ev[:q.Limit]
	}
	return map[string]any{"events": ev, "total": len(s.Events)}, nil
}

func handleSnapshot(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	return getSnapshot(ch)
}

func pct(used, total int64) float64 {
	if total <= 0 {
		return 0
	}
	return float64(used) * 100 / float64(total)
}

func truncRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}
