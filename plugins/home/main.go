// home：首页 app 插件（§16.1，M5 段 E 迁移）。
//
// 功能：任务清单、考勤打卡监听（凭据走 §13.3 密钥库，经 gate.net_request
// 的 useSecret 由内核代签）、工作模式脚本、网络状态/切换、隐私黑屏。
//
// 权限面（与 manifest 一一对应，TestPluginPermsHonest 校验）：
//   - network          → gate.net_request（考勤接口，useSecret=CHECKIN_TOKEN）
//   - execute_command  → gate.execute_command（工作模式脚本 / 网络探测 / 网络脚本）
//   - spawn_process    → gate.spawn（blackout.ps1 全屏黑屏窗，纳入内核 Job 树）
//
// 数据落盘：全部在 OCT_PLUGIN_DATA（home.json / home_state.json / blackout.log）。
// 插件不读任何明文凭据文件——凭据只在 state/secrets.json，由内核代签。
package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	sdk "superware/sdk/go"
)

func paramErr(msg string) *sdk.Error {
	return &sdk.Error{Code: -32602, Message: msg, Data: &sdk.ErrorData{Diag: "E_INVALID_PARAMS"}}
}

func pluginErr(msg string) *sdk.Error {
	return &sdk.Error{Code: -32004, Message: msg, Data: &sdk.ErrorData{Diag: "E_PLUGIN_STATE"}}
}

// dataDir 返回 OCT_PLUGIN_DATA（回退到进程工作目录下的 data）。
func dataDir(ch *sdk.Channel) string {
	d := ch.DataDir()
	if d == "" || d == "." {
		d = "data"
	}
	_ = os.MkdirAll(d, 0o755)
	return d
}

func main() {
	sdk.Main(map[string]sdk.Handler{
		"state":           handleState,
		"task.add":        handleTaskAdd,
		"task.toggle":     handleTaskToggle,
		"task.remove":     handleTaskRemove,
		"clockin.state":   handleClockinState,
		"clockin.refresh": handleClockinRefresh,
		"workmode":        handleWorkmode,
		"blackout":        handleBlackout,
		"blackout.state":  handleBlackoutState,
		"net.status":      handleNetStatus,
		"net.toggle":      handleNetToggle,
	}, sdk.MainOpts{
		OnReady: func(ch *sdk.Channel) {
			// load_mode=always：常驻进程在握手后启动考勤监听与 12:00 黑屏调度。
			startWatcher(ch)
			startBlackoutScheduler(ch)
		},
	})
}

// ── 任务清单（OCT_PLUGIN_DATA/home_state.json） ─────────────────

type task struct {
	ID   int    `json:"id"`
	Text string `json:"text"`
	Done bool   `json:"done"`
}

type homeState struct {
	Tasks  []task `json:"tasks"`
	NextID int    `json:"next_id"`
	AmDate string `json:"am_date"`
	AmTime string `json:"am_time"`
	PmDate string `json:"pm_date"`
	PmTime string `json:"pm_time"`
}

var (
	stateMu  sync.Mutex
	stateDir = ""
)

func stateFile(ch *sdk.Channel) string {
	if stateDir == "" {
		stateDir = dataDir(ch)
	}
	return filepath.Join(stateDir, "home_state.json")
}

func loadState(ch *sdk.Channel) *homeState {
	st := &homeState{Tasks: []task{}, NextID: 1}
	b, err := os.ReadFile(stateFile(ch))
	if err != nil {
		return st
	}
	if err := json.Unmarshal(b, st); err != nil {
		return &homeState{Tasks: []task{}, NextID: 1}
	}
	if st.Tasks == nil {
		st.Tasks = []task{}
	}
	if st.NextID == 0 {
		maxID := 0
		for _, t := range st.Tasks {
			if t.ID > maxID {
				maxID = t.ID
			}
		}
		st.NextID = maxID + 1
	}
	return st
}

// saveStateLocked 原子落盘（调用方持 stateMu）。
func saveStateLocked(ch *sdk.Channel, st *homeState) error {
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	p := stateFile(ch)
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

func today() string { return time.Now().Format("2006-01-02") }

func decodeParams(raw json.RawMessage, out any) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	return json.Unmarshal(raw, out)
}

func handleTaskAdd(raw json.RawMessage, ch *sdk.Channel) (any, error) {
	var q struct {
		Text string `json:"text"`
	}
	if err := decodeParams(raw, &q); err != nil {
		return nil, paramErr("task.add 参数非法")
	}
	text := strings.TrimSpace(q.Text)
	if text == "" {
		return nil, paramErr("text 不能为空")
	}
	stateMu.Lock()
	defer stateMu.Unlock()
	st := loadState(ch)
	t := task{ID: st.NextID, Text: text}
	st.Tasks = append(st.Tasks, t)
	st.NextID++
	if err := saveStateLocked(ch, st); err != nil {
		return nil, pluginErr("保存任务失败: " + err.Error())
	}
	return map[string]any{"task": t}, nil
}

func handleTaskToggle(raw json.RawMessage, ch *sdk.Channel) (any, error) {
	var q struct {
		ID   int  `json:"id"`
		Done bool `json:"done"`
	}
	if err := decodeParams(raw, &q); err != nil {
		return nil, paramErr("task.toggle 参数非法")
	}
	if q.ID <= 0 {
		return nil, paramErr("id 必须为正整数")
	}
	stateMu.Lock()
	defer stateMu.Unlock()
	st := loadState(ch)
	found := false
	for i := range st.Tasks {
		if st.Tasks[i].ID == q.ID {
			st.Tasks[i].Done = q.Done
			found = true
			break
		}
	}
	if !found {
		return nil, paramErr("任务不存在: id=" + itoa(q.ID))
	}
	if err := saveStateLocked(ch, st); err != nil {
		return nil, pluginErr("保存任务失败: " + err.Error())
	}
	return map[string]any{"ok": true}, nil
}

func handleTaskRemove(raw json.RawMessage, ch *sdk.Channel) (any, error) {
	var q struct {
		ID int `json:"id"`
	}
	if err := decodeParams(raw, &q); err != nil {
		return nil, paramErr("task.remove 参数非法")
	}
	if q.ID <= 0 {
		return nil, paramErr("id 必须为正整数")
	}
	stateMu.Lock()
	defer stateMu.Unlock()
	st := loadState(ch)
	out := make([]task, 0, len(st.Tasks))
	for _, t := range st.Tasks {
		if t.ID != q.ID {
			out = append(out, t)
		}
	}
	st.Tasks = out
	if err := saveStateLocked(ch, st); err != nil {
		return nil, pluginErr("保存任务失败: " + err.Error())
	}
	return map[string]any{"ok": true}, nil
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// handleState 聚合视图。
func handleState(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	stateMu.Lock()
	st := loadState(ch)
	stateMu.Unlock()
	t := today()
	amDone := st.AmDate == t
	pmDone := st.PmDate == t
	last := ""
	if pmDone {
		last = st.PmTime
	} else if amDone {
		last = st.AmTime
	}
	return map[string]any{
		"today":    t,
		"tasks":    st.Tasks,
		"am_done":  amDone,
		"pm_done":  pmDone,
		"am_time":  st.AmTime,
		"pm_time":  st.PmTime,
		"last_iso": last,
		"clockin":  clockinView(ch),
		"net":      netStateCached(ch),
		"blackout": blackoutView(ch),
		"workmode": map[string]any{"configured": workmodeScript(ch) != ""},
	}, nil
}
