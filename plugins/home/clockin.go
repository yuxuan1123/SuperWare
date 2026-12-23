// clockin.go：考勤打卡监听（§16.1 home：checkin API + 冗余打卡）。
//
// 凭据：不在插件内——每次请求经 gate.net_request 并带 useSecret
// "CHECKIN_TOKEN"，由内核从 state/secrets.json 取该插件凭据注入
// Authorization: Bearer。凭据缺失时内核回 -32004（消息含「密钥库缺少凭据」），
// 插件原样上报明确错误，不崩不伪造。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	sdk "superware/sdk/go"
)

// ── 计划（时间线分钟） ──────────────────────────────────────────

const (
	amMin    = 9 * 60
	amFixMin = 9*60 + 5
	pmTipMin = 17*60 + 30
	pmMin    = 18 * 60

	fastInterval = 0.5
	slowInterval = 60.0
)

type plan struct {
	Slot     string
	Interval float64
	Once     bool
	Label    string
	Title    string
}

func (p plan) Active() bool { return p.Slot != "" }

func planFor(now time.Time, amDone, pmDone, pmProbed, needClock bool) plan {
	if !needClock {
		return plan{Label: "今日无需打卡 · 已停止查询", Title: "今日无需打卡"}
	}
	m := now.Hour()*60 + now.Minute()
	if m < amMin {
		if amDone {
			return plan{Label: "上午已打卡 · 已停止查询", Title: "上午已打卡"}
		}
		return plan{Slot: "am", Interval: fastInterval, Label: "监听中 · 每 0.5 秒查询一次", Title: "等待上午打卡"}
	}
	if m < amFixMin {
		if amDone {
			return plan{Label: "上午已打卡 · 已停止查询", Title: "上午已打卡"}
		}
		return plan{Slot: "am", Interval: slowInterval, Label: "补卡窗口 · 每 1 分钟查询一次", Title: "补卡窗口"}
	}
	if m < pmTipMin {
		if amDone {
			return plan{Label: "上午已打卡 · 已停止查询", Title: "上午已打卡"}
		}
		return plan{Label: "已过 09:05 · 不再查询上午", Title: "上午未打卡"}
	}
	if m < pmMin {
		if pmDone {
			return plan{Label: "下午已打卡 · 已停止查询", Title: "下午已打卡"}
		}
		if pmProbed {
			return plan{Label: "17:30 已查询 · 18:00 起持续监听", Title: "等待下午打卡"}
		}
		return plan{Slot: "pm", Interval: 0, Once: true, Label: "17:30 查询一次", Title: "等待下午打卡"}
	}
	if pmDone {
		return plan{Label: "下午已打卡 · 已停止查询", Title: "下午已打卡"}
	}
	return plan{Slot: "pm", Interval: fastInterval, Label: "监听中 · 每 0.5 秒查询一次", Title: "等待下午打卡"}
}

// ── 服务端载荷解析 ──────────────────────────────────────────────

var timeRe = regexp.MustCompile(`(\d{1,2}):(\d{2})(?::(\d{2}))?`)

func normClock(text string) string {
	m := timeRe.FindStringSubmatch(text)
	if m == nil {
		return ""
	}
	h, _ := strconv.Atoi(m[1])
	mi, s := m[2], m[3]
	if s == "" {
		s = "00"
	}
	if h > 23 {
		return ""
	}
	if v, _ := strconv.Atoi(mi); v > 59 {
		return ""
	}
	if v, _ := strconv.Atoi(s); v > 59 {
		return ""
	}
	return fmt.Sprintf("%02d:%s:%s", h, mi, s)
}

func isoOf(day, clock string) string {
	t := normClock(clock)
	day = strings.TrimSpace(day)
	if day == "" || t == "" {
		return ""
	}
	return day + "T" + t
}

func slotKey(slot string) string {
	if slot == "pm" {
		return "evening"
	}
	return "morning"
}

func slotDone(snapshot map[string]any, slot string) bool {
	node, _ := snapshot[slotKey(slot)].(map[string]any)
	if node == nil {
		return false
	}
	done, _ := node["done"].(bool)
	return done
}

func slotTime(snapshot map[string]any, slot string) string {
	node, _ := snapshot[slotKey(slot)].(map[string]any)
	if node == nil {
		return ""
	}
	t, _ := node["time"].(string)
	return normClock(t)
}

func needClockOf(snapshot map[string]any) bool {
	if snapshot == nil {
		return true
	}
	if ok, _ := snapshot["ok"].(bool); !ok {
		return true
	}
	if nc, ok := snapshot["need_clock"].(bool); ok {
		return nc
	}
	return true
}

// mark 把服务器确认的打卡时间落库（返回是否发生变化）。
func mark(ch *sdk.Channel, slot, iso, day string) bool {
	if (slot != "am" && slot != "pm") || iso == "" {
		return false
	}
	if day == "" && len(iso) >= 10 {
		day = iso[:10]
	}
	stateMu.Lock()
	defer stateMu.Unlock()
	st := loadState(ch)
	changed := false
	if slot == "am" {
		if st.AmDate != day || st.AmTime != iso {
			st.AmDate, st.AmTime = day, iso
			changed = true
		}
	} else {
		if st.PmDate != day || st.PmTime != iso {
			st.PmDate, st.PmTime = day, iso
			changed = true
		}
	}
	if changed {
		_ = saveStateLocked(ch, st)
	}
	return changed
}

// ── 快照拉取（gate.net_request + useSecret） ────────────────────

func fetchSnapshot(ctx context.Context, ch *sdk.Channel, cfg *homeConfig) (map[string]any, error) {
	if !cfg.Checkin.Enabled {
		return nil, errors.New("考勤接口未启用（OCT_PLUGIN_DATA/home.json checkin.enabled）")
	}
	base := strings.TrimRight(strings.TrimSpace(cfg.Checkin.Base), "/")
	if base == "" {
		return nil, errors.New("考勤接口地址为空（OCT_PLUGIN_DATA/home.json checkin.base）")
	}
	res, err := ch.Gate().NetRequest(ctx, map[string]any{
		"url":        base + "/api/checkin",
		"method":     "GET",
		"useSecret":  "CHECKIN_TOKEN",
		"timeout_ms": cfg.Checkin.TimeoutSec * 1000,
	})
	if err != nil {
		return nil, err
	}
	m := asMap(res)
	if m == nil {
		return nil, errors.New("考勤接口响应格式异常")
	}
	status := 0
	switch v := m["status"].(type) {
	case float64:
		status = int(v)
	case int:
		status = v
	}
	body, _ := m["body"].(string)
	if status == 401 {
		return nil, errors.New("考勤接口未授权：令牌不对（密钥库 CHECKIN_TOKEN）")
	}
	if status >= 400 {
		return nil, fmt.Errorf("考勤接口返回 HTTP %d", status)
	}
	var snap map[string]any
	if err := json.Unmarshal([]byte(body), &snap); err != nil {
		return nil, errors.New("考勤接口返回的不是 JSON")
	}
	return snap, nil
}

// ── 监听器 ──────────────────────────────────────────────────────

type watcherState struct {
	mu           sync.RWMutex
	ch           *sdk.Channel
	plan         plan
	needClock    bool
	pmProbeDate  string
	lastFire     time.Time
	lastIdleFire time.Time
	failures     int
	errorMsg     string
	syncedAt     string
	snapshotDate string
	configErr    string
}

var watcher *watcherState

func startWatcher(ch *sdk.Channel) {
	w := &watcherState{ch: ch, needClock: true}
	watcher = w
	if _, ok := checkinConfigured(ch); !ok {
		w.mu.Lock()
		w.plan = plan{Label: "考勤接口未配置 · 见 OCT_PLUGIN_DATA/home.json", Title: "未配置"}
		w.configErr = "考勤接口未配置"
		w.errorMsg = w.configErr
		w.mu.Unlock()
		return
	}
	go w.loop()
}

func (w *watcherState) loop() {
	w.tick(true)
	tk := time.NewTicker(500 * time.Millisecond)
	defer tk.Stop()
	for range tk.C {
		w.tick(false)
	}
}

func (w *watcherState) tick(seed bool) {
	cfg := loadConfig(w.ch)
	now := time.Now()
	todayStr := now.Format("2006-01-02")

	stateMu.Lock()
	st := loadState(w.ch)
	stateMu.Unlock()
	amDone, pmDone := st.AmDate == todayStr, st.PmDate == todayStr

	w.mu.Lock()
	pmProbed := w.pmProbeDate == todayStr
	need := w.needClock
	w.mu.Unlock()

	p := planFor(now, amDone, pmDone, pmProbed, need)
	w.mu.Lock()
	w.plan = p
	w.mu.Unlock()

	if !p.Active() && !seed {
		return
	}
	if p.Active() {
		w.mu.Lock()
		gap := p.Interval
		if gap < 0.5 {
			gap = 0.5
		}
		if w.failures > 0 && gap < 10 {
			gap = 10
		}
		if time.Since(w.lastFire) < time.Duration(gap*float64(time.Second)) {
			w.mu.Unlock()
			return
		}
		if p.Once {
			w.pmProbeDate = todayStr
		}
		w.lastFire = time.Now()
		w.mu.Unlock()
	}
	w.fire(cfg)
}

func (w *watcherState) fire(cfg *homeConfig) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.Checkin.TimeoutSec+5)*time.Second)
	defer cancel()
	snap, err := fetchSnapshot(ctx, w.ch, cfg)
	if err != nil {
		w.mu.Lock()
		w.failures++
		w.errorMsg = err.Error()
		w.mu.Unlock()
		return
	}
	w.absorb(snap)
}

func (w *watcherState) absorb(snap map[string]any) {
	w.mu.Lock()
	w.failures = 0
	w.errorMsg = ""
	w.needClock = needClockOf(snap)
	w.syncedAt = time.Now().Format("15:04:05")
	if day, ok := snap["date"].(string); ok && day != "" {
		w.snapshotDate = day
	}
	w.mu.Unlock()

	day, _ := snap["date"].(string)
	for _, slot := range []string{"am", "pm"} {
		if !slotDone(snap, slot) {
			continue
		}
		if iso := isoOf(day, slotTime(snap, slot)); iso != "" {
			mark(w.ch, slot, iso, day)
		}
	}
}

func clockinView(ch *sdk.Channel) map[string]any {
	w := watcher
	if w == nil {
		return map[string]any{
			"slot": "", "title": "监听未启动", "plan_label": "",
			"active": false, "interval": 0.0, "once": false,
			"need_clock": true, "error": "", "tone": "idle",
			"synced_at": "", "snapshot_date": "", "configured": false,
		}
	}
	w.mu.RLock()
	p := w.plan
	v := map[string]any{
		"slot":          p.Slot,
		"title":         p.Title,
		"plan_label":    p.Label,
		"active":        p.Active(),
		"interval":      p.Interval,
		"once":          p.Once,
		"need_clock":    w.needClock,
		"error":         w.errorMsg,
		"tone":          w.tone(),
		"synced_at":     w.syncedAt,
		"snapshot_date": w.snapshotDate,
		"configured":    w.configErr == "",
	}
	w.mu.RUnlock()

	stateMu.Lock()
	st := loadState(ch)
	stateMu.Unlock()
	t := today()
	amDone, pmDone := st.AmDate == t, st.PmDate == t
	v["am_done"] = amDone
	v["pm_done"] = pmDone
	v["today"] = t
	last := ""
	if pmDone {
		last = st.PmTime
	} else if amDone {
		last = st.AmTime
	}
	v["last_iso"] = last
	if st.AmDate == t {
		v["am_time"] = st.AmTime
	}
	if st.PmDate == t {
		v["pm_time"] = st.PmTime
	}
	return v
}

func (w *watcherState) tone() string {
	if w.errorMsg != "" {
		return "error"
	}
	if w.plan.Active() {
		return "live"
	}
	return "idle"
}

// ── RPC ─────────────────────────────────────────────────────────

func handleClockinState(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	return clockinView(ch), nil
}

// handleClockinRefresh 立即拉一次快照并落库（显式触发，不依赖监听计划）。
func handleClockinRefresh(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	cfg := loadConfig(ch)
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.Checkin.TimeoutSec+5)*time.Second)
	defer cancel()
	snap, err := fetchSnapshot(ctx, ch, cfg)
	if err != nil {
		// 明确错误码（§5.8 插件错误 -32004 家族）+ 原始原因（含密钥库提示）
		return nil, pluginErr("考勤查询失败: " + err.Error())
	}
	if watcher != nil {
		watcher.absorb(snap)
	} else {
		// 监听器未起（理论上不会发生）：直接落库
		day, _ := snap["date"].(string)
		for _, slot := range []string{"am", "pm"} {
			if slotDone(snap, slot) {
				if iso := isoOf(day, slotTime(snap, slot)); iso != "" {
					mark(ch, slot, iso, day)
				}
			}
		}
	}
	return clockinView(ch), nil
}
