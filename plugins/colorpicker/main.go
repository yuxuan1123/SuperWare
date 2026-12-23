// colorpicker：全局取色 app 插件（§16.1，M5 段 E 迁移）。
//
// 能力：
//   - 全局取色：Windows 侧以 WH_MOUSE_LL 低级鼠标钩子 + GetPixel 采样
//     （见 pick_windows.go；非 Windows 返回明确不支持错误）；
//     右键 = 取色并入库，双击右键 / Esc = 退出。
//   - 历史持久化：OCT_PLUGIN_DATA/color_state.json（新→旧，去重前置，上限 200）。
//   - 事件：取色成功广播 colorpick.color {hex, seen}；退出广播 colorpick.end {reason}。
//
// 口径说明（PROBLEMS 登记）：2.0 插件进程模型下 Go 插件无法 require 1.0 的
// Rust napi 模块（.node 只能由 Node/Electron 进程加载；gate.spawn 无交互
// stdio），故取色改用 Go 原生 Win32 实现同一语义；napi 原生模块桥接归
// 段 F 的 napi_rs_tool。像素采样不走 gate.capture_screen（其语义是宿主整屏
// 截图，不支持光标跟随），§13.2 八位权限面无「全局输入钩子」位 → 声明 []。
package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	sdk "superware/sdk/go"
)

const maxHistory = 200

type colorEntry struct {
	Hex  string `json:"hex"`
	Seen string `json:"seen"`
}

var (
	histMu   sync.Mutex
	histPath string
	colors   = []colorEntry{}

	pickMu    sync.Mutex
	picking   bool
	lastColor = ""
	chRef     *sdk.Channel
)

func paramErr(msg string) *sdk.Error {
	return &sdk.Error{Code: -32602, Message: msg, Data: &sdk.ErrorData{Diag: "E_INVALID_PARAMS"}}
}

func pluginErr(msg string) *sdk.Error {
	return &sdk.Error{Code: -32004, Message: msg, Data: &sdk.ErrorData{Diag: "E_PLUGIN_STATE"}}
}

var hexRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func main() {
	sdk.Main(map[string]sdk.Handler{
		"state":         handleState,
		"pick.start":    handlePickStart,
		"pick.stop":     handlePickStop,
		"history.add":   handleHistoryAdd,
		"history.list":  handleHistoryList,
		"history.clear": handleHistoryClear,
	}, sdk.MainOpts{
		OnReady: func(ch *sdk.Channel) {
			chRef = ch
			loadHistory(ch)
		},
	})
}

func historyFile(ch *sdk.Channel) string {
	if histPath != "" {
		return histPath
	}
	d := ch.DataDir()
	if d == "" || d == "." {
		d = "data"
	}
	_ = os.MkdirAll(d, 0o755)
	histPath = filepath.Join(d, "color_state.json")
	return histPath
}

func loadHistory(ch *sdk.Channel) {
	histMu.Lock()
	defer histMu.Unlock()
	b, err := os.ReadFile(historyFile(ch))
	if err != nil {
		colors = []colorEntry{}
		return
	}
	var f struct {
		Colors []colorEntry `json:"colors"`
	}
	if json.Unmarshal(b, &f) != nil || f.Colors == nil {
		colors = []colorEntry{}
		return
	}
	colors = f.Colors
	if len(colors) > maxHistory {
		colors = colors[:maxHistory]
	}
}

// saveHistoryLocked 原子落盘（调用方持 histMu）。
func saveHistoryLocked(ch *sdk.Channel) error {
	b, err := json.MarshalIndent(map[string]any{"colors": colors}, "", "  ")
	if err != nil {
		return err
	}
	p := historyFile(ch)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// addHistory 写入一条（校验 + 规范化小写 + 去重前置 + 上限）。返回是否新增。
func addHistory(ch *sdk.Channel, raw string) (string, bool, error) {
	hex := strings.ToLower(strings.TrimSpace(raw))
	if !hexRe.MatchString(hex) {
		return "", false, paramErr("hex 必须为 #rrggbb 形式")
	}
	seen := time.Now().Format(time.RFC3339)
	histMu.Lock()
	defer histMu.Unlock()
	out := make([]colorEntry, 0, len(colors)+1)
	out = append(out, colorEntry{Hex: hex, Seen: seen})
	for _, c := range colors {
		if c.Hex == hex {
			continue
		}
		out = append(out, c)
	}
	if len(out) > maxHistory {
		out = out[:maxHistory]
	}
	colors = out
	if err := saveHistoryLocked(ch); err != nil {
		return "", false, pluginErr("保存取色历史失败: " + err.Error())
	}
	return hex, true, nil
}

func historySnapshot() []colorEntry {
	histMu.Lock()
	defer histMu.Unlock()
	out := make([]colorEntry, len(colors))
	copy(out, colors)
	return out
}

// ── handlers ────────────────────────────────────────────────────

func handleState(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	pickMu.Lock()
	pk, lc := picking, lastColor
	pickMu.Unlock()
	return map[string]any{
		"picking":   pk,
		"supported": runtime.GOOS == "windows",
		"platform":  runtime.GOOS,
		"lastColor": lc,
		"colors":    historySnapshot(),
	}, nil
}

func handlePickStart(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	chRef = ch
	pickMu.Lock()
	if picking {
		pickMu.Unlock()
		return map[string]any{"ok": true, "picking": true, "already": true}, nil
	}
	pickMu.Unlock()

	if err := startHook(func(ev hookEvent) {
		onHookEvent(ch, ev)
	}); err != nil {
		return nil, pluginErr("启动全局取色失败: " + err.Error())
	}
	pickMu.Lock()
	picking = true
	pickMu.Unlock()
	return map[string]any{"ok": true, "picking": true}, nil
}

func handlePickStop(_ json.RawMessage, _ *sdk.Channel) (any, error) {
	wasPicking := stopHook()
	pickMu.Lock()
	picking = false
	pickMu.Unlock()
	return map[string]any{"ok": true, "picking": false, "wasPicking": wasPicking}, nil
}

func handleHistoryAdd(raw json.RawMessage, ch *sdk.Channel) (any, error) {
	var q struct {
		Hex string `json:"hex"`
	}
	if err := json.Unmarshal(raw, &q); err != nil {
		return nil, paramErr("history.add 参数非法")
	}
	hex, added, err := addHistory(ch, q.Hex)
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "hex": hex, "added": added, "colors": historySnapshot()}, nil
}

func handleHistoryList(_ json.RawMessage, _ *sdk.Channel) (any, error) {
	return map[string]any{"colors": historySnapshot()}, nil
}

func handleHistoryClear(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	histMu.Lock()
	colors = []colorEntry{}
	err := saveHistoryLocked(ch)
	histMu.Unlock()
	if err != nil {
		return nil, pluginErr("清空取色历史失败: " + err.Error())
	}
	return map[string]any{"ok": true}, nil
}

// hookEvent 是平台取色实现向上层投递的事件。
type hookEvent struct {
	Type string // "rightclick" | "end" | "error"
	Hex  string
	Msg  string
}

// onHookEvent 处理取色事件（钩子线程/转发 goroutine 调用）：
//   - rightclick：入库 + 广播 colorpick.color
//   - end：结束取色状态 + 广播 colorpick.end
func onHookEvent(ch *sdk.Channel, ev hookEvent) {
	switch ev.Type {
	case "rightclick":
		hex, _, err := addHistory(ch, ev.Hex)
		if err != nil {
			return
		}
		pickMu.Lock()
		lastColor = hex
		pickMu.Unlock()
		_ = ch.Emit("colorpick.color", map[string]any{"hex": hex})
	case "end":
		pickMu.Lock()
		picking = false
		pickMu.Unlock()
		_ = ch.Emit("colorpick.end", map[string]any{"reason": ev.Msg})
	}
}
