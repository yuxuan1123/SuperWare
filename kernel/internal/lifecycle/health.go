package lifecycle

// health.go：巡检循环（从 manager.go 拆出，M3 A 段）。
// heartbeatRound（§6.3 心跳 + §6.5-2 busy 僵死 + §6.5-3 合规巡检）、
// sendPing（异步探活）、recycleRound（§6.3 空闲回收）。

import (
	"context"
	"fmt"
	"time"

	"superware/kernel/internal/watch"
)

// heartbeatRound 心跳巡检（§6.3：存活→Ping→握手超时判定；心跳 interval 5s/timeout 15s；
// busy 僵死判定 §6.5-2；draining 宽限期判定 §6.7）。
func (m *Manager) heartbeatRound(now time.Time) {
	m.mu.Lock()
	plugins := make([]*Plugin, 0, len(m.plugins))
	for _, p := range m.plugins {
		plugins = append(plugins, p)
	}
	m.mu.Unlock()
	for _, p := range plugins {
		snap := p.Snapshot()
		switch snap.State {
		case StateStarting:
			if now.After(snap.StartDeadline) {
				p.fsm.Send(EvTimeout, EventArg{})
			}
		case StateRunning:
			interval, timeout, err := watch.Heartbeat(
				p.Manifest.Heartbeat.IntervalMs, p.Manifest.Heartbeat.TimeoutMs)
			if err == nil {
				liv := watch.Liveness{
					LastLineAt:     snap.LastActiveAt, // §6.3：任何成功协议行都算活性证据
					LastPongAt:     snap.LastPongAt,
					LastPingSentAt: p.lastPingSent,
				}
				if watch.TimedOut(liv, now, timeout) {
					p.fsm.Send(EvPingTimeout, EventArg{Detail: fmt.Sprintf("%v 无协议行", timeout)})
					continue
				}
				if watch.DuePing(liv, now, interval) {
					p.lastPingSent = now
					p.sendPing()
				}
			}
			// busy 僵死判定（§6.5 规则 2）。
			if watch.BusyExpired(snap.BusyUntil, now) {
				p.fsm.Send(EvBusyExpired, EventArg{})
			}
			// busy 合规巡检（§6.5 规则 3：未声明 busy 的超长在途调用）。
			p.busyScan(now)
		case StateDraining:
			if now.After(snap.DrainDeadline) {
				p.fsm.Send(EvDrainTimeout, EventArg{})
			}
		}
	}
}

// sendPing 异步探活 ping（内核→插件，§5.6.2 ping 方向）。
func (p *Plugin) sendPing() {
	s := p.currentSession()
	if s == nil || !s.Handshaken() {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), watch.StrongPingTimeout)
		res, err := s.Call(ctx, "ping", nil)
		cancel()
		if err == nil && res.Err == nil {
			p.fsm.Send(EvActivity, EventArg{Pong: true})
		}
	}()
}

// recycleRound 空闲回收判定（§6.3：idle_recycle + stopPolicy + lastActiveAt；
// busy 期间豁免，§6.5 规则 1）。
func (m *Manager) recycleRound(now time.Time) {
	m.mu.Lock()
	plugins := make([]*Plugin, 0, len(m.plugins))
	for _, p := range m.plugins {
		plugins = append(plugins, p)
	}
	m.mu.Unlock()
	for _, p := range plugins {
		if p.State() != StateRunning {
			continue
		}
		snap := p.Snapshot()
		if !snap.BusyUntil.IsZero() {
			continue // §6.5 规则 1：busy 期间豁免空闲回收
		}
		if p.Manifest.Startup.KeepAlive {
			continue // startup.keep_alive 永驻
		}
		if p.Manifest.Recycle.BackgroundTasks {
			continue // §7.3：background_tasks:true 跳过空闲回收
		}
		maxIdle := p.Manifest.Recycle.MaxIdleMs
		if maxIdle <= 0 {
			// 未配置 max_idle_ms 时按 stopPolicy.idleMinutes（§7.2 defaults）。
			maxIdle = int64(p.Manifest.Defaults.StopPolicy.IdleMinutes) * 60 * 1000
		}
		liv := watch.Liveness{LastActiveAt: snap.LastActiveAt}
		if watch.DueRecycle(liv, now, time.Duration(maxIdle)*time.Millisecond, p.Manifest.IdleRecycle()) {
			p.fsm.Send(EvRecycle, EventArg{})
		}
	}
}
