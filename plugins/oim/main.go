// oim：OCT 输入法（§16.1 app/Go，M5 段 F 迁移）。
//
// 链路：TSF DLL ⇄ oimd broker(librime) ⇄ 本插件 TCP 桥 ⇄ 宿主面板。
//
// 通道语义（判据 4）：
//   - 下行：插件函数 → broker JSON-lines RPC（{"id","method","params"} →
//     {"id","result"|"error"}）；
//   - 上行：broker 主动推送 {"event","data"} → 插件记录环形缓冲并
//     ch.Emit("oim.event", ...) 广播给宿主（上行事件广播）；
//   - 仅允许回环地址（127.0.0.1 / ::1 / localhost），拒绝任意远程地址；
//   - 权限面最小：permissions=[]（无 gate 调用；TCP 桥是 §16.1 明示的
//     oimd 本地桥接通道，不是 gate.net_request 外网通道，不建其他通道）。
//
// 未验项：本机无真实 TSF DLL / librime oimd，语义由测试内 mock broker 承载
// （docs/PROBLEMS.md 登记）。
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	sdk "superware/sdk/go"
)

const (
	defaultBrokerAddr = "127.0.0.1:17800"
	maxEventRing      = 20
)

func paramErr(msg string) *sdk.Error {
	return &sdk.Error{Code: -32602, Message: msg, Data: &sdk.ErrorData{Diag: "E_INVALID_PARAMS"}}
}

func pluginErr(msg string) *sdk.Error {
	return &sdk.Error{Code: -32004, Message: msg, Data: &sdk.ErrorData{Diag: "E_PLUGIN_STATE"}}
}

type brokerErr struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type brokerResponse struct {
	ID     int64           `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *brokerErr      `json:"error"`
}

type brokerEvent struct {
	Event string          `json:"event"`
	Data  json.RawMessage `json:"data"`
	TS    int64           `json:"ts"`
}

type bridge struct {
	ch *sdk.Channel

	mu        sync.Mutex
	conn      net.Conn
	addr      string
	writeMu   sync.Mutex
	seq       int64
	pending   map[int64]chan brokerResponse
	lastErr   string
	events    []map[string]any
	connected bool
}

var (
	brOnce sync.Once
	br     *bridge
)

func getBridge(ch *sdk.Channel) *bridge {
	brOnce.Do(func() { br = &bridge{ch: ch, pending: map[int64]chan brokerResponse{}} })
	return br
}

func dataDir(ch *sdk.Channel) string {
	d := ch.DataDir()
	if d == "" || d == "." {
		d = "data"
	}
	_ = os.MkdirAll(d, 0o755)
	return d
}

func configPath(ch *sdk.Channel) string { return filepath.Join(dataDir(ch), "oim.json") }

type oimConfig struct {
	BrokerAddr string `json:"brokerAddr"`
}

func loadAddr(ch *sdk.Channel) string {
	addr := ""
	if b, err := os.ReadFile(configPath(ch)); err == nil {
		var c oimConfig
		if json.Unmarshal(b, &c) == nil {
			addr = strings.TrimSpace(c.BrokerAddr)
		}
	}
	if addr == "" {
		addr = strings.TrimSpace(os.Getenv("OIM_BROKER_ADDR"))
	}
	if addr == "" {
		addr = defaultBrokerAddr
	}
	return addr
}

// isLoopbackAddr 只允许回环主机（TCP 桥不外连）。
func isLoopbackAddr(addr string) bool {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || port == "" {
		return false
	}
	switch strings.ToLower(host) {
	case "127.0.0.1", "localhost", "::1":
		return true
	}
	return false
}

// connect 建立到 broker 的 TCP 连接并启动读循环。
func (b *bridge) connect(addr string) error {
	if !isLoopbackAddr(addr) {
		return paramErr("broker 地址仅允许回环（127.0.0.1 / localhost / ::1）")
	}
	b.mu.Lock()
	if b.connected && b.addr == addr && b.conn != nil {
		b.mu.Unlock()
		return nil
	}
	old := b.conn
	b.conn = nil
	b.connected = false
	b.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	conn, err := net.DialTimeout("tcp", addr, 3*time.Second)
	if err != nil {
		b.mu.Lock()
		b.lastErr = "连接 broker 失败: " + err.Error()
		b.mu.Unlock()
		return pluginErr("oimd broker 未连接（" + addr + "）: " + err.Error())
	}
	b.mu.Lock()
	b.conn = conn
	b.addr = addr
	b.connected = true
	b.lastErr = ""
	b.mu.Unlock()
	go b.readLoop(conn)
	return nil
}

func (b *bridge) disconnect() {
	b.mu.Lock()
	conn := b.conn
	b.conn = nil
	b.connected = false
	b.mu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
	b.mu.Lock()
	for id, ch := range b.pending {
		delete(b.pending, id)
		// 非阻塞唤醒等待方（不 close：读循环可能同时持有该 channel）。
		select {
		case ch <- brokerResponse{ID: id, Error: &brokerErr{Code: -32004, Message: "oimd broker 连接已断开"}}:
		default:
		}
	}
	b.mu.Unlock()
}

// readLoop 读 broker 行：有 id 的响应投递 pending；有 event 的上行事件入环
// 并广播 oim.event。
func (b *bridge) readLoop(conn net.Conn) {
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var probe map[string]json.RawMessage
		if json.Unmarshal([]byte(line), &probe) != nil {
			continue
		}
		if _, isEvent := probe["event"]; isEvent {
			var ev brokerEvent
			if json.Unmarshal([]byte(line), &ev) == nil && ev.Event != "" {
				b.onEvent(ev)
			}
			continue
		}
		var resp brokerResponse
		if json.Unmarshal([]byte(line), &resp) != nil || resp.ID == 0 {
			continue
		}
		b.mu.Lock()
		ch := b.pending[resp.ID]
		delete(b.pending, resp.ID)
		b.mu.Unlock()
		if ch != nil {
			ch <- resp
		}
	}
	b.mu.Lock()
	if b.conn == conn {
		b.conn = nil
		b.connected = false
	}
	if err := sc.Err(); err != nil {
		b.lastErr = "broker 连接断开: " + err.Error()
	}
	b.mu.Unlock()
}

func (b *bridge) onEvent(ev brokerEvent) {
	payload := map[string]any{
		"event": ev.Event,
		"ts":    ev.TS,
	}
	if len(ev.Data) > 0 {
		var data any
		if json.Unmarshal(ev.Data, &data) == nil {
			payload["data"] = data
		}
	}
	if payload["ts"] == int64(0) {
		payload["ts"] = time.Now().UnixMilli()
	}
	b.mu.Lock()
	b.events = append(b.events, payload)
	if len(b.events) > maxEventRing {
		b.events = b.events[len(b.events)-maxEventRing:]
	}
	b.mu.Unlock()
	if b.ch != nil {
		_ = b.ch.Emit("oim.event", payload)
	}
}

// call 发下行 RPC 并等待响应（5s 超时）。
func (b *bridge) call(method string, params any) (json.RawMessage, error) {
	b.mu.Lock()
	connected := b.connected && b.conn != nil
	addr := b.addr
	b.mu.Unlock()
	if !connected {
		addr = loadAddr(b.ch)
		if err := b.connect(addr); err != nil {
			return nil, err
		}
	}
	b.writeMu.Lock()
	b.seq++
	id := b.seq
	waiter := make(chan brokerResponse, 1)
	b.mu.Lock()
	b.pending[id] = waiter
	conn := b.conn
	b.mu.Unlock()
	req := map[string]any{"id": id, "method": method, "params": params}
	line, _ := json.Marshal(req)
	line = append(line, '\n')
	if conn == nil {
		b.writeMu.Unlock()
		return nil, pluginErr("oimd broker 连接不可用")
	}
	_, werr := conn.Write(line)
	b.writeMu.Unlock()
	if werr != nil {
		b.mu.Lock()
		delete(b.pending, id)
		b.lastErr = "broker 写入失败: " + werr.Error()
		b.mu.Unlock()
		return nil, pluginErr("oimd broker 写入失败: " + werr.Error())
	}
	select {
	case resp, ok := <-waiter:
		if !ok {
			return nil, pluginErr("oimd broker 连接已断开")
		}
		if resp.Error != nil {
			code := resp.Error.Code
			if code == 0 {
				code = -32004
			}
			return nil, &sdk.Error{Code: code, Message: resp.Error.Message,
				Data: &sdk.ErrorData{Diag: "E_PLUGIN_STATE"}}
		}
		if len(resp.Result) == 0 {
			return json.RawMessage(`{}`), nil
		}
		return resp.Result, nil
	case <-time.After(5 * time.Second):
		b.mu.Lock()
		delete(b.pending, id)
		b.lastErr = "broker 响应超时: " + method
		b.mu.Unlock()
		return nil, pluginErr("oimd broker 响应超时（" + method + "）")
	}
}

func decodeParams(raw json.RawMessage, out any) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return paramErr("参数非法")
	}
	return nil
}

func decodeBrokerResult(raw json.RawMessage) (any, error) {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, pluginErr("broker 响应 JSON 解析失败: " + err.Error())
	}
	if m, ok := v.(map[string]any); ok {
		return m, nil
	}
	return map[string]any{"result": v}, nil
}

// ---- 函数实现 ----

func handleState(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	b := getBridge(ch)
	b.mu.Lock()
	addr, connected, lastErr, evCount := b.addr, b.connected, b.lastErr, len(b.events)
	b.mu.Unlock()
	if addr == "" {
		addr = loadAddr(ch)
	}
	out := map[string]any{
		"ok":          true,
		"brokerAddr":  addr,
		"connected":   connected,
		"protocol":    "json-lines",
		"permissions": []string{},
		"events":      evCount,
		"eventBus":    "oim.event",
	}
	if lastErr != "" {
		out["lastError"] = lastErr
	}
	return out, nil
}

func handleConnect(raw json.RawMessage, ch *sdk.Channel) (any, error) {
	var p struct {
		Addr string `json:"addr"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	addr := strings.TrimSpace(p.Addr)
	if addr == "" {
		addr = loadAddr(ch)
	}
	b := getBridge(ch)
	if err := b.connect(addr); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "brokerAddr": addr, "connected": true}, nil
}

func handleDisconnect(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	getBridge(ch).disconnect()
	return map[string]any{"ok": true, "connected": false}, nil
}

func handleEngineStatus(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	res, err := getBridge(ch).call("engine.status", map[string]any{})
	if err != nil {
		return nil, err
	}
	return decodeBrokerResult(res)
}

func handleCandidates(raw json.RawMessage, ch *sdk.Channel) (any, error) {
	var p struct {
		Input string `json:"input"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	input := strings.TrimSpace(p.Input)
	if input == "" {
		return nil, paramErr("input 必填")
	}
	res, err := getBridge(ch).call("candidates", map[string]any{"input": input})
	if err != nil {
		return nil, err
	}
	return decodeBrokerResult(res)
}

func handleCommit(raw json.RawMessage, ch *sdk.Channel) (any, error) {
	var p struct {
		Text string `json:"text"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	if strings.TrimSpace(p.Text) == "" {
		return nil, paramErr("text 必填")
	}
	res, err := getBridge(ch).call("commit", map[string]any{"text": p.Text})
	if err != nil {
		return nil, err
	}
	return decodeBrokerResult(res)
}

func handleLexiconList(raw json.RawMessage, ch *sdk.Channel) (any, error) {
	var p struct {
		Keyword string `json:"keyword"`
		Limit   int    `json:"limit"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	if p.Limit < 0 || p.Limit > 500 {
		return nil, paramErr("limit 须在 0-500")
	}
	res, err := getBridge(ch).call("lexicon.list", map[string]any{"keyword": p.Keyword, "limit": p.Limit})
	if err != nil {
		return nil, err
	}
	return decodeBrokerResult(res)
}

func handleLexiconAdd(raw json.RawMessage, ch *sdk.Channel) (any, error) {
	var p struct {
		Word   string  `json:"word"`
		Code   string  `json:"code"`
		Weight float64 `json:"weight"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	word := strings.TrimSpace(p.Word)
	if word == "" {
		return nil, paramErr("word 必填")
	}
	if p.Weight < 0 || p.Weight > 1e6 {
		return nil, paramErr("weight 须在 0-1000000")
	}
	res, err := getBridge(ch).call("lexicon.add", map[string]any{"word": word, "code": p.Code, "weight": p.Weight})
	if err != nil {
		return nil, err
	}
	return decodeBrokerResult(res)
}

func handleLexiconRemove(raw json.RawMessage, ch *sdk.Channel) (any, error) {
	var p struct {
		Word string `json:"word"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	word := strings.TrimSpace(p.Word)
	if word == "" {
		return nil, paramErr("word 必填")
	}
	res, err := getBridge(ch).call("lexicon.remove", map[string]any{"word": word})
	if err != nil {
		return nil, err
	}
	return decodeBrokerResult(res)
}

func handleLexiconImport(raw json.RawMessage, ch *sdk.Channel) (any, error) {
	var p struct {
		Entries []struct {
			Word   string  `json:"word"`
			Code   string  `json:"code"`
			Weight float64 `json:"weight"`
		} `json:"entries"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	if len(p.Entries) == 0 {
		return nil, paramErr("entries 不能为空")
	}
	if len(p.Entries) > 5000 {
		return nil, paramErr("entries 最多 5000 条")
	}
	entries := make([]map[string]any, 0, len(p.Entries))
	for i, e := range p.Entries {
		w := strings.TrimSpace(e.Word)
		if w == "" {
			return nil, paramErr(fmt.Sprintf("entries[%d].word 为空", i))
		}
		entries = append(entries, map[string]any{"word": w, "code": e.Code, "weight": e.Weight})
	}
	res, err := getBridge(ch).call("lexicon.import", map[string]any{"entries": entries})
	if err != nil {
		return nil, err
	}
	return decodeBrokerResult(res)
}

func handleDeploy(raw json.RawMessage, ch *sdk.Channel) (any, error) {
	var p struct {
		Hotkeys map[string]string `json:"hotkeys"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	params := map[string]any{}
	if p.Hotkeys != nil {
		params["hotkeys"] = p.Hotkeys
	}
	res, err := getBridge(ch).call("deploy", params)
	if err != nil {
		return nil, err
	}
	return decodeBrokerResult(res)
}

func handleHotkeySet(raw json.RawMessage, ch *sdk.Channel) (any, error) {
	var p struct {
		Key   string `json:"key"`
		Combo string `json:"combo"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	key := strings.TrimSpace(p.Key)
	combo := strings.TrimSpace(p.Combo)
	if key == "" || combo == "" {
		return nil, paramErr("key 与 combo 必填")
	}
	res, err := getBridge(ch).call("hotkey.set", map[string]any{"key": key, "combo": combo})
	if err != nil {
		return nil, err
	}
	return decodeBrokerResult(res)
}

func handleClipboardBridge(raw json.RawMessage, ch *sdk.Channel) (any, error) {
	var p struct {
		Enabled *bool  `json:"enabled"`
		Text    string `json:"text"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	if p.Enabled == nil && strings.TrimSpace(p.Text) == "" {
		return nil, paramErr("需要 enabled 或 text")
	}
	params := map[string]any{}
	if p.Enabled != nil {
		params["enabled"] = *p.Enabled
	}
	if p.Text != "" {
		params["text"] = p.Text
	}
	res, err := getBridge(ch).call("clipboard.bridge", params)
	if err != nil {
		return nil, err
	}
	return decodeBrokerResult(res)
}

func handleHistoryList(raw json.RawMessage, ch *sdk.Channel) (any, error) {
	var p struct {
		Limit int `json:"limit"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	if p.Limit < 0 || p.Limit > 500 {
		return nil, paramErr("limit 须在 0-500")
	}
	res, err := getBridge(ch).call("history.list", map[string]any{"limit": p.Limit})
	if err != nil {
		return nil, err
	}
	return decodeBrokerResult(res)
}

func handleHistoryClear(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	res, err := getBridge(ch).call("history.clear", map[string]any{})
	if err != nil {
		return nil, err
	}
	return decodeBrokerResult(res)
}

func handleEvents(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	b := getBridge(ch)
	b.mu.Lock()
	ev := make([]map[string]any, len(b.events))
	copy(ev, b.events)
	b.mu.Unlock()
	return map[string]any{"ok": true, "count": len(ev), "events": ev}, nil
}

func main() {
	sdk.Main(map[string]sdk.Handler{
		"state":            handleState,
		"connect":          handleConnect,
		"disconnect":       handleDisconnect,
		"engine.status":    handleEngineStatus,
		"candidates":       handleCandidates,
		"commit":           handleCommit,
		"lexicon.list":     handleLexiconList,
		"lexicon.add":      handleLexiconAdd,
		"lexicon.remove":   handleLexiconRemove,
		"lexicon.import":   handleLexiconImport,
		"deploy":           handleDeploy,
		"hotkey.set":       handleHotkeySet,
		"clipboard.bridge": handleClipboardBridge,
		"history.list":     handleHistoryList,
		"history.clear":    handleHistoryClear,
		"events":           handleEvents,
	}, sdk.MainOpts{
		OnReady: func(ch *sdk.Channel) {
			getBridge(ch) // 初始化桥（不主动连：首次调用或显式 connect 才拨号）
		},
	})
}
