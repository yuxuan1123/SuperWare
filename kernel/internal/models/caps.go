package models

import (
	"context"
	"fmt"
	"sync"

	"superware/kernel/internal/errs"
)

// Sem 是能力维度信号量（§9.6：capActive/capReserved，缺省 1；
// manifest 顶层 concurrency 按能力提升）。超出声明上限的调用在内核端
// 排队（已拍板：超调用方 request_timeout_ms 报 E_TIMEOUT，与 §7.3 一致）。
//
// 多插件提供同一 capability 时上限口径（文档外扩展，PROBLEMS 已登记）：
// 取各提供者声明的**最小值**——未声明提升的提供者维持缺省 1 的保护，
// min 保证并发数不超过任一提供者的声明上限。
type Sem struct {
	mu   sync.Mutex
	caps map[string]*capSem
}

// capSem 是单个能力维度的信号量状态。
type capSem struct {
	limit   int
	active  int
	waiters []*waiter // FIFO 队列（§9.6 排队语义）
}

// waiter 是排队中的一次获取。
type waiter struct {
	done chan struct{}
}

// NewSem 创建空信号量。
func NewSem() *Sem {
	return &Sem{caps: map[string]*capSem{}}
}

// SetLimits 全量设置各能力上限（Rebuild 时按聚合声明重算）。
// 未声明的能力从表中移除（下次 Acquire 按缺省 1）。低于 1 的值钳为 1。
func (s *Sem) SetLimits(limits map[string]int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := make(map[string]*capSem, len(limits))
	for cap, limit := range limits {
		if limit < 1 {
			limit = 1
		}
		next[cap] = &capSem{limit: limit}
	}
	// 已排队/活跃的能力若仍在表中，迁移 waiter 与 active（Rebuild 不丢排队）。
	for cap, cs := range s.caps {
		if n, ok := next[cap]; ok {
			n.active = cs.active
			n.waiters = cs.waiters
		}
	}
	s.caps = next
}

// Acquire 获取能力信号量：空闲立即返回；超上限进入 FIFO 队列，
// 排队等待直到持有者释放或 ctx 超时（E_TIMEOUT）。
func (s *Sem) Acquire(ctx context.Context, capability string) error {
	s.mu.Lock()
	cs := s.caps[capability]
	if cs == nil {
		cs = &capSem{limit: 1}
		s.caps[capability] = cs
	}
	if cs.active < cs.limit {
		cs.active++
		s.mu.Unlock()
		return nil
	}
	w := &waiter{done: make(chan struct{})}
	cs.waiters = append(cs.waiters, w)
	s.mu.Unlock()
	select {
	case <-w.done:
		return nil
	case <-ctx.Done():
		// 超时出队（仍在队列中则移除，防幽灵唤醒）。
		s.mu.Lock()
		for i, x := range cs.waiters {
			if x == w {
				cs.waiters = append(cs.waiters[:i], cs.waiters[i+1:]...)
				break
			}
		}
		s.mu.Unlock()
		return errs.Timeout(fmt.Sprintf("能力 %s 信号量排队超时（§9.6，超 request_timeout_ms 报 E_TIMEOUT）", capability))
	}
}

// Release 释放能力信号量并唤醒队首（FIFO）。
func (s *Sem) Release(capability string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cs := s.caps[capability]
	if cs == nil {
		return
	}
	if cs.active <= 0 {
		return
	}
	if len(cs.waiters) > 0 {
		// 唤醒队首：active 不变（名额直接移交）。
		w := cs.waiters[0]
		cs.waiters = cs.waiters[1:]
		close(w.done)
		return
	}
	cs.active--
}

// Limits 快照（capability → 上限，registry.capabilities.list 用）。
func (s *Sem) Limits() map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]int, len(s.caps))
	for cap, cs := range s.caps {
		out[cap] = cs.limit
	}
	return out
}

// Snapshot 信号量内部视图（测试/诊断用：capability → active 数）。
func (s *Sem) Snapshot() map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]int, len(s.caps))
	for cap, cs := range s.caps {
		out[cap] = cs.active
	}
	return out
}
