// proxy：Mihomo 代理控制台（§16.1 app/Go，M5 段 F 迁移）。
//
// 联网面（§7.3 三层语义，与 media-convert m3u8 同口径）：
//   - 顶层 net=false；profiles.default net=false（离线，仅本地配置/状态）；
//   - 联网操作（groups/select/delay/mode/rules/mihomo.ensure）必须显式
//     传 profile="online"（manifest profiles.online.net=true, optional）；
//   - 最终执行闸是 network 权限位 + gate.net_request 唯一联网通道。
//
// 凭据（§13.3）：节点/控制器凭据只存内核密钥库，配置只存键名；控制器
// 请求经 gate.net_request.useSecret 由内核代签 Authorization: Bearer，
// 插件进程与配置/日志/错误信息零明文。
//
// 系统代理开关走 gate.execute_command（reg.exe），权限如实声明；mihomo
// 按需下载走 gate.net_request（分块 Range，规避 8MB 控制面帧上限）+
// gate.file_write 追加 + sha256 校验。
package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"runtime"
	"sort"
	"strings"
	"time"

	sdk "superware/sdk/go"
)

func paramErr(msg string) *sdk.Error {
	return &sdk.Error{Code: -32602, Message: msg, Data: &sdk.ErrorData{Diag: "E_INVALID_PARAMS"}}
}

func pluginErr(msg string) *sdk.Error {
	return &sdk.Error{Code: -32004, Message: msg, Data: &sdk.ErrorData{Diag: "E_PLUGIN_STATE"}}
}

// isPermErr 判断是否为内核权限拒绝（-32005）。
func isPermErr(err error) bool {
	var ee *sdk.Error
	return errors.As(err, &ee) && ee.Code == -32005
}

// offlineErr 与 media-convert default profile 离线拒绝同口径（§7.3/§10.4）。
func offlineErr(op string) *sdk.Error {
	return &sdk.Error{
		Code:    -32005,
		Message: "default profile 离线：" + op + " 须显式选择 online profile（§7.3）",
		Data:    &sdk.ErrorData{Diag: "E_PERMISSION_DENIED"},
	}
}

func asMap(v any) map[string]any {
	switch m := v.(type) {
	case map[string]any:
		return m
	case json.RawMessage:
		var out map[string]any
		if json.Unmarshal(m, &out) == nil {
			return out
		}
	case []byte:
		var out map[string]any
		if json.Unmarshal(m, &out) == nil {
			return out
		}
	}
	return nil
}

func intField(m map[string]any, key string) int {
	switch v := m[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	}
	return 0
}

func strField(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

// requireOnline 校验 profile：缺省 default（离线），仅 online 允许联网。
func requireOnline(profile, op string) *sdk.Error {
	profile = strings.ToLower(strings.TrimSpace(profile))
	if profile == "" {
		profile = "default"
	}
	if profile != "online" {
		return offlineErr(op)
	}
	return nil
}

// ---- 控制器 API（gate.net_request + useSecret）----

func controllerCall(ctx context.Context, ch *sdk.Channel, cfg *proxyConfig, method, path, body string) (int, string, error) {
	params := map[string]any{
		"url":        strings.TrimRight(cfg.Controller, "/") + path,
		"method":     method,
		"useSecret":  cfg.ControllerSecretKey,
		"headers":    map[string]string{"Content-Type": "application/json"},
		"timeout_ms": 10000,
	}
	if body != "" {
		params["body"] = body
	}
	res, err := ch.Gate().NetRequest(ctx, params)
	if err != nil {
		return 0, "", err // 内核 *sdk.Error（缺凭据 -32004 / 越权 -32005）原样透传
	}
	m := asMap(res)
	if m == nil {
		return 0, "", pluginErr("控制器响应格式异常")
	}
	return intField(m, "status"), strField(m, "body"), nil
}

func controllerJSON(ctx context.Context, ch *sdk.Channel, cfg *proxyConfig, method, path, body string, out any) error {
	status, raw, err := controllerCall(ctx, ch, cfg, method, path, body)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		msg := strings.TrimSpace(raw)
		if len(msg) > 200 {
			msg = msg[:200] + "…"
		}
		return pluginErr(fmt.Sprintf("Mihomo 控制器返回 HTTP %d: %s", status, msg))
	}
	if out != nil && raw != "" {
		if err := json.Unmarshal([]byte(raw), out); err != nil {
			return pluginErr("控制器响应 JSON 解析失败: " + err.Error())
		}
	}
	return nil
}

// ---- 函数实现 ----

func handleState(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	cfg := loadConfig(ch)
	mp := mihomoPath(ch)
	st, err := os.Stat(mp)
	mihomo := map[string]any{"path": mp, "present": err == nil}
	if err == nil {
		mihomo["size"] = st.Size()
	}
	return map[string]any{
		"profile":  "default",
		"profiles": []string{"default", "online"},
		"net":      false,
		"config":   configView(cfg),
		"secretKeys": map[string]any{
			"controller": cfg.ControllerSecretKey,
			"node":       cfg.NodeSecretKey,
		},
		"mihomo": mihomo,
	}, nil
}

func handleConfigGet(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	return map[string]any{"ok": true, "config": configView(loadConfig(ch))}, nil
}

var allowedConfigKeys = map[string]bool{
	"controller": true, "port": true, "subscriptionUrl": true,
	"controllerSecretKey": true, "nodeSecretKey": true,
	"mihomoUrl": true, "mihomoSha256": true, "sysproxyTool": true,
}

func handleConfigSave(raw json.RawMessage, ch *sdk.Channel) (any, error) {
	var in map[string]any
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, paramErr("config.save 参数非法")
	}
	for k := range in {
		if !allowedConfigKeys[k] {
			// 明文凭据字段（password/token/secret 等）一律拒绝（§13.3 零明文）。
			return nil, paramErr("不允许的配置字段: " + k + "（凭据只存密钥库键名，禁止明文）")
		}
	}
	cfg := loadConfig(ch)
	if v, ok := in["controller"].(string); ok {
		v = strings.TrimSpace(v)
		if !isHTTPURL(v) {
			return nil, paramErr("controller 须为 http(s) URL")
		}
		cfg.Controller = strings.TrimRight(v, "/")
	}
	if v, ok := in["port"].(float64); ok {
		p := int(v)
		if p < 1 || p > 65535 {
			return nil, paramErr("port 须在 1-65535")
		}
		cfg.Port = p
	} else if _, exists := in["port"]; exists {
		return nil, paramErr("port 须为整数")
	}
	if v, ok := in["subscriptionUrl"].(string); ok {
		v = strings.TrimSpace(v)
		if v != "" && !isHTTPURL(v) {
			return nil, paramErr("subscriptionUrl 须为 http(s) URL 或留空")
		}
		cfg.SubscriptionURL = v
	}
	for _, k := range []string{"controllerSecretKey", "nodeSecretKey"} {
		v, ok := in[k].(string)
		if !ok {
			if _, exists := in[k]; exists {
				return nil, paramErr(k + " 须为密钥库键名（大写字母/数字/下划线）")
			}
			continue
		}
		if !secretKeyRe.MatchString(v) {
			return nil, paramErr(k + " 须为密钥库键名（大写字母/数字/下划线，1-64 字符）")
		}
		if k == "controllerSecretKey" {
			cfg.ControllerSecretKey = v
		} else {
			cfg.NodeSecretKey = v
		}
	}
	if v, ok := in["mihomoUrl"].(string); ok {
		v = strings.TrimSpace(v)
		if v != "" && !isHTTPURL(v) {
			return nil, paramErr("mihomoUrl 须为 http(s) URL 或留空")
		}
		cfg.MihomoURL = v
	}
	if v, ok := in["mihomoSha256"].(string); ok {
		v = strings.ToLower(strings.TrimSpace(v))
		if v != "" && !isSHA256Hex(v) {
			return nil, paramErr("mihomoSha256 须为 64 位 hex")
		}
		cfg.MihomoSha256 = v
	}
	if v, ok := in["sysproxyTool"].(string); ok {
		v = strings.TrimSpace(v)
		if v == "" || len(v) > 260 || strings.ContainsAny(v, "\r\n") {
			return nil, paramErr("sysproxyTool 须为非空命令/路径（≤260 字符，不含换行）")
		}
		cfg.SysproxyTool = v
	}
	if err := saveConfig(ch, cfg); err != nil {
		return nil, pluginErr("保存配置失败: " + err.Error())
	}
	return map[string]any{"ok": true, "config": configView(cfg)}, nil
}

func isSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

type proxyGroup struct {
	Name string   `json:"name"`
	Type string   `json:"type"`
	Now  string   `json:"now"`
	All  []string `json:"all"`
}

func handleGroups(raw json.RawMessage, ch *sdk.Channel) (any, error) {
	var p struct {
		Profile string `json:"profile"`
	}
	_ = json.Unmarshal(raw, &p)
	if e := requireOnline(p.Profile, "策略组查询"); e != nil {
		return nil, e
	}
	cfg := loadConfig(ch)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var parsed struct {
		Proxies map[string]struct {
			Name string   `json:"name"`
			Type string   `json:"type"`
			Now  string   `json:"now"`
			All  []string `json:"all"`
		} `json:"proxies"`
	}
	if err := controllerJSON(ctx, ch, cfg, "GET", "/proxies", "", &parsed); err != nil {
		return nil, err
	}
	groups := make([]proxyGroup, 0)
	for name, g := range parsed.Proxies {
		if len(g.All) == 0 {
			continue
		}
		n := g.Name
		if n == "" {
			n = name
		}
		groups = append(groups, proxyGroup{Name: n, Type: g.Type, Now: g.Now, All: g.All})
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].Name < groups[j].Name })
	return map[string]any{"ok": true, "groups": groups, "count": len(groups)}, nil
}

func handleSelect(raw json.RawMessage, ch *sdk.Channel) (any, error) {
	var p struct {
		Group   string `json:"group"`
		Name    string `json:"name"`
		Profile string `json:"profile"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, paramErr("select 参数非法")
	}
	if strings.TrimSpace(p.Group) == "" || strings.TrimSpace(p.Name) == "" {
		return nil, paramErr("group 与 name 必填")
	}
	if e := requireOnline(p.Profile, "节点切换"); e != nil {
		return nil, e
	}
	cfg := loadConfig(ch)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	body, _ := json.Marshal(map[string]string{"name": p.Name})
	if err := controllerJSON(ctx, ch, cfg, "PUT", "/proxies/"+url.PathEscape(p.Group), string(body), nil); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "group": p.Group, "name": p.Name}, nil
}

func handleDelay(raw json.RawMessage, ch *sdk.Channel) (any, error) {
	var p struct {
		Proxy     string `json:"proxy"`
		URL       string `json:"url"`
		TimeoutMs int    `json:"timeoutMs"`
		Profile   string `json:"profile"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, paramErr("delay 参数非法")
	}
	if strings.TrimSpace(p.Proxy) == "" {
		return nil, paramErr("proxy 必填")
	}
	if e := requireOnline(p.Profile, "延迟测试"); e != nil {
		return nil, e
	}
	testURL := strings.TrimSpace(p.URL)
	if testURL == "" {
		testURL = "http://www.gstatic.com/generate_204"
	}
	if !isHTTPURL(testURL) {
		return nil, paramErr("url 须为 http(s) URL")
	}
	timeout := p.TimeoutMs
	if timeout <= 0 {
		timeout = 5000
	}
	if timeout < 1000 || timeout > 30000 {
		return nil, paramErr("timeoutMs 须在 1000-30000")
	}
	cfg := loadConfig(ch)
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeout+5000)*time.Millisecond)
	defer cancel()
	path := fmt.Sprintf("/proxies/%s/delay?timeout=%d&url=%s",
		url.PathEscape(p.Proxy), timeout, url.QueryEscape(testURL))
	var out struct {
		Delay int `json:"delay"`
	}
	if err := controllerJSON(ctx, ch, cfg, "GET", path, "", &out); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "proxy": p.Proxy, "delay": out.Delay}, nil
}

func handleMode(raw json.RawMessage, ch *sdk.Channel) (any, error) {
	var p struct {
		Mode    string `json:"mode"`
		Profile string `json:"profile"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, paramErr("mode 参数非法")
	}
	mode := strings.ToLower(strings.TrimSpace(p.Mode))
	if mode != "rule" && mode != "global" && mode != "direct" {
		return nil, paramErr("mode 仅支持 rule / global / direct")
	}
	if e := requireOnline(p.Profile, "出站模式切换"); e != nil {
		return nil, e
	}
	cfg := loadConfig(ch)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	body, _ := json.Marshal(map[string]string{"mode": mode})
	if err := controllerJSON(ctx, ch, cfg, "PATCH", "/configs", string(body), nil); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "mode": mode}, nil
}

func handleRules(raw json.RawMessage, ch *sdk.Channel) (any, error) {
	var p struct {
		Profile string `json:"profile"`
	}
	_ = json.Unmarshal(raw, &p)
	if e := requireOnline(p.Profile, "规则查询"); e != nil {
		return nil, e
	}
	cfg := loadConfig(ch)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var parsed struct {
		Rules []map[string]any `json:"rules"`
	}
	if err := controllerJSON(ctx, ch, cfg, "GET", "/rules", "", &parsed); err != nil {
		return nil, err
	}
	if parsed.Rules == nil {
		parsed.Rules = []map[string]any{}
	}
	return map[string]any{"ok": true, "rules": parsed.Rules, "count": len(parsed.Rules)}, nil
}

// ---- 系统代理开关（gate.execute_command → reg.exe）----

const inetSettingsKey = `HKCU\Software\Microsoft\Windows\CurrentVersion\Internet Settings`

func regExec(ch *sdk.Channel, tool string, args ...string) (int, string, string, error) {
	if tool == "" {
		tool = "reg.exe"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	argv := append([]string{tool}, args...)
	res, err := ch.Gate().Exec(ctx, argv, 10000)
	if err != nil {
		return 0, "", "", err
	}
	m := asMap(res)
	if m == nil {
		return 0, "", "", pluginErr("reg.exe 响应格式异常")
	}
	return intField(m, "exitCode"), strField(m, "stdout"), strField(m, "stderr"), nil
}

func regAdd(ch *sdk.Channel, tool, name, typ, value string) error {
	code, _, stderr, err := regExec(ch, tool, "add", inetSettingsKey, "/v", name, "/t", typ, "/d", value, "/f")
	if err != nil {
		return err
	}
	if code != 0 {
		msg := strings.TrimSpace(stderr)
		if len(msg) > 200 {
			msg = msg[:200] + "…"
		}
		return pluginErr(fmt.Sprintf("reg.exe add %s 失败（exit=%d）: %s", name, code, msg))
	}
	return nil
}

func regQuery(ch *sdk.Channel, tool, name string) (string, error) {
	code, stdout, stderr, err := regExec(ch, tool, "query", inetSettingsKey, "/v", name)
	if err != nil {
		return "", err
	}
	if code != 0 {
		msg := strings.TrimSpace(stderr)
		if msg == "" {
			msg = strings.TrimSpace(stdout)
		}
		if len(msg) > 200 {
			msg = msg[:200] + "…"
		}
		return "", pluginErr(fmt.Sprintf("reg.exe query %s 失败（exit=%d）: %s", name, code, msg))
	}
	return stdout, nil
}

func handleSysproxyOn(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	if runtime.GOOS != "windows" {
		return nil, pluginErr("系统代理开关仅支持 Windows")
	}
	cfg := loadConfig(ch)
	server := fmt.Sprintf("127.0.0.1:%d", cfg.Port)
	if err := regAdd(ch, cfg.SysproxyTool, "ProxyEnable", "REG_DWORD", "1"); err != nil {
		return nil, err
	}
	if err := regAdd(ch, cfg.SysproxyTool, "ProxyServer", "REG_SZ", server); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "enabled": true, "server": server}, nil
}

func handleSysproxyOff(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	if runtime.GOOS != "windows" {
		return nil, pluginErr("系统代理开关仅支持 Windows")
	}
	cfg := loadConfig(ch)
	if err := regAdd(ch, cfg.SysproxyTool, "ProxyEnable", "REG_DWORD", "0"); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "enabled": false}, nil
}

func handleSysproxyStatus(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	if runtime.GOOS != "windows" {
		return nil, pluginErr("系统代理状态仅支持 Windows")
	}
	cfg := loadConfig(ch)
	out, err := regQuery(ch, cfg.SysproxyTool, "ProxyEnable")
	enabled := false
	if err == nil {
		for _, line := range strings.Split(out, "\n") {
			if strings.Contains(strings.ToLower(line), "proxyenable") {
				l := strings.ToLower(line)
				if strings.Contains(l, "0x1") {
					enabled = true
				}
			}
		}
	} else if !isPermErr(err) {
		// 值缺失（reg query 非零退出）视为未开启；权限拒绝（-32005）仍原样上报。
		return nil, err
	}
	server := ""
	if so, serr := regQuery(ch, cfg.SysproxyTool, "ProxyServer"); serr == nil {
		for _, line := range strings.Split(so, "\n") {
			if strings.Contains(strings.ToLower(line), "proxyserver") {
				fields := strings.Fields(line)
				if len(fields) > 0 {
					server = fields[len(fields)-1]
				}
			}
		}
	}
	return map[string]any{"ok": true, "enabled": enabled, "server": server}, nil
}

// ---- mihomo 按需下载（gate.net_request 分块 Range + gate.file_write + sha256）----

const downloadChunk = 4 * 1024 * 1024 // 4MB：base64 后 ≈5.33MB < 8MB 控制面帧上限

func handleMihomoEnsure(raw json.RawMessage, ch *sdk.Channel) (any, error) {
	var p struct {
		URL     string `json:"url"`
		Sha256  string `json:"sha256"`
		Profile string `json:"profile"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, paramErr("mihomo.ensure 参数非法")
	}
	if e := requireOnline(p.Profile, "mihomo 按需下载"); e != nil {
		return nil, e
	}
	cfg := loadConfig(ch)
	dlURL := strings.TrimSpace(p.URL)
	if dlURL == "" {
		dlURL = cfg.MihomoURL
	}
	if !isHTTPURL(dlURL) {
		return nil, paramErr("url 须为 http(s) URL（或先 config.save 配置 mihomoUrl）")
	}
	want := strings.ToLower(strings.TrimSpace(p.Sha256))
	if want == "" {
		want = cfg.MihomoSha256
	}
	if !isSHA256Hex(want) {
		return nil, paramErr("sha256 必填（64 位 hex；或配置 mihomoSha256）")
	}
	dst := mihomoPath(ch)
	sum := sha256.New()
	offset := 0
	for {
		headers := map[string]string{
			"Range": fmt.Sprintf("bytes=%d-%d", offset, offset+downloadChunk-1),
		}
		ctx, cancel := context.WithTimeout(context.Background(), 130*time.Second)
		res, err := ch.Gate().NetRequest(ctx, map[string]any{
			"url":        dlURL,
			"method":     "GET",
			"headers":    headers,
			"encoding":   "base64",
			"timeout_ms": 120000,
		})
		cancel()
		if err != nil {
			return nil, err
		}
		m := asMap(res)
		if m == nil {
			return nil, pluginErr("下载响应格式异常")
		}
		status := intField(m, "status")
		if status != 200 && status != 206 {
			return nil, pluginErr(fmt.Sprintf("下载失败: HTTP %d", status))
		}
		if status == 200 && offset > 0 {
			return nil, pluginErr("下载失败: 服务端忽略 Range 分块请求")
		}
		data, derr := base64.StdEncoding.DecodeString(strField(m, "body"))
		if derr != nil {
			return nil, pluginErr("下载响应 base64 解码失败: " + derr.Error())
		}
		if len(data) == 0 {
			break
		}
		sum.Write(data)
		writeParams := map[string]any{
			"path":     dst,
			"content":  base64.StdEncoding.EncodeToString(data),
			"encoding": "base64",
		}
		if offset > 0 {
			writeParams["offset"] = offset
		}
		if _, werr := ch.CallKernel(context.Background(), "gate.file_write", writeParams); werr != nil {
			return nil, werr
		}
		offset += len(data)
		if status == 200 || len(data) < downloadChunk {
			break
		}
	}
	got := hex.EncodeToString(sum.Sum(nil))
	if got != want {
		_ = os.Remove(dst)
		return nil, pluginErr(fmt.Sprintf("sha256 校验失败: 期望 %s 实际 %s", want, got))
	}
	return map[string]any{"ok": true, "path": dst, "bytes": offset, "sha256": got, "verified": true}, nil
}

func handleMihomoVersion(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	dst := mihomoPath(ch)
	if _, err := os.Stat(dst); err != nil {
		return nil, pluginErr("mihomo 尚未下载（先调用 mihomo.ensure）")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := ch.Gate().Exec(ctx, []string{dst, "-v"}, 5000)
	if err != nil {
		return nil, err
	}
	m := asMap(res)
	if m == nil {
		return nil, pluginErr("mihomo -v 响应格式异常")
	}
	code := intField(m, "exitCode")
	if code != 0 {
		return nil, pluginErr(fmt.Sprintf("mihomo -v 退出码 %d: %s", code, strings.TrimSpace(strField(m, "stderr"))))
	}
	return map[string]any{"ok": true, "version": strings.TrimSpace(strField(m, "stdout")), "exitCode": code}, nil
}

func main() {
	sdk.Main(map[string]sdk.Handler{
		"state":           handleState,
		"config.get":      handleConfigGet,
		"config.save":     handleConfigSave,
		"groups":          handleGroups,
		"select":          handleSelect,
		"delay":           handleDelay,
		"mode":            handleMode,
		"rules":           handleRules,
		"sysproxy.on":     handleSysproxyOn,
		"sysproxy.off":    handleSysproxyOff,
		"sysproxy.status": handleSysproxyStatus,
		"mihomo.ensure":   handleMihomoEnsure,
		"mihomo.version":  handleMihomoVersion,
	}, sdk.MainOpts{})
}
