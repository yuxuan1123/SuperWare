package lifecycle

import (
	"testing"
	"time"
)

func TestBackoffDefaultSequence(t *testing.T) {
	b := NewBackoff()
	wantDelays := []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second}
	for i, want := range wantDelays {
		d, ok := b.Next()
		if !ok {
			t.Fatalf("第 %d 次崩溃应允许重启", i+1)
		}
		if d != want {
			t.Fatalf("第 %d 次退避 = %v, want %v", i+1, d, want)
		}
	}
	// 第 4 次：窗口内超限（§6.4 默认 60s 内最多 3 次）。
	if _, ok := b.Next(); ok {
		t.Fatal("窗口内第 4 次崩溃不应允许重启")
	}
}

func TestBackoffSlidingWindow(t *testing.T) {
	b := NewBackoff()
	base := time.Unix(1_000_000, 0)
	b.now = func() time.Time { return base }

	// 窗口内连崩 3 次后第 4 次拒绝。
	for i := 0; i < 3; i++ {
		if _, ok := b.Next(); !ok {
			t.Fatalf("第 %d 次应允许", i+1)
		}
	}
	if _, ok := b.Next(); ok {
		t.Fatal("第 4 次应拒绝")
	}
	// 时间滑出窗口：计数应清空，恢复允许（§6.4 滑动窗口防计数永不清零）。
	base = base.Add(61 * time.Second)
	d, ok := b.Next()
	if !ok {
		t.Fatal("滑出窗口后应恢复允许重启")
	}
	if d != 500*time.Millisecond {
		t.Fatalf("新窗口首次退避 = %v, want 500ms", d)
	}
}

func TestBackoffCapAtMax(t *testing.T) {
	b := NewBackoff()
	b.MaxRestarts = 10 // 拉高上限验证封顶
	b.Max = 30 * time.Second
	for i := 0; i < 9; i++ {
		d, ok := b.Next()
		if !ok {
			t.Fatalf("第 %d 次应允许", i+1)
		}
		if d > b.Max {
			t.Fatalf("退避 %v 超过上限 %v", d, b.Max)
		}
	}
	// 第 7 次起应为封顶 30s（500ms<<6 = 32s > 30s）。
	last, ok := b.Next()
	if !ok {
		t.Fatal("第 10 次应允许")
	}
	if last != 30*time.Second {
		t.Fatalf("封顶退避 = %v, want 30s", last)
	}
}

func TestBackoffDisabled(t *testing.T) {
	b := FromManifest(false, 3, 60000, 500, 30000)
	if _, ok := b.Next(); ok {
		t.Fatal("auto_restart=false 时不应允许重启")
	}
}

func TestBackoffFromManifest(t *testing.T) {
	b := FromManifest(true, 2, 10000, 100, 5000)
	if b.Window != 10*time.Second || b.MaxRestarts != 2 ||
		b.Base != 100*time.Millisecond || b.Max != 5*time.Second {
		t.Fatalf("manifest 配置未生效：%+v", b)
	}
}

func TestBackoffReset(t *testing.T) {
	b := NewBackoff()
	for i := 0; i < 3; i++ {
		_, _ = b.Next()
	}
	if _, ok := b.Next(); ok {
		t.Fatal("重置前应拒绝")
	}
	b.Reset()
	d, ok := b.Next()
	if !ok || d != 500*time.Millisecond {
		t.Fatalf("重置后应恢复首次退避 500ms，got ok=%v d=%v", ok, d)
	}
}
