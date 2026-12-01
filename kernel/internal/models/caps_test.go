package models

import (
	"context"
	"testing"
	"time"

	"superware/kernel/internal/errs"
	"superware/kernel/pkg/protocol"
)

// 判据（PLAN-M3 §4）：caps_test 全绿——声明提升 / 缺省 1 / 排队超时 E_TIMEOUT。
func TestSemAcquireRelease(t *testing.T) {
	s := NewSem()
	ctx := context.Background()
	if err := s.Acquire(ctx, "translate"); err != nil {
		t.Fatal(err)
	}
	// 缺省 1：第二次获取排队（用短超时验证阻塞行为）。
	shortCtx, cancel := context.WithTimeout(ctx, 30*time.Millisecond)
	defer cancel()
	if err := s.Acquire(shortCtx, "translate"); err == nil {
		t.Fatal("缺省 1 上限下第二获取应立即排队而非成功")
	}
	s.Release("translate")
	if err := s.Acquire(ctx, "translate"); err != nil {
		t.Fatalf("释放后应可获取: %v", err)
	}
}

func TestSemConcurrencyLift(t *testing.T) {
	s := NewSem()
	s.SetLimits(map[string]int{"translate": 2, "ocr": 0}) // ocr 未声明（钳 1）
	ctx := context.Background()
	if err := s.Acquire(ctx, "translate"); err != nil {
		t.Fatal(err)
	}
	if err := s.Acquire(ctx, "translate"); err != nil {
		t.Fatalf("声明 2 的第二次获取应成功: %v", err)
	}
	shortCtx, cancel := context.WithTimeout(ctx, 30*time.Millisecond)
	defer cancel()
	if err := s.Acquire(shortCtx, "translate"); err == nil {
		t.Fatal("第三次应排队超时")
	}
	// ocr 声明 0 → 钳 1。
	if err := s.Acquire(ctx, "ocr"); err != nil {
		t.Fatal(err)
	}
	s2Ctx, cancel2 := context.WithTimeout(ctx, 30*time.Millisecond)
	defer cancel2()
	if err := s.Acquire(s2Ctx, "ocr"); err == nil {
		t.Fatal("ocr 上限应钳为 1")
	}
}

func TestSemQueueFifo(t *testing.T) {
	s := NewSem()
	s.SetLimits(map[string]int{"translate": 1})
	ctx := context.Background()
	if err := s.Acquire(ctx, "translate"); err != nil {
		t.Fatal(err)
	}
	got := make(chan int, 3)
	go func() {
		if err := s.Acquire(ctx, "translate"); err != nil {
			t.Errorf("waiter2: %v", err)
			return
		}
		got <- 2
		s.Release("translate")
	}()
	time.Sleep(10 * time.Millisecond)
	go func() {
		if err := s.Acquire(ctx, "translate"); err != nil {
			t.Errorf("waiter3: %v", err)
			return
		}
		got <- 3
		s.Release("translate")
	}()
	// 释放后 waiter2 先唤醒。
	s.Release("translate")
	if n := <-got; n != 2 {
		t.Fatalf("FIFO 序错：先唤醒 %d（应 2）", n)
	}
	if n := <-got; n != 3 {
		t.Fatalf("FIFO 序错：次唤醒 %d（应 3）", n)
	}
}

func TestSemTimeoutErrorCode(t *testing.T) {
	s := NewSem()
	ctx := context.Background()
	_ = s.Acquire(ctx, "translate")
	shortCtx, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	err := s.Acquire(shortCtx, "translate")
	if err == nil {
		t.Fatal("应超时")
	}
	if !isErrTimeout(err) {
		t.Fatalf("排队超时应为 E_TIMEOUT（§7.3 一致），got %v", err)
	}
	// 超时出队后释放不应唤醒幽灵。
	s.Release("translate")
	ctx2 := context.Background()
	if err := s.Acquire(ctx2, "translate"); err != nil {
		t.Fatalf("超时出队后应可正常获取: %v", err)
	}
}

func isErrTimeout(err error) bool {
	if e, ok := err.(*errs.Error); ok {
		return e.Code == protocol.CodeETimeout
	}
	return false
}
