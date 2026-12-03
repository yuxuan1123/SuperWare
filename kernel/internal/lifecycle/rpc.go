package lifecycle

// rpc.go：RPC 路由与调用（从 manager.go/plugin.go 拆出，M3 A 段）。
// manager 侧：Start/Stop/CallPlugin/ensureRunning；plugin 侧：会话回调、
// 插件→内核请求分派、Call 与 respondMethodNotFound。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"superware/kernel/internal/errs"
	"superware/kernel/internal/transport"
	"superware/kernel/pkg/protocol"
)

// Start 拉起插件（plugin.start，§5.6）。
func (m *Manager) Start(id string) *errs.Error {
	p := m.get(id)
	if p == nil {
		return errs.PluginMissing(id)
	}
	switch p.State() {
	case StateRegistered, StateStopped, StateIdle:
		m.startPlugin(p)
		return nil
	case StateStarting, StateRunning, StateDraining:
		return errs.PluginState(id, p.State().String())
	}
	return nil
}

// Stop 优雅停止（plugin.stop，§5.6；§6.7 关闭阶梯）。
func (m *Manager) Stop(id string) *errs.Error {
	p := m.get(id)
	if p == nil {
		return errs.PluginMissing(id)
	}
	switch p.State() {
	case StateRunning:
		p.fsm.Send(EvStop, EventArg{})
		return nil
	default:
		return errs.PluginState(id, p.State().String())
	}
}

// CallPlugin 路由业务调用（§5.6.2 <functions[].method> 经 plugin.call）。
func (m *Manager) CallPlugin(pluginID, method string, params json.RawMessage,
	timeoutMs int64) (json.RawMessage, *errs.Error) {
	p := m.get(pluginID)
	if p == nil {
		return nil, errs.PluginMissing(pluginID)
	}
	switch p.State() {
	case StateRunning:
		// 可调用。
	default:
		// P1（E 段验收后）：lazy 插件按需拉起（§7.3「首次调用/触发才拉起」+
		// §5.8 E_PLUGIN_DOWN 处置「按需拉起」）；disabled 不拉起；
		// always/prewarm 非 running 维持现状（直接 E_PLUGIN_DOWN）。
		if p.Manifest.LoadMode != "lazy" {
			return nil, errs.PluginDown(pluginID)
		}
		if err := m.ensureRunning(p); err != nil {
			return nil, err
		}
	}
	if timeoutMs <= 0 {
		timeoutMs = p.Manifest.RequestTimeoutMs()
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeoutMs)*time.Millisecond)
	defer cancel()
	res, err := p.Call(ctx, method, params)
	if err != nil {
		if ctx.Err() != nil {
			return nil, errs.Timeout(fmt.Sprintf("plugin.call %s/%s 超时", pluginID, method))
		}
		return nil, errs.Crashed(pluginID)
	}
	if res.Err != nil {
		diag := diagOrEmpty(res.Err)
		// §5.8 L591：插件错误只允许 -32003/-32004 家族 + data.pluginCode。
		// diag 在单源且 code↔diag 匹配时透传；否则兜底包装（外来输入不得
		// panic，缺 diag 补 E_PLUGIN_STATE）。
		if c, ok := protocol.CodeByDiag[diag]; ok && (res.Err.Code == 0 || res.Err.Code == c) {
			if res.Err.Code == 0 {
				res.Err.Code = c
			}
			return nil, errs.New(res.Err.Code, diag, res.Err.Message)
		}
		return nil, errs.PluginError(res.Err.Code, res.Err.Message)
	}
	return res.Result, nil
}

// ensureRunning：lazy 插件按需拉起并等待 running（§7.3 首次调用/触发才拉起）。
// 复用 startPlugin（spawn + §6.4 退避自动重拉，codeDeps 走 Plan/就绪检查）；
// 等待超时或拉不起来返回 E_PLUGIN_DOWN（§5.8 处置「按需拉起」未果）。
// 并发多路调用重复拉起无害：EvStart 在非等待态被状态机拒绝（illegal 计数），
// 各调用方各自等待 running。
//
// 启动预算（H 段验收修正，PROBLEMS 登记）：等待窗口对齐 §5.3 握手超时
// startTimeout + §6.4 一轮退避重拉余量（Base + 第二个握手窗口 + 1s），
// 不再复用 request_timeout_ms——那是业务调用超时，语义不适用启动等待。
// 历史实现以 conv.md2docx 的 3s 业务窗口等 5s 握手窗口：race 高负载下
// spawn 变慢落入 3~5s 区间时，fsm 正常转 running、此处却已误报
// E_PLUGIN_DOWN（TestConversionConvert flaky 根因）。
func (m *Manager) ensureRunning(p *Plugin) *errs.Error {
	m.startPlugin(p)
	budget := p.fsm.StartTimeout()*2 + p.backoff.Base + time.Second
	deadline := time.Now().Add(budget)
	for time.Now().Before(deadline) {
		if p.State() == StateRunning {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return errs.PluginDown(p.ID)
}

// diagOrEmpty 提取诊断码（无则空串；用于透传插件错误，§5.8）。
func diagOrEmpty(e *protocol.RPCError) string {
	if e.Data != nil {
		return e.Data.Diag
	}
	return ""
}

// ---- transport.Sink 会话回调（§5.2/§5.3）----

// OnSessionHandshake（transport.Sink）：握手成功 → fsm。
func (p *Plugin) OnSessionHandshake(_ []string) {
	p.fsm.Send(EvHandshake, EventArg{})
}

// OnHandshakeRejected：token/版本不符 → 终止 + 记安全事件（§5.3），不重试。
func (p *Plugin) OnHandshakeRejected(reason string) {
	p.mgr.log.WarnFields(map[string]any{
		"pluginId": p.ID, "diag": "E_HANDSHAKE_REJECTED", "security": true,
	}, "插件 %s 握手被拒：%s（安全事件）", p.ID, reason)
	// M4 A 段：终止点同步审计，不依赖 OnCrash 的 killDiag 消费链（wrongtoken
	// flaky 根因：EvExit 在 stopped 态被 fsm 吸收 → OnCrash 不触发 → 审计
	// 永久丢失，harness 15s 轮询落空）。
	p.audit("E_HANDSHAKE_REJECTED", reason)
	p.kill()
	p.killDiag = "E_HANDSHAKE_REJECTED"
	p.killDiagAudited = true
}

// OnPluginRequest：插件→内核请求（§5.6.2）。
func (p *Plugin) OnPluginRequest(id json.RawMessage, method string, params json.RawMessage) {
	switch method {
	case "sdk.busy":
		p.handleBusy(id, params)
	case "event.emit":
		p.handleEventEmit(id, params)
	case "$/stream.open":
		// M4 C 段扩展（文档外扩展，PROBLEMS 登记）：插件主动开流。
		// 响应 pipeName = A 端插件连接名（SDK 自连）；hostPipe = B 端
		// 宿主连接名（插件转告宿主，大文件产物回传链路）。
		var so struct {
			Kind string `json:"kind"`
		}
		_ = json.Unmarshal(params, &so)
		info, e := p.mgr.OpenPluginStream(p.ID, so.Kind)
		p.respondGate(id, info, e)
	default:
		if strings.HasPrefix(method, "gate.") {
			// 文档外扩展（M4 D 段，PROBLEMS 登记）：gate.* 处理投 worker，
			// 不得阻塞会话读循环。§6.3 心跳以「任何协议行」为活性证据，
			// 而 gate.execute_command 等长请求（soffice 转换可达数十秒）若
			// 同步执行会占死读循环，插件 pong 无法被读到 → 心跳误判超时
			// 误杀插件（doc-convert docx→pdf 实测复现）。响应经
			// session.Respond 写出（写锁串行、失败静默），id 匹配使乱序无害。
			go p.handleGate(id, method, params)
			return
		}
		if strings.HasPrefix(method, "registry.") {
			// 文档外扩展（M4 E 段，PROBLEMS 登记）：插件面 registry.*
			// 分派（§11.4 channel.call / conversion-gateway 图视图）。
			// 与 gate.* 同口径投 worker：registry.call 跨插件调用耗时
			// 可达分钟级（graph 多跳 doc 链），同步执行会占死读循环
			// → 心跳误杀（D 段 gate.* 同根因，§6.3 活性证据）。
			go p.handleRegistryRequest(id, method, params)
			return
		}
		p.respondMethodNotFound(id, method)
	}
}

// OnNotification：插件发来的通知（M0：记录即可）。
func (p *Plugin) OnNotification(method string, _ json.RawMessage) {
	p.mgr.log.Infof("插件 %s 通知 %s", p.ID, method)
}

// respondMethodNotFound 回 -32601（§5.8）。
func (p *Plugin) respondMethodNotFound(id json.RawMessage, method string) {
	if s := p.currentSession(); s != nil {
		_ = s.Respond(id, nil, errMethodNotFound(method))
	}
}

// Call 内核→插件业务调用（经 plugin.call 路由，§5.6.2 <functions[].method>）。
func (p *Plugin) Call(ctx context.Context, method string, params json.RawMessage) (transport.CallResult, error) {
	s := p.currentSession()
	if s == nil {
		return transport.CallResult{}, errPluginDown(p.ID)
	}
	if p.reject.Load() {
		return transport.CallResult{}, errPluginState(p.ID, p.State().String())
	}
	p.inflight.Add(1)
	defer p.inflight.Add(-1)
	// §6.5-3 合规巡检：记录在途起始时间（busy 巡检读此表）。
	seq := p.callSeq.Add(1)
	p.inflightMu.Lock()
	p.inflightStart[seq] = inflightCall{Method: method, Start: time.Now()}
	p.inflightMu.Unlock()
	defer func() {
		p.inflightMu.Lock()
		delete(p.inflightStart, seq)
		p.inflightMu.Unlock()
	}()
	var rawParams any
	if len(params) > 0 {
		rawParams = json.RawMessage(params)
	}
	res, err := s.Call(ctx, method, rawParams)
	return res, err
}
