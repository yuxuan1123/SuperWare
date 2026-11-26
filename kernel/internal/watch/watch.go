// Package watch 实现 §6.3 巡检的判定逻辑（周期常量 + 心跳超时判定 + 配置校验）。
//
// ticker 的循环由 lifecycle.Manager 持有；本包提供纯逻辑判定器（可单测）。
package watch

import (
	"fmt"
	"time"
)

// §6.3 巡检周期。
const (
	// HeartTick：heartTicker 1s（进程存活 → Ping → 握手超时判定）。
	HeartTick = time.Second
	// RecycleTick：recycleTicker 10s（空闲回收判定）。
	RecycleTick = 10 * time.Second
)

// 心跳默认值（§6.3：interval 5s、timeout 15s，manifest 可配）。
const (
	DefaultInterval = 5 * time.Second
	DefaultTimeout  = 15 * time.Second
)

// StrongPingTimeout 是 busy 僵死判定时的强 ping 超时（§6.5 规则 2：2s）。
const StrongPingTimeout = 2 * time.Second

// ValidateHeartbeat 校验 heartbeat 约束（§7.3：timeout ≥ interval，
// 否则 manifest 校验失败）。
func ValidateHeartbeat(intervalMs, timeoutMs int64) error {
	if intervalMs <= 0 || timeoutMs <= 0 {
		return fmt.Errorf("watch: heartbeat interval/timeout 必须为正（%d/%d）", intervalMs, timeoutMs)
	}
	if timeoutMs < intervalMs {
		return fmt.Errorf("watch: heartbeat.timeout_ms(%d) 必须 ≥ interval_ms(%d)（§7.3）", timeoutMs, intervalMs)
	}
	return nil
}

// Heartbeat 返回 manifest 可配的心跳参数（§7.2 heartbeat 字段，缺省用默认值）。
func Heartbeat(intervalMs, timeoutMs int64) (interval, timeout time.Duration, err error) {
	if intervalMs == 0 {
		intervalMs = int64(DefaultInterval / time.Millisecond)
	}
	if timeoutMs == 0 {
		timeoutMs = int64(DefaultTimeout / time.Millisecond)
	}
	if err := ValidateHeartbeat(intervalMs, timeoutMs); err != nil {
		return 0, 0, err
	}
	return time.Duration(intervalMs) * time.Millisecond,
		time.Duration(timeoutMs) * time.Millisecond, nil
}

// Liveness 是插件活性证据（§6.3：任何成功读到的协议行都算活性证据，不只 pong）。
type Liveness struct {
	// LastLineAt：最后一条成功读到的协议行时间（心跳超时依据，§6.3）。
	LastLineAt time.Time
	// LastActiveAt：最后活跃时间（§6.2 lastActiveAt 修饰字段；空闲回收依据）。
	LastActiveAt time.Time
	// LastPongAt：最后一次 pong 时间（仅参考，不作为超时依据）。
	LastPongAt time.Time
	// LastPingSentAt：内核最后一次发出 ping 的时间（调度用）。
	LastPingSentAt time.Time
}

// TimedOut 判定心跳超时（§6.3：interval 5s、timeout 15s）。
// 以「任何成功协议行」为活性证据；从未有过行（握手前）不判超时——
// 握手超时由 startDeadline 判定（§5.3/§6.2 evTimeout）。
func TimedOut(l Liveness, now time.Time, timeout time.Duration) bool {
	if l.LastLineAt.IsZero() {
		return false
	}
	return now.Sub(l.LastLineAt) > timeout
}

// DuePing 判定是否该发下一次探活 ping（§6.3：间隔 interval）。
func DuePing(l Liveness, now time.Time, interval time.Duration) bool {
	if l.LastPingSentAt.IsZero() {
		return true
	}
	return now.Sub(l.LastPingSentAt) >= interval
}

// DueRecycle 判定空闲回收（§6.3：idle_recycle + stopPolicy + lastActiveAt）。
// maxIdle = 0 表示不按空闲时长回收（仅按 stopPolicy 语义，由 manager 组合）。
func DueRecycle(l Liveness, now time.Time, maxIdle time.Duration, idleRecycle bool) bool {
	if !idleRecycle {
		return false
	}
	if l.LastActiveAt.IsZero() {
		return false // 从未活跃不回收（交给心跳/握手判定）
	}
	if maxIdle <= 0 {
		return false
	}
	return now.Sub(l.LastActiveAt) >= maxIdle
}

// BusyExpired 判定 busy 僵死窗口（§6.5 规则 2：超 busyUntil 未退出）。
func BusyExpired(busyUntil, now time.Time) bool {
	return !busyUntil.IsZero() && now.After(busyUntil)
}
