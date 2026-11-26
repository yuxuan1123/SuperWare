package lifecycle

// §6.4 退避重启：滑动窗口 + 指数退避。
//
// 规则：auto_restart（默认 true）时，滑动窗口 max_restarts_window_ms（默认
// 60s）内最多 max_restarts（默认 3）次；退避 backoff_base_ms << attempt
// （默认 500/1000/2000…），上限 backoff_max_ms（默认 30s）。滑动窗口防止
// 「崩溃-重启」长跑导致计数永不清零。

import (
	"time"
)

// Backoff 是 §6.4 滑动窗口退避器。非并发安全：由插件调度循环独占使用。
type Backoff struct {
	Window      time.Duration // 滑动窗口（默认 60s）
	MaxRestarts int           // 窗口内最大重启次数（默认 3）
	Base        time.Duration // 退避基数（默认 500ms）
	Max         time.Duration // 退避上限（默认 30s）

	hits []time.Time
	now  func() time.Time // 测试注入时钟
}

// NewBackoff 返回默认参数退避器（§6.4 默认值）。
func NewBackoff() *Backoff {
	return &Backoff{
		Window:      60 * time.Second,
		MaxRestarts: 3,
		Base:        500 * time.Millisecond,
		Max:         30 * time.Second,
		now:         time.Now,
	}
}

// FromManifest 按 manifest.resilience 配置退避器（§7.2/§6.4）。
func FromManifest(autoRestart bool, maxRestarts int, windowMs, baseMs, maxMs int64) *Backoff {
	b := NewBackoff()
	if !autoRestart {
		b.MaxRestarts = 0 // 不重启
	}
	if maxRestarts >= 0 && maxRestarts != 3 {
		b.MaxRestarts = maxRestarts
	}
	if windowMs > 0 {
		b.Window = time.Duration(windowMs) * time.Millisecond
	}
	if baseMs > 0 {
		b.Base = time.Duration(baseMs) * time.Millisecond
	}
	if maxMs > 0 {
		b.Max = time.Duration(maxMs) * time.Millisecond
	}
	return b
}

// Next 记录一次崩溃并返回下次重启前的等待时长。
// ok=false 表示滑动窗口内已达上限，不应重启（§6.4）。
func (b *Backoff) Next() (delay time.Duration, ok bool) {
	if b.MaxRestarts <= 0 {
		return 0, false
	}
	now := b.now()
	cut := now.Add(-b.Window)
	// 修剪窗口外命中（滑动窗口防计数永不清零，§6.4）。
	keep := b.hits[:0]
	for _, h := range b.hits {
		if h.After(cut) {
			keep = append(keep, h)
		}
	}
	b.hits = keep
	if len(b.hits) >= b.MaxRestarts {
		return 0, false
	}
	b.hits = append(b.hits, now)
	attempt := len(b.hits) // 1-based
	delay = b.Base << (attempt - 1)
	if delay > b.Max {
		delay = b.Max
	}
	return delay, true
}

// Reset 清空窗口计数（如插件恢复稳定运行一段时间后，§6.4 语义延伸：
// 滑动窗口自然清空之外的主动复位，供 handover/手动重启场景）。
func (b *Backoff) Reset() {
	b.hits = nil
}

// WindowHits 返回当前窗口内崩溃次数（诊断/测试用）。
func (b *Backoff) WindowHits() int {
	cut := b.now().Add(-b.Window)
	n := 0
	for _, h := range b.hits {
		if h.After(cut) {
			n++
		}
	}
	return n
}
