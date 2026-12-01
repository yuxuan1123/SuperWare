package models

import "testing"

func mkEntry(id, quant string, vram int, cold int64) *entry {
	return &entry{
		Entry: Entry{
			ID: id, Quant: quant, Capability: "translate",
		},
		minVramGB:   vram,
		coldStartMs: cold,
	}
}

// 判据（PLAN-M3 §4）：24/12/8 三档映射 + 不足退 fallbacks + 探测失败退 fallbacks。
func TestQuantTierFor(t *testing.T) {
	expect := func(budget int, want ...string) {
		t.Helper()
		allowed := quantTierFor(budget)
		for _, w := range want {
			if !allowed[w] {
				t.Fatalf("budget=%d 应允许 %s", budget, w)
			}
		}
		for _, tok := range quantTokens {
			hit := false
			for _, w := range want {
				if tok == w {
					hit = true
				}
			}
			if allowed[tok] != hit {
				t.Fatalf("budget=%d 对 %s 的允许性 = %v（应 %v）", budget, tok, allowed[tok], hit)
			}
		}
	}
	expect(24, "FP16", "Q8", "Q5_K_M", "Q5", "Q4_K_M", "Q4")
	expect(16, "Q5_K_M", "Q5", "Q4_K_M", "Q4")
	expect(12, "Q5_K_M", "Q5", "Q4_K_M", "Q4")
	expect(8, "Q4_K_M", "Q4")
	expect(7) // 不足：空集合
}

func TestSelectQuant(t *testing.T) {
	cands := []*entry{
		mkEntry("m-q8", "q8_0", 20, 100),     // 首候选 q8 需 20G
		mkEntry("m-q5", "q5_K_M", 10, 100),   // q5 需 10G
		mkEntry("m-q4", "q4_K_M", 6, 100),    // q4 需 6G
		mkEntry("m-unk", "custom", 1, 100),   // 无档位 token
		mkEntry("m-big-q4", "q4_K_M", 30, 0), // q4 但超预算
	}
	// ≥24G：允许全档，选首候选 q8。
	if got := SelectQuant(24, cands); got == nil || got.ID != "m-q8" {
		t.Fatalf("24G 应选 m-q8，got %+v", got)
	}
	// ≥12G：q8 不允许（且 20G 超 12），选 m-q5。
	if got := SelectQuant(12, cands); got == nil || got.ID != "m-q5" {
		t.Fatalf("12G 应选 m-q5，got %+v", got)
	}
	// ≥8G：选 m-q4。
	if got := SelectQuant(8, cands); got == nil || got.ID != "m-q4" {
		t.Fatalf("8G 应选 m-q4，got %+v", got)
	}
	// 不足（<8）：无命中 → nil（退 fallbacks/兜底）。
	if got := SelectQuant(7, cands); got != nil {
		t.Fatalf("7G 应无命中（不足退 fallbacks），got %+v", got)
	}
	// 档位允许但候选全超 minVramGB：nil。
	if got := SelectQuant(9, []*entry{mkEntry("m-q5", "q5_K_M", 10, 0)}); got != nil {
		t.Fatalf("候选超预算应无命中，got %+v", got)
	}
}

func TestProbeBudget(t *testing.T) {
	t.Setenv("OCT_VRAM_GB", "")
	if _, ok := ProbeBudget(); ok {
		t.Fatal("未设应探测失败")
	}
	t.Setenv("OCT_VRAM_GB", "24")
	if n, ok := ProbeBudget(); !ok || n != 24 {
		t.Fatalf("24 应解析成功: %d %v", n, ok)
	}
	t.Setenv("OCT_VRAM_GB", "abc")
	if _, ok := ProbeBudget(); ok {
		t.Fatal("非法值应探测失败")
	}
	t.Setenv("OCT_VRAM_GB", "-1")
	if _, ok := ProbeBudget(); ok {
		t.Fatal("负值应探测失败")
	}
}
