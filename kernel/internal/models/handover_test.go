package models

import (
	"testing"
	"time"
)

// 判据（PLAN-M3 §4）：窗口 max(base, coldStart+5s) / 300s 硬上限 / 显存账三格
// （预算内 overlap、超预算 serial、OCT_VRAM_GB 未设 serial）。
func TestHandoverWindow(t *testing.T) {
	cases := []struct {
		name string
		cold int64
		want time.Duration
	}{
		{"基底下限", 0, 10 * time.Second},
		{"基底下限 4.9s", 4900, 10 * time.Second},
		{"公式生效", 15000, 20 * time.Second},
		{"公式 5001ms", 5001, 10*time.Second + 1*time.Millisecond},
		{"硬上限", 1_000_000, 300 * time.Second},
		{"硬上限边界未截断", 294999, 299999 * time.Millisecond},
		{"硬上限恰触", 295000, 300 * time.Second},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := HandoverWindow(c.cold); got != c.want {
				t.Fatalf("coldStartMs=%d → %v（应 %v）", c.cold, got, c.want)
			}
		})
	}
}

func TestVramNeed(t *testing.T) {
	if got := VramNeed(6, 4); got != 10 {
		t.Fatalf("need = %d（应 10）", got)
	}
	if got := VramNeed(0, 0); got != 0 {
		t.Fatalf("need = %d（应 0）", got)
	}
}

func TestHandoverMode(t *testing.T) {
	cases := []struct {
		name   string
		budget int // -1 = OCT_VRAM_GB 未设
		need   int
		want   string
	}{
		{"预算内 overlap", 24, 10, HandoverModeOverlap},
		{"预算恰等 overlap", 10, 10, HandoverModeOverlap},
		{"超预算 serial", 8, 10, HandoverModeSerial},
		{"未设 serial", -1, 0, HandoverModeSerial},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := HandoverMode(c.budget, c.need); got != c.want {
				t.Fatalf("budget=%d need=%d → %s（应 %s）", c.budget, c.need, got, c.want)
			}
		})
	}
}
