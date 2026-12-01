package models

import "time"

// §9.6 handover 纯逻辑：窗口公式 / 显存账 / 模式判定。
// switch 编排状态机（phase 推进）在 lifecycle/models.go（文档外扩展，
// PROBLEMS 已登记）。

const (
	// HandoverBase 窗口基底（§9.6：base 10s）。
	HandoverBase = 10 * time.Second
	// HandoverCap 窗口硬上限（§9.6：防荒谬 coldStartMs 拉爆窗口）。
	HandoverCap = 300 * time.Second
	// HandoverModeOverlap 重叠切换：预算内新旧共存（§9.6）。
	HandoverModeOverlap = "overlap"
	// HandoverModeSerial 串行切换：显存未知/超预算（§9.6）。
	HandoverModeSerial = "serial"
)

// HandoverWindow 交接窗口 = max(base, coldStartMs+5s)，硬上限 300s（§9.6）。
func HandoverWindow(coldStartMs int64) time.Duration {
	w := time.Duration(coldStartMs)*time.Millisecond + 5*time.Second
	if w < HandoverBase {
		w = HandoverBase
	}
	if w > HandoverCap {
		w = HandoverCap
	}
	return w
}

// VramNeed 显存账（§9.6 开窗前算）：need = vram(from) + vram(target)。
func VramNeed(fromMinVramGB, toMinVramGB int) int {
	return fromMinVramGB + toMinVramGB
}

// HandoverMode 交接模式判定（§9.6）：OCT_VRAM_GB 未设（budget < 0）或
// need > budget → serial（显存未知不得猜测）；预算内 → overlap。
func HandoverMode(budgetGB, needGB int) string {
	if budgetGB < 0 || needGB > budgetGB {
		return HandoverModeSerial
	}
	return HandoverModeOverlap
}
