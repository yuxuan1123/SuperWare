// ops.go：工作模式脚本、隐私黑屏、网络状态/切换（§16.1 home）。
//
// 进程执行全部经 gate（execute_command / spawn）——插件不自己 exec：
//   - workmode / net.* → gate.execute_command（内核代生，超时回收）
//   - blackout          → gate.spawn（常驻窗，纳入内核 Job 树：octd 死则黑屏死）
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	sdk "superware/sdk/go"
)

func psExe() string {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	p := filepath.Join(root, "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	if _, err := os.Stat(p); err == nil {
		return p
	}
	return "powershell"
}

// scriptArgv 把脚本路径转成 argv：.ps1 走 powershell -File，.bat/.cmd 走 cmd /c。
func scriptArgv(script string, extra ...string) []string {
	switch strings.ToLower(filepath.Ext(script)) {
	case ".ps1":
		args := []string{psExe(), "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", script}
		return append(args, extra...)
	case ".bat", ".cmd":
		args := []string{"cmd.exe", "/c", script}
		return append(args, extra...)
	default:
		return append([]string{script}, extra...)
	}
}

// asMap 把 gate 响应统一解成 map：SDK 的 GateClient.Exec/Spawn/NetRequest
// 返回的是 json.RawMessage（内核 result 原始 JSON），直接类型断言 map 会失败。
func asMap(res any) map[string]any {
	switch v := res.(type) {
	case map[string]any:
		return v
	case json.RawMessage:
		var m map[string]any
		if json.Unmarshal(v, &m) == nil {
			return m
		}
	case []byte:
		var m map[string]any
		if json.Unmarshal(v, &m) == nil {
			return m
		}
	}
	return nil
}

func exitCodeOf(res any) int {
	m := asMap(res)
	if m == nil {
		return -1
	}
	switch v := m["exitCode"].(type) {
	case float64:
		return int(v)
	case int:
		return v
	}
	return -1
}

func strField(res any, key string) string {
	m := asMap(res)
	if m == nil {
		return ""
	}
	s, _ := m[key].(string)
	return s
}

// ── 工作模式 ────────────────────────────────────────────────────

func handleWorkmode(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	script := workmodeScript(ch)
	if script == "" {
		return map[string]any{
			"ok":    false,
			"error": "工作模式脚本未配置（OCT_PLUGIN_DATA/home.json workmode.script，需为存在的 .ps1/.bat 绝对路径或相对插件目录路径）",
		}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	res, err := ch.Gate().Exec(ctx, scriptArgv(script), 30000)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}, nil
	}
	code := exitCodeOf(res)
	out := map[string]any{
		"ok":       code == 0,
		"exitCode": code,
		"script":   script,
		"stdout":   strField(res, "stdout"),
		"stderr":   strField(res, "stderr"),
	}
	if code != 0 {
		out["error"] = fmt.Sprintf("工作模式脚本退出码 %d", code)
	}
	return out, nil
}

// ── 隐私黑屏 ────────────────────────────────────────────────────

type blackoutStatus struct {
	Running    bool
	StartedAt  string
	LastDoneAt string
	LastExit   int
	LastError  string
	FiredDay   string
}

var (
	blackoutMu   sync.Mutex
	blackoutInfo = blackoutStatus{LastExit: -1}
	blackoutCh   *sdk.Channel
)

// blackoutLog 记一行黑屏日志（OCT_PLUGIN_DATA/blackout.log + stderr）。
func blackoutLog(ch *sdk.Channel, format string, args ...any) {
	line := time.Now().Format("2006-01-02 15:04:05") + " " + fmt.Sprintf(format, args...)
	fmt.Fprintln(os.Stderr, "[blackout] "+line)
	p := filepath.Join(dataDir(ch), "blackout.log")
	if fi, err := os.Stat(p); err == nil && fi.Size() > 64*1024 {
		_ = os.Remove(p)
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(line + "\n")
}

// triggerBlackout 异步拉起 blackout.ps1（gate.spawn，timeout_ms=0 常驻窗）。
// 返回 {ok, started, running, script} 或 {ok:false, error}。
func triggerBlackout(ch *sdk.Channel) map[string]any {
	script := blackoutScript(ch)
	if script == "" {
		return map[string]any{"ok": false, "error": "blackout.ps1 不存在（插件目录被裁剪？）"}
	}
	blackoutMu.Lock()
	if blackoutInfo.Running {
		blackoutMu.Unlock()
		return map[string]any{"ok": true, "started": false, "running": true, "script": script}
	}
	blackoutInfo.Running = true
	blackoutInfo.StartedAt = time.Now().Format("15:04:05")
	blackoutMu.Unlock()

	go func() {
		argv := []string{psExe(), "-NoProfile", "-ExecutionPolicy", "Bypass", "-WindowStyle", "Hidden", "-File", script}
		// 黑屏窗活到用户自己按 Enter 退出：RPC 预算放宽到 4h；内核侧 timeout_ms=0 无超时。
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Hour)
		defer cancel()
		res, err := ch.Gate().Spawn(ctx, map[string]any{
			"command": argv[0], "args": argv[1:], "timeout_ms": 0,
		})
		blackoutMu.Lock()
		blackoutInfo.Running = false
		blackoutInfo.LastDoneAt = time.Now().Format("15:04:05")
		if err != nil {
			blackoutInfo.LastError = err.Error()
			blackoutInfo.LastExit = -1
			blackoutMu.Unlock()
			blackoutLog(ch, "黑屏窗结束（错误）：%v", err)
			return
		}
		code := exitCodeOf(res)
		blackoutInfo.LastExit = code
		blackoutInfo.LastError = ""
		blackoutMu.Unlock()
		blackoutLog(ch, "黑屏窗结束 exitCode=%d", code)
	}()

	blackoutLog(ch, "手动触发黑屏 ok script=%s", script)
	return map[string]any{"ok": true, "started": true, "running": true, "script": script}
}

func handleBlackout(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	return triggerBlackout(ch), nil
}

func blackoutView(ch *sdk.Channel) map[string]any {
	cfg := loadConfig(ch)
	blackoutMu.Lock()
	info := blackoutInfo
	blackoutMu.Unlock()
	out := map[string]any{
		"at":           cfg.Blackout.At,
		"script":       blackoutScript(ch),
		"running":      info.Running,
		"started_at":   info.StartedAt,
		"last_done_at": info.LastDoneAt,
		"last_exit":    info.LastExit,
		"last_error":   info.LastError,
	}
	if info.LastError == "" && info.LastDoneAt != "" {
		out["last_ok"] = info.LastExit == 0
	}
	return out
}

func handleBlackoutState(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	return blackoutView(ch), nil
}

// parseHHMM 解析 "HH:MM"。
func parseHHMM(s string) (int, int, bool) {
	parts := strings.SplitN(strings.TrimSpace(s), ":", 2)
	if len(parts) != 2 {
		return 0, 0, false
	}
	h, e1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	m, e2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if e1 != nil || e2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, 0, false
	}
	return h, m, true
}

// startBlackoutScheduler 每天配置时刻（默认 12:00）自动拉一次黑屏（30s ticker + 墙钟判定）。
func startBlackoutScheduler(ch *sdk.Channel) {
	blackoutCh = ch
	blackoutLog(ch, "调度已就绪：每天 %s 自动黑屏（pid=%d）", loadConfig(ch).Blackout.At, os.Getpid())
	go func() {
		last := time.Now()
		tk := time.NewTicker(30 * time.Second)
		defer tk.Stop()
		for now := range tk.C {
			cfg := loadConfig(ch)
			h, m, ok := parseHHMM(cfg.Blackout.At)
			if !ok {
				last = now
				continue
			}
			day := now.Format("2006-01-02")
			blackoutMu.Lock()
			fired := blackoutInfo.FiredDay == day
			blackoutMu.Unlock()
			if !fired && now.Hour() == h && now.Minute() == m {
				blackoutMu.Lock()
				blackoutInfo.FiredDay = day
				blackoutMu.Unlock()
				if r := triggerBlackout(ch); r["ok"] == true {
					blackoutLog(ch, "定时触发 %02d:%02d 自动黑屏 ok", h, m)
				} else {
					blackoutLog(ch, "定时触发 %02d:%02d 自动黑屏失败：%v", h, m, r["error"])
				}
			} else if !fired {
				// 区间跨过触发时刻但当前不在一分钟内 = 机器休眠/挂起
				target := time.Date(last.Year(), last.Month(), last.Day(), h, m, 0, 0, last.Location())
				if target.After(last) && !target.After(now) {
					blackoutMu.Lock()
					blackoutInfo.FiredDay = day
					blackoutMu.Unlock()
					blackoutLog(ch, "跳过 %02d:%02d 自动黑屏：触发时刻机器休眠/挂起（醒来 %s）", h, m, now.Format("15:04:05"))
				}
			}
			last = now
		}
	}()
}

// ── 网络状态 ────────────────────────────────────────────────────

const netProbeTTL = 30 * time.Second

var (
	netCacheMu sync.Mutex
	netCache   map[string]any
	netCacheAt time.Time
)

func probeScript(staticIP string) string {
	return `$found = @(Get-NetIPAddress -AddressFamily IPv4 -IPAddress ` + staticIP + ` -ErrorAction SilentlyContinue).Length; ` +
		`$local = (Get-NetIPAddress -AddressFamily IPv4 -ErrorAction SilentlyContinue | ` +
		`Where-Object { $_.IPAddress -ne '127.0.0.1' } | ` +
		`Select-Object -First 1 -ExpandProperty IPAddress); ` +
		`$pub = ''; ` +
		`try { $pub = (Invoke-RestMethod -Uri 'https://api.ipify.org' -TimeoutSec 4) } catch { $pub = '' }; ` +
		`Write-Output ('{0}|{1}|{2}' -f $(if ($found -gt 0) { '1' } else { '0' }), $local, $pub)`
}

func netStatusProbe(ch *sdk.Channel) map[string]any {
	cfg := loadConfig(ch)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	res, err := ch.Gate().Exec(ctx, []string{
		psExe(), "-NoProfile", "-WindowStyle", "Hidden", "-NonInteractive", "-Command", probeScript(cfg.Net.StaticIP),
	}, 10000)
	if err != nil {
		return map[string]any{"state": "unknown", "ip": "", "publicIp": "", "off": true, "error": err.Error()}
	}
	stdout := strings.TrimSpace(strField(res, "stdout"))
	lines := strings.Split(stdout, "\n")
	line := strings.TrimSpace(lines[len(lines)-1])
	if line == "" {
		return map[string]any{"state": "unknown", "ip": "", "publicIp": "", "off": true, "error": "探测无输出"}
	}
	parts := strings.SplitN(line, "|", 3)
	for len(parts) < 3 {
		parts = append(parts, "")
	}
	flag, localIP, pubIP := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]), strings.TrimSpace(parts[2])
	if flag != "0" && flag != "1" {
		return map[string]any{"state": "unknown", "ip": localIP, "publicIp": pubIP, "off": true}
	}
	state := "off"
	if flag == "1" {
		state = "on"
	}
	return map[string]any{"state": state, "ip": localIP, "publicIp": pubIP, "off": false}
}

func netStateCached(ch *sdk.Channel) map[string]any {
	netCacheMu.Lock()
	defer netCacheMu.Unlock()
	if netCache != nil && time.Since(netCacheAt) < netProbeTTL {
		return netCache
	}
	netCache = netStatusProbe(ch)
	netCacheAt = time.Now()
	return netCache
}

func handleNetStatus(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	netCacheMu.Lock()
	netCache = nil
	netCacheMu.Unlock()
	return netStateCached(ch), nil
}

func handleNetToggle(raw json.RawMessage, ch *sdk.Channel) (any, error) {
	var q struct {
		On bool `json:"on"`
	}
	if err := decodeParams(raw, &q); err != nil {
		return nil, paramErr("net.toggle 参数非法")
	}
	script := netScript(ch)
	if script == "" {
		return map[string]any{
			"ok":    false,
			"error": "网络脚本未配置（OCT_PLUGIN_DATA/home.json net.script）",
		}, nil
	}
	action := "off"
	if q.On {
		action = "on"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 65*time.Second)
	defer cancel()
	res, err := ch.Gate().Exec(ctx, scriptArgv(script, "-Action", action), 60000)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}, nil
	}
	code := exitCodeOf(res)
	out := map[string]any{
		"ok":       code == 0,
		"exitCode": code,
		"action":   action,
		"stdout":   strField(res, "stdout"),
		"stderr":   strField(res, "stderr"),
	}
	if code != 0 {
		out["error"] = fmt.Sprintf("网络脚本退出码 %d（切换通常需要管理员权限，非提权执行会失败）", code)
	}
	// 切换后清缓存，下次 status 重新探测
	netCacheMu.Lock()
	netCache = nil
	netCacheMu.Unlock()
	return out, nil
}
