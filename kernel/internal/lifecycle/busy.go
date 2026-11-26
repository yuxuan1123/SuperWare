package lifecycle

// busy 协议（§6.5 规则 1/2）：
// 规则 1：busy 期间豁免空闲回收与关闭策略（由 manager 巡检判定时查 busyUntil）。
// 规则 2：超 busyUntil 未退出 → 强制 ping（2s 超时）→ 无响应判僵死 Kill +
// E_BUSY_TIMEOUT；有响应则视为仍忙（宽限一轮）。
// 规则 3（E_BUSY_UNDECLARED 合规巡检）属 M1（M1 验收词含 busy 合规巡检）。

import (
	"context"
	"encoding/json"
	"time"

	"superware/kernel/internal/watch"
	"superware/kernel/pkg/protocol"
)

// busyParams 是 sdk.busy 请求参数（§6.5 样例）。
type busyParams struct {
	MaxBusyMs int64 `json:"maxBusyMs"`
}

// handleBusy 处理 sdk.busy（§6.5：maxBusyMs:0 退出 busy）。
func (p *Plugin) handleBusy(id json.RawMessage, params json.RawMessage) {
	var bp busyParams
	if err := json.Unmarshal(params, &bp); err != nil {
		p.respondMethodNotFound(id, "sdk.busy")
		return
	}
	if bp.MaxBusyMs > 0 {
		p.lastBusyMs = bp.MaxBusyMs
		p.fsm.Send(EvBusyDeclared, EventArg{
			BusyUntil: time.Now().Add(time.Duration(bp.MaxBusyMs) * time.Millisecond),
		})
		p.mgr.log.Infof("插件 %s 声明 busy（maxBusyMs=%d）", p.ID, bp.MaxBusyMs)
	} else {
		p.lastBusyMs = 0
		p.fsm.Send(EvBusyDeclared, EventArg{})
		p.mgr.log.Infof("插件 %s 退出 busy", p.ID)
	}
	if s := p.currentSession(); s != nil {
		_ = s.Respond(id, map[string]bool{"accepted": true}, nil)
	}
}

// handleEventEmit 处理 event.emit（§5.6.2：插件发射自定义事件，§5.7
// 事件帧由内核广播给宿主）。
func (p *Plugin) handleEventEmit(id json.RawMessage, params json.RawMessage) {
	var ep struct {
		Type string          `json:"type"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(params, &ep); err != nil || ep.Type == "" {
		p.respondMethodNotFound(id, "event.emit")
		return
	}
	p.mgr.emit(protocol.EventParams{
		Source: p.ID,
		Type:   ep.Type,
		Data:   ep.Data,
	})
	if s := p.currentSession(); s != nil {
		_ = s.Respond(id, map[string]bool{"emitted": true}, nil)
	}
}

// OnBusyExpired（fsm.Handler）：查活（§6.5 规则 2）。
// 返回 true 表示已 Kill（后续 EvExit 会到达）。
// 注意：本方法在 fsm goroutine 内执行，强 ping 阻塞至多 2s（文档语义）。
func (p *Plugin) OnBusyExpired() bool {
	s := p.currentSession()
	if s == nil || !s.Handshaken() {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), watch.StrongPingTimeout)
	res, err := s.Call(ctx, "ping", nil)
	cancel()
	if err == nil && res.Err == nil {
		// 有响应 → 仍忙，宽限一轮（§6.5 规则 2）。
		grace := p.lastBusyMs
		if grace <= 0 {
			grace = 60000 // 无记录时按 60s 兜底
		}
		go p.fsm.Send(EvBusyDeclared, EventArg{
			BusyUntil: time.Now().Add(time.Duration(grace) * time.Millisecond),
		})
		p.mgr.log.Warnf("插件 %s busy 超限但探活有响应，宽限一轮", p.ID)
		return false
	}
	// 无响应 → 判僵死 Kill + E_BUSY_TIMEOUT（§6.5 规则 2）。
	p.mgr.log.WarnFields(map[string]any{"pluginId": p.ID, "diag": "E_BUSY_TIMEOUT"},
		"插件 %s busy 超限且强 ping 无响应，强制终止", p.ID)
	p.kill()
	p.killDiag = "E_BUSY_TIMEOUT"
	return true
}
