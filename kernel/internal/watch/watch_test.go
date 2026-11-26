package watch

import (
	"testing"
	"time"
)

func TestValidateHeartbeat(t *testing.T) {
	if err := ValidateHeartbeat(5000, 15000); err != nil {
		t.Fatalf("合法配置被拒：%v", err)
	}
	if err := ValidateHeartbeat(15000, 5000); err == nil {
		t.Fatal("timeout < interval 应报错（§7.3）")
	}
	if err := ValidateHeartbeat(0, 15000); err == nil {
		t.Fatal("interval=0 应报错")
	}
	if err := ValidateHeartbeat(5000, -1); err == nil {
		t.Fatal("timeout<0 应报错")
	}
}

func TestHeartbeatDefaults(t *testing.T) {
	interval, timeout, err := Heartbeat(0, 0)
	if err != nil {
		t.Fatalf("默认参数应合法：%v", err)
	}
	if interval != 5*time.Second || timeout != 15*time.Second {
		t.Fatalf("默认心跳 = %v/%v, want 5s/15s（§6.3）", interval, timeout)
	}
}

func TestTimedOut(t *testing.T) {
	now := time.Now()
	timeout := 15 * time.Second
	// 从未有过协议行：不判超时（握手超时走 startDeadline，§5.3）。
	if TimedOut(Liveness{}, now, timeout) {
		t.Fatal("无活性证据不应判心跳超时")
	}
	// 14s 前的行：未超时。
	if TimedOut(Liveness{LastLineAt: now.Add(-14 * time.Second)}, now, timeout) {
		t.Fatal("14s 无行不应超时")
	}
	// 16s 前的行：超时。
	if !TimedOut(Liveness{LastLineAt: now.Add(-16 * time.Second)}, now, timeout) {
		t.Fatal("16s 无行应判超时")
	}
	// 活性证据：任何成功协议行都算，不只看 pong（§6.3）。
	l := Liveness{
		LastLineAt: now.Add(-1 * time.Second),
		LastPongAt: now.Add(-30 * time.Second), // pong 很久没来，但 1s 前有成功行
	}
	if TimedOut(l, now, timeout) {
		t.Fatal("有成功协议行就不应超时（§6.3 活性证据）")
	}
}

func TestDuePing(t *testing.T) {
	now := time.Now()
	interval := 5 * time.Second
	// 从未 ping 过：应 ping。
	if !DuePing(Liveness{}, now, interval) {
		t.Fatal("首次应发 ping")
	}
	// 3s 前 ping 过：未到间隔。
	l := Liveness{LastPingSentAt: now.Add(-3 * time.Second)}
	if DuePing(l, now, interval) {
		t.Fatal("3s 前 ping 过不应再 ping")
	}
	// 5s 前 ping 过：到间隔。
	l = Liveness{LastPingSentAt: now.Add(-5 * time.Second)}
	if !DuePing(l, now, interval) {
		t.Fatal("5s 前 ping 过应再 ping")
	}
}

func TestDueRecycle(t *testing.T) {
	now := time.Now()
	// 未启用空闲回收。
	if DueRecycle(Liveness{LastActiveAt: now.Add(-time.Hour)}, now, time.Minute, false) {
		t.Fatal("idle_recycle=false 不应回收")
	}
	// 从未活跃。
	if DueRecycle(Liveness{}, now, time.Minute, true) {
		t.Fatal("从未活跃不应回收")
	}
	// maxIdle=0：不按空闲时长回收。
	if DueRecycle(Liveness{LastActiveAt: now.Add(-time.Hour)}, now, 0, true) {
		t.Fatal("max_idle_ms=0 不应回收")
	}
	// 空闲超限：回收。
	if !DueRecycle(Liveness{LastActiveAt: now.Add(-11 * time.Minute)}, now, 10*time.Minute, true) {
		t.Fatal("空闲 11 分钟超 maxIdle 10 分钟应回收")
	}
	// 空闲未超限。
	if DueRecycle(Liveness{LastActiveAt: now.Add(-9 * time.Minute)}, now, 10*time.Minute, true) {
		t.Fatal("空闲 9 分钟不应回收")
	}
}

func TestBusyExpired(t *testing.T) {
	now := time.Now()
	// 未声明 busy。
	if BusyExpired(time.Time{}, now) {
		t.Fatal("未声明 busy 不判超限")
	}
	// 未到期。
	if BusyExpired(now.Add(time.Second), now) {
		t.Fatal("busy 未到期不判超限")
	}
	// 已到期。
	if !BusyExpired(now.Add(-time.Second), now) {
		t.Fatal("超 busyUntil 应判超限")
	}
}
