package models

import (
	"os"
	"strconv"
	"strings"
)

// §9.6 量化自动适配：≥24G q8/fp16；≥12G q5_K_M；≥8G q4_K_M；不足退 fallbacks
// 并告知；探测失败 MUST 退 fallbacks（安全硬约束）。
//
// 显存探测 D 段面 = OCT_VRAM_GB 环境变量（未设/非法 → 探测失败）；真 GPU
// 探测随 M4 backend 对接（PROBLEMS 已登记）。量化档识别 = quant 字符串
// token 匹配（文档未定义变体标识规范，PROBLEMS 已登记）。

// quantTokens 档位 token（大写匹配），按「高精度优先」排序。
var quantTokens = []string{
	"FP16",
	"Q8",
	"Q5_K_M",
	"Q5",
	"Q4_K_M",
	"Q4",
}

// quantTierFor 三档映射（§9.6）：预算 → 允许的档位 token 集合。
// budget < 8 返回空集合（不足，退 fallbacks）。
func quantTierFor(budgetGB int) map[string]bool {
	switch {
	case budgetGB >= 24:
		return map[string]bool{"FP16": true, "Q8": true, "Q5_K_M": true, "Q5": true, "Q4_K_M": true, "Q4": true}
	case budgetGB >= 12:
		return map[string]bool{"Q5_K_M": true, "Q5": true, "Q4_K_M": true, "Q4": true}
	case budgetGB >= 8:
		return map[string]bool{"Q4_K_M": true, "Q4": true}
	default:
		return map[string]bool{}
	}
}

// quantTierOf 返回 quant 字符串命中的首个档位 token（无命中 → ""）。
func quantTierOf(quant string) string {
	up := strings.ToUpper(quant)
	for _, tok := range quantTokens {
		if strings.Contains(up, tok) {
			return tok
		}
	}
	return ""
}

// SelectQuant 在候选序（作者 default 模型 + fallbacks 链）里按预算选第一个
// 量化档允许且 minVramGB 不超预算的模型；无命中返回 nil（退 fallbacks/兜底）。
// 候选按声明序（default 在前，fallbacks 链随其后）。quant 未声明档位
// （无 token）的模型不参与档位筛选，仅按 minVramGB 判定。
func SelectQuant(budgetGB int, cands []*entry) *entry {
	allowed := quantTierFor(budgetGB)
	if len(allowed) == 0 {
		return nil // §9.6 不足（连 q4 档都放不下）：退 fallbacks
	}
	for _, e := range cands {
		if e == nil {
			continue
		}
		if e.minVramGB > budgetGB {
			continue
		}
		tier := quantTierOf(e.Quant)
		if tier == "" || allowed[tier] {
			return e
		}
	}
	return nil
}

// ProbeBudget 显存探测（§9.6）：解析 OCT_VRAM_GB；未设/非法 → (0, false)
// = 探测失败（MUST 退 fallbacks）。
func ProbeBudget() (int, bool) {
	v := strings.TrimSpace(os.Getenv("OCT_VRAM_GB"))
	if v == "" {
		return 0, false
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}
