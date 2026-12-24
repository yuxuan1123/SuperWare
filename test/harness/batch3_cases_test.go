// batch3_cases_test.go：M5 段 F 插件 batch 3（napi_rs_tool / proxy / sync / oim）
// 契约用例（每插件 ≥2：正例 + 负例/边界）。
//
// 覆盖判据（PLAN-M5 §7）：
//  1. napi_rs_tool 权限声明与审计日志正负例（越权被拒 -32005 + perms.audit 留痕）；
//  2. proxy 网络面显式（离线默认 -32005，online profile 才联网）+ 密钥库 useSecret；
//  3. sync 声明/设置面 + 宿主引擎模块边界静态断言（无逃逸通道）；
//  4. oim mock broker 承载双向通道 + 上行事件广播（真实 TSF 环境未验项登记）。
package harness

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// ── 公共辅助 ─────────────────────────────────────────────────────

// permsAudit 调 §5.6 perms.audit（M5 段 F 落地路由）取该插件权限审计。
func permsAudit(t *testing.T, hc *hostClient, pluginID string) []map[string]any {
	t.Helper()
	resp, err := hc.call("perms-audit-"+pluginID, "perms.audit", map[string]any{"pluginId": pluginID}, 10*time.Second)
	if err != nil {
		t.Fatalf("perms.audit: %v", err)
	}
	if resp.Error != nil {
		t.Fatalf("perms.audit 返回错误: code=%d msg=%s", resp.Error.Code, resp.Error.Msg)
	}
	var out []map[string]any
	if err := json.Unmarshal(resp.Result, &out); err != nil {
		t.Fatalf("perms.audit 结果解析: %v（%s）", err, resp.Result)
	}
	return out
}

func hasPermAudit(events []map[string]any, action, perm string) bool {
	for _, e := range events {
		a, _ := e["action"].(string)
		p, _ := e["perm"].(string)
		if a == action && p == perm {
			return true
		}
	}
	return false
}

func permsAuthorize(t *testing.T, hc *hostClient, id any, pluginID, perm string) {
	t.Helper()
	resp, err := hc.call(id, "perms.authorize", map[string]any{"pluginId": pluginID, "permission": perm}, 10*time.Second)
	if err != nil {
		t.Fatalf("perms.authorize: %v", err)
	}
	if resp.Error != nil {
		t.Fatalf("perms.authorize %s/%s 失败: code=%d msg=%s", pluginID, perm, resp.Error.Code, resp.Error.Msg)
	}
}

// buildMockAddon 在测试期用 mingw（gcc + dlltool）把最小 N-API 插件编译成
// .node：导出 inc(n)=n+1 与 name。仅 Windows（CI windows-latest 保证
// mingw64 在 PATH；与 -race 的 cgo 前置同一工具链）。
func buildMockAddon(t *testing.T) string {
	t.Helper()
	if runtime.GOOS != "windows" {
		t.Fatalf("napi 测试夹具依赖 Windows node.exe 导出表（当前 %s）", runtime.GOOS)
	}
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Fatalf("napi 夹具需要 node 在 PATH: %v", err)
	}
	out, err := exec.Command(nodeBin, "-p", "process.execPath").Output()
	if err != nil {
		t.Fatalf("解析 node.exe 路径失败: %v", err)
	}
	nodeExe := strings.TrimSpace(string(out))
	if _, err := os.Stat(nodeExe); err != nil {
		t.Fatalf("node.exe 路径不可用 %q: %v", nodeExe, err)
	}
	gcc, err := exec.LookPath("gcc")
	if err != nil {
		t.Fatalf("napi 夹具需要 mingw gcc 在 PATH: %v", err)
	}
	dlltool, err := exec.LookPath("dlltool")
	if err != nil {
		t.Fatalf("napi 夹具需要 mingw dlltool 在 PATH: %v", err)
	}
	dir := t.TempDir()
	const cSrc = `typedef void* napi_env;
typedef void* napi_value;
typedef void* napi_callback_info;
typedef napi_value (*napi_callback)(napi_env, napi_callback_info);

extern napi_value napi_create_string_utf8(napi_env env, const char* str, unsigned long length, napi_value* result);
extern napi_value napi_set_named_property(napi_env env, napi_value object, const char* utf8name, napi_value value);
extern napi_value napi_create_function(napi_env env, const char* utf8name, unsigned long length, napi_callback cb, void* data, napi_value* result);
extern napi_value napi_get_cb_info(napi_env env, napi_callback_info cbinfo, unsigned long* argc, napi_value* argv, napi_value* this_arg, void** data);
extern napi_value napi_create_double(napi_env env, double value, napi_value* result);
extern napi_value napi_get_value_double(napi_env env, napi_value value, double* result);

static napi_value inc(napi_env env, napi_callback_info info) {
  unsigned long argc = 1;
  napi_value argv[1];
  napi_value out;
  double d = 0;
  napi_get_cb_info(env, info, &argc, argv, 0, 0);
  if (argc > 0) napi_get_value_double(env, argv[0], &d);
  napi_create_double(env, d + 1, &out);
  return out;
}

napi_value napi_register_module_v1(napi_env env, napi_value exports) {
  napi_value fn;
  napi_create_function(env, "inc", 3, inc, 0, &fn);
  napi_set_named_property(env, exports, "inc", fn);
  napi_value ver;
  napi_create_string_utf8(env, "mock-addon", 10, &ver);
  napi_set_named_property(env, exports, "name", ver);
  return exports;
}
`
	const defSrc = `LIBRARY node.exe
EXPORTS
napi_create_function
napi_set_named_property
napi_create_string_utf8
napi_get_cb_info
napi_get_value_double
napi_create_double
`
	if err := os.WriteFile(filepath.Join(dir, "addon.c"), []byte(cSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "node.def"), []byte(defSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	run := func(name string, args ...string) {
		cmd := exec.Command(name, args...)
		cmd.Dir = dir
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s %v 失败: %v\n%s", name, args, err, b)
		}
	}
	run(dlltool, "-d", "node.def", "-l", "libnode.a")
	// 链接 node.exe 导入库：addon 加载时由宿主 node.exe 提供 napi_* 符号。
	run(gcc, "-shared", "-o", "addon.node", "addon.c", "-L.", "-lnode")
	return filepath.Join(dir, "addon.node")
}

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// ── napi_rs_tool ─────────────────────────────────────────────────

// TestNapiRsToolPermsAudit 权限声明与审计正负例（判据 1）：
//   - 未授权 file_read → load 被拒 -32005 且 perms.audit 记 check_denied(file_read)；
//   - perms.authorize file_read 后 → 仍缺 execute_command（高危 ABI 探测）被拒
//     -32005 且审计记 check_denied(execute_command) + check_ok(file_read)；
//   - perms.authorize execute_command 后 → load 成功 + check_ok(execute_command)；
//   - perms.revoke execute_command → 再次被拒 -32005 + check_denied 审计。
func TestNapiRsToolPermsAudit(t *testing.T) {
	if !lookPath("node") {
		t.Skip("本机缺 node 解释器（§14.2：CI runner 必须预装）")
	}
	addon := buildMockAddon(t)
	root := t.TempDir()
	assembleNodePlugin(t, root, "napi_rs_tool")
	grantPerms(t, root, map[string][]string{"napi_rs_tool": {}})
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client
	startPluginOK(t, hc, "napi_rs_tool")

	// 正例：perms.list 反映声明面（file_read + execute_command）。
	lresp, err := hc.call("perms-list", "perms.list", map[string]any{}, 10*time.Second)
	if err != nil || lresp.Error != nil {
		t.Fatalf("perms.list: err=%v respErr=%+v", err, lresp.Error)
	}
	var rows []map[string]any
	if err := json.Unmarshal(lresp.Result, &rows); err != nil {
		t.Fatalf("perms.list 解析: %v", err)
	}
	foundRow := false
	for _, r := range rows {
		if r["pluginId"] == "napi_rs_tool" {
			foundRow = true
			decl, _ := r["declared"].([]any)
			if len(decl) != 2 {
				t.Fatalf("napi_rs_tool declared 应 2 位: %+v", r)
			}
			if g, _ := r["granted"].([]any); len(g) != 0 {
				t.Fatalf("初始 granted 应为空: %+v", r)
			}
		}
	}
	if !foundRow {
		t.Fatalf("perms.list 缺 napi_rs_tool 行: %+v", rows)
	}

	// 负例 1：无任何授权 → file_read 被拒（-32005），审计留 check_denied。
	bad := pluginCall(t, hc, 1, "napi_rs_tool", "load", map[string]any{"path": addon}, 15*time.Second)
	if bad.Error == nil || bad.Error.Code != -32005 {
		t.Fatalf("未授权 load 应 -32005: %+v", bad.Error)
	}
	ev := permsAudit(t, hc, "napi_rs_tool")
	if !hasPermAudit(ev, "check_denied", "file_read") {
		t.Fatalf("越权应留 check_denied(file_read) 审计: %+v", ev)
	}

	// 授权 file_read 后仍缺 execute_command（高危位）：拒绝且审计可见。
	permsAuthorize(t, hc, "auth-fr", "napi_rs_tool", "file_read")
	bad2 := pluginCall(t, hc, 2, "napi_rs_tool", "load", map[string]any{"path": addon}, 15*time.Second)
	if bad2.Error == nil || bad2.Error.Code != -32005 {
		t.Fatalf("缺 execute_command 时 load 应 -32005: %+v", bad2.Error)
	}
	ev2 := permsAudit(t, hc, "napi_rs_tool")
	if !hasPermAudit(ev2, "check_denied", "execute_command") {
		t.Fatalf("应留 check_denied(execute_command) 审计: %+v", ev2)
	}
	if !hasPermAudit(ev2, "check_ok", "file_read") {
		t.Fatalf("应留 check_ok(file_read) 审计: %+v", ev2)
	}
	if !hasPermAudit(ev2, "authorize", "file_read") {
		t.Fatalf("应留 authorize(file_read) 审计: %+v", ev2)
	}

	// 正例：授权 execute_command → load 成功（真实 .node 加载）+ check_ok 审计。
	permsAuthorize(t, hc, "auth-ec", "napi_rs_tool", "execute_command")
	ok := decodeResult(t, pluginCall(t, hc, 3, "napi_rs_tool", "load", map[string]any{"path": addon, "id": "m1"}, 20*time.Second))
	if ok["ok"] != true || ok["id"] != "m1" || ok["name"] != "mock-addon" {
		t.Fatalf("load 结果不符: %+v", ok)
	}
	ev3 := permsAudit(t, hc, "napi_rs_tool")
	if !hasPermAudit(ev3, "check_ok", "execute_command") {
		t.Fatalf("应留 check_ok(execute_command) 审计: %+v", ev3)
	}

	// 负例 2：撤销 execute_command → 再次被拒且审计 check_denied。
	rresp, err := hc.call("rev-ec", "perms.revoke", map[string]any{"pluginId": "napi_rs_tool", "permission": "execute_command"}, 10*time.Second)
	if err != nil || rresp.Error != nil {
		t.Fatalf("perms.revoke: err=%v respErr=%+v", err, rresp.Error)
	}
	bad3 := pluginCall(t, hc, 4, "napi_rs_tool", "load", map[string]any{"path": addon, "id": "m2"}, 15*time.Second)
	if bad3.Error == nil || bad3.Error.Code != -32005 {
		t.Fatalf("撤销后 load 应 -32005: %+v", bad3.Error)
	}
	ev4 := permsAudit(t, hc, "napi_rs_tool")
	if !hasPermAudit(ev4, "check_denied", "execute_command") || !hasPermAudit(ev4, "revoke", "execute_command") {
		t.Fatalf("撤销后应留 check_denied+revoke 审计: %+v", ev4)
	}
}

// TestNapiRsToolLifecycle load/call/subscribe/unload/list 正负例。
func TestNapiRsToolLifecycle(t *testing.T) {
	if !lookPath("node") {
		t.Skip("本机缺 node 解释器（§14.2：CI runner 必须预装）")
	}
	addon := buildMockAddon(t)
	root := t.TempDir()
	assembleNodePlugin(t, root, "napi_rs_tool")
	grantPerms(t, root, map[string][]string{"napi_rs_tool": {"file_read", "execute_command"}})
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client
	startPluginOK(t, hc, "napi_rs_tool")

	// 初始 list 空。
	l0 := decodeResult(t, pluginCall(t, hc, 1, "napi_rs_tool", "list", map[string]any{}, 15*time.Second))
	if l0["count"].(float64) != 0 {
		t.Fatalf("初始 list 应空: %+v", l0)
	}

	// 正例：load → call → subscribe → list → unload。
	loaded := decodeResult(t, pluginCall(t, hc, 2, "napi_rs_tool", "load", map[string]any{"path": addon, "id": "m1"}, 20*time.Second))
	exps, _ := loaded["exports"].([]any)
	if len(exps) != 1 || exps[0] != "inc" {
		t.Fatalf("exports 应 [inc]: %+v", loaded)
	}
	call := decodeResult(t, pluginCall(t, hc, 3, "napi_rs_tool", "call", map[string]any{
		"id": "m1", "method": "inc", "args": []any{41},
	}, 15*time.Second))
	if call["result"].(float64) != 42 {
		t.Fatalf("inc(41) 应 42: %+v", call)
	}
	sub := decodeResult(t, pluginCall(t, hc, 4, "napi_rs_tool", "subscribe", map[string]any{"id": "m1", "event": "tick"}, 15*time.Second))
	if sub["ok"] != true || sub["subId"] == "" || sub["active"] != false {
		t.Fatalf("subscribe 结果不符（无 on 导出应 passive）: %+v", sub)
	}
	l1 := decodeResult(t, pluginCall(t, hc, 5, "napi_rs_tool", "list", map[string]any{}, 15*time.Second))
	mods, _ := l1["modules"].([]any)
	if len(mods) != 1 {
		t.Fatalf("list 应 1 模块: %+v", l1)
	}
	if mods[0].(map[string]any)["subscriptions"].(float64) != 1 {
		t.Fatalf("订阅数应 1: %+v", mods[0])
	}
	un := decodeResult(t, pluginCall(t, hc, 6, "napi_rs_tool", "unload", map[string]any{"id": "m1"}, 15*time.Second))
	if un["unloaded"] != true {
		t.Fatalf("unload 结果不符: %+v", un)
	}

	// 负例：非 .node / 不存在文件 / 重复 id / 未导出方法 / 未知模块。
	badExt := pluginCall(t, hc, 7, "napi_rs_tool", "load", map[string]any{"path": filepath.Join(root, "plugins", "napi_rs_tool", "manifest.json")}, 15*time.Second)
	if badExt.Error == nil || badExt.Error.Code != -32602 {
		t.Fatalf("非 .node 应 -32602: %+v", badExt.Error)
	}
	missing := pluginCall(t, hc, 8, "napi_rs_tool", "load", map[string]any{"path": filepath.Join(root, "nope.node")}, 15*time.Second)
	if missing.Error == nil || missing.Error.Code != -32004 {
		t.Fatalf("不存在 .node 应 -32004: %+v", missing.Error)
	}
	decodeResult(t, pluginCall(t, hc, 9, "napi_rs_tool", "load", map[string]any{"path": addon, "id": "dup"}, 20*time.Second))
	dup := pluginCall(t, hc, 10, "napi_rs_tool", "load", map[string]any{"path": addon, "id": "dup"}, 15*time.Second)
	if dup.Error == nil || dup.Error.Code != -32602 {
		t.Fatalf("重复 id 应 -32602: %+v", dup.Error)
	}
	badMethod := pluginCall(t, hc, 11, "napi_rs_tool", "call", map[string]any{"id": "dup", "method": "nope"}, 15*time.Second)
	if badMethod.Error == nil || badMethod.Error.Code != -32602 {
		t.Fatalf("未导出函数应 -32602: %+v", badMethod.Error)
	}
	unknown := pluginCall(t, hc, 12, "napi_rs_tool", "unload", map[string]any{"id": "ghost"}, 15*time.Second)
	if unknown.Error == nil || unknown.Error.Code != -32004 {
		t.Fatalf("未知模块 unload 应 -32004: %+v", unknown.Error)
	}
}

// ── proxy ────────────────────────────────────────────────────────

// TestProxyOfflineAndController online profile 显式联网 + 密钥库 useSecret 正负例。
func TestProxyOfflineAndController(t *testing.T) {
	var mu sync.Mutex
	var lastAuth string
	var lastSelectBody, lastModeBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		lastAuth = r.Header.Get("Authorization")
		mu.Unlock()
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/proxies":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"proxies": map[string]any{
					"GLOBAL": map[string]any{"name": "GLOBAL", "type": "Selector", "now": "DIRECT", "all": []string{"DIRECT", "node-a"}},
					"node-a": map[string]any{"name": "node-a", "type": "Shadowsocks"},
				},
			})
		case r.Method == "PUT" && r.URL.Path == "/proxies/GLOBAL":
			mu.Lock()
			lastSelectBody = string(body)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/proxies/node-a/delay"):
			_, _ = w.Write([]byte(`{"delay":42}`))
		case r.Method == "PATCH" && r.URL.Path == "/configs":
			mu.Lock()
			lastModeBody = string(body)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case r.Method == "GET" && r.URL.Path == "/rules":
			_, _ = w.Write([]byte(`{"rules":[{"type":"DOMAIN-SUFFIX","payload":"example.com","proxy":"DIRECT"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	root := t.TempDir()
	assembleGoPlugin(t, root, "proxy", proxyExe)
	grantPerms(t, root, map[string][]string{"proxy": {"network", "execute_command", "file_write"}})
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client
	startPluginOK(t, hc, "proxy")

	st := decodeResult(t, pluginCall(t, hc, 1, "proxy", "state", map[string]any{}, 15*time.Second))
	if st["profile"] != "default" || st["net"] != false {
		t.Fatalf("state 应默认离线: %+v", st)
	}

	// 负例：离线默认拒绝联网操作（-32005，与 media-convert m3u8 同口径）。
	off := pluginCall(t, hc, 2, "proxy", "groups", map[string]any{}, 15*time.Second)
	if off.Error == nil || off.Error.Code != -32005 || !strings.Contains(off.Error.Msg, "online profile") {
		t.Fatalf("default profile 联网应 -32005 且提示 online profile: %+v", off.Error)
	}
	off2 := pluginCall(t, hc, 3, "proxy", "mode", map[string]any{"mode": "global", "profile": "default"}, 15*time.Second)
	if off2.Error == nil || off2.Error.Code != -32005 {
		t.Fatalf("显式 default profile 也应 -32005: %+v", off2.Error)
	}

	// 正例：config.save 只收非敏感字段；明文凭据字段/非法 URL 拒绝。
	cfg := decodeResult(t, pluginCall(t, hc, 4, "proxy", "config.save", map[string]any{
		"controller": srv.URL, "port": 7899, "controllerSecretKey": "CTRL_SECRET",
	}, 15*time.Second))
	cm, _ := cfg["config"].(map[string]any)
	if cm["controller"] != srv.URL || cm["port"].(float64) != 7899 {
		t.Fatalf("config.save 结果不符: %+v", cfg)
	}
	badCred := pluginCall(t, hc, 5, "proxy", "config.save", map[string]any{"password": "plain-text"}, 15*time.Second)
	if badCred.Error == nil || badCred.Error.Code != -32602 {
		t.Fatalf("明文凭据字段应 -32602: %+v", badCred.Error)
	}
	badURL := pluginCall(t, hc, 6, "proxy", "config.save", map[string]any{"controller": "ftp://x"}, 15*time.Second)
	if badURL.Error == nil || badURL.Error.Code != -32602 {
		t.Fatalf("非 http(s) controller 应 -32602: %+v", badURL.Error)
	}
	// 密钥库键名不能写成疑似明文（小写/含短横线拒绝）。
	badKey := pluginCall(t, hc, 7, "proxy", "config.save", map[string]any{"controllerSecretKey": "my-plain-secret"}, 15*time.Second)
	if badKey.Error == nil || badKey.Error.Code != -32602 {
		t.Fatalf("非法密钥键名应 -32602: %+v", badKey.Error)
	}

	// 负例：online profile 但密钥库缺凭据 → 内核 -32004（useSecret 路径）。
	noSec := pluginCall(t, hc, 8, "proxy", "groups", map[string]any{"profile": "online"}, 15*time.Second)
	if noSec.Error == nil || noSec.Error.Code != -32004 ||
		!strings.Contains(noSec.Error.Msg, "密钥库缺少凭据") || !strings.Contains(noSec.Error.Msg, "CTRL_SECRET") {
		t.Fatalf("缺凭据应 -32004 且提示密钥库/键名: %+v", noSec.Error)
	}

	// 正例：写密钥库 → 内核代签 Authorization: Bearer，控制器 API 全链路通。
	seedSecret(t, root, "proxy", "CTRL_SECRET", "ctrl-secret-1")
	gr := decodeResult(t, pluginCall(t, hc, 9, "proxy", "groups", map[string]any{"profile": "online"}, 15*time.Second))
	groups, _ := gr["groups"].([]any)
	if len(groups) != 1 {
		t.Fatalf("groups 应 1 组: %+v", gr)
	}
	g0, _ := groups[0].(map[string]any)
	if g0["name"] != "GLOBAL" || g0["now"] != "DIRECT" {
		t.Fatalf("策略组内容不符: %+v", g0)
	}
	mu.Lock()
	auth := lastAuth
	mu.Unlock()
	if auth != "Bearer ctrl-secret-1" {
		t.Fatalf("内核未代签 Authorization: %q", auth)
	}

	decodeResult(t, pluginCall(t, hc, 10, "proxy", "select", map[string]any{
		"group": "GLOBAL", "name": "node-a", "profile": "online",
	}, 15*time.Second))
	dl := decodeResult(t, pluginCall(t, hc, 11, "proxy", "delay", map[string]any{
		"proxy": "node-a", "profile": "online",
	}, 15*time.Second))
	if dl["delay"].(float64) != 42 {
		t.Fatalf("delay 应 42: %+v", dl)
	}
	decodeResult(t, pluginCall(t, hc, 12, "proxy", "mode", map[string]any{"mode": "global", "profile": "online"}, 15*time.Second))
	rl := decodeResult(t, pluginCall(t, hc, 13, "proxy", "rules", map[string]any{"profile": "online"}, 15*time.Second))
	if rl["count"].(float64) != 1 {
		t.Fatalf("rules 应 1 条: %+v", rl)
	}
	mu.Lock()
	sb, mb := lastSelectBody, lastModeBody
	mu.Unlock()
	if !strings.Contains(sb, "node-a") {
		t.Fatalf("控制器未收到 select body: %q", sb)
	}
	if !strings.Contains(mb, `"global"`) {
		t.Fatalf("控制器未收到 mode body: %q", mb)
	}

	// 负例：参数边界。
	badSel := pluginCall(t, hc, 14, "proxy", "select", map[string]any{"group": "GLOBAL", "profile": "online"}, 15*time.Second)
	if badSel.Error == nil || badSel.Error.Code != -32602 {
		t.Fatalf("select 缺 name 应 -32602: %+v", badSel.Error)
	}
	badMode := pluginCall(t, hc, 15, "proxy", "mode", map[string]any{"mode": "weird", "profile": "online"}, 15*time.Second)
	if badMode.Error == nil || badMode.Error.Code != -32602 {
		t.Fatalf("非法 mode 应 -32602: %+v", badMode.Error)
	}
}

// TestProxySysproxyAndMihomo 系统代理开关（fake reg.exe 替身，不触碰真实
// 注册表）+ mihomo 按需下载（Range 分块 + sha256）+ 权限拒绝负例。
func TestProxySysproxyAndMihomo(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("系统代理开关仅 Windows 实现")
	}
	// 注意：不把替身命名为 reg.exe（安全策略程序黑名单会拦截该文件名），
	// 而是经 proxy.json 的 sysproxyTool 显式配置指向 fakereg.exe（与
	// seat-query 显式工具候选同口径）。
	if _, err := os.Stat(fakeRegExe); err != nil {
		t.Fatalf("fake 工具未构建: %v", err)
	}
	regState := filepath.Join(t.TempDir(), "reg-state.json")

	mihomoBytes, err := os.ReadFile(fakeMihomoExe)
	if err != nil {
		t.Fatalf("读 fake mihomo.exe: %v", err)
	}
	mihomoSha := sha256Hex(mihomoBytes)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mihomo.exe" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		data := mihomoBytes
		rng := r.Header.Get("Range")
		if strings.HasPrefix(rng, "bytes=") {
			parts := strings.Split(strings.TrimPrefix(rng, "bytes="), "-")
			start, _ := strconv.Atoi(parts[0])
			end := len(data) - 1
			if len(parts) > 1 && parts[1] != "" {
				if e, err := strconv.Atoi(parts[1]); err == nil && e < end {
					end = e
				}
			}
			if start >= len(data) {
				w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
				return
			}
			chunk := data[start : end+1]
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(data)))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(chunk)
			return
		}
		_, _ = w.Write(data)
	}))
	defer srv.Close()

	root := t.TempDir()
	assembleGoPlugin(t, root, "proxy", proxyExe)
	cfgBytes, _ := json.Marshal(map[string]any{"sysproxyTool": fakeRegExe})
	writePluginData(t, root, "proxy", "proxy.json", string(cfgBytes))
	grantPerms(t, root, map[string][]string{"proxy": {"network", "execute_command", "file_write"}})
	inst := startOctd(t, root, "normal", map[string]string{
		"FAKEREG_STATE": regState,
	})
	hc := inst.client
	startPluginOK(t, hc, "proxy")

	// 正例：系统代理开关走 gate.execute_command（reg.exe 替身落状态文件）。
	on := decodeResult(t, pluginCall(t, hc, 1, "proxy", "sysproxy.on", map[string]any{}, 15*time.Second))
	if on["enabled"] != true || on["server"] != "127.0.0.1:7890" {
		t.Fatalf("sysproxy.on 结果不符: %+v", on)
	}
	st := decodeResult(t, pluginCall(t, hc, 2, "proxy", "sysproxy.status", map[string]any{}, 15*time.Second))
	if st["enabled"] != true || st["server"] != "127.0.0.1:7890" {
		t.Fatalf("sysproxy.status 应开启: %+v", st)
	}
	if b, err := os.ReadFile(regState); err != nil || !strings.Contains(string(b), "ProxyEnable") {
		t.Fatalf("fake reg 状态未落盘: %v %s", err, b)
	}
	off := decodeResult(t, pluginCall(t, hc, 3, "proxy", "sysproxy.off", map[string]any{}, 15*time.Second))
	if off["enabled"] != false {
		t.Fatalf("sysproxy.off 结果不符: %+v", off)
	}
	st2 := decodeResult(t, pluginCall(t, hc, 4, "proxy", "sysproxy.status", map[string]any{}, 15*time.Second))
	if st2["enabled"] != false {
		t.Fatalf("sysproxy.status 应关闭: %+v", st2)
	}

	// 负例：mihomo.ensure 离线默认拒绝；sha256 不符拒绝。
	offDl := pluginCall(t, hc, 5, "proxy", "mihomo.ensure", map[string]any{"url": srv.URL + "/mihomo.exe", "sha256": mihomoSha}, 15*time.Second)
	if offDl.Error == nil || offDl.Error.Code != -32005 {
		t.Fatalf("离线 mihomo.ensure 应 -32005: %+v", offDl.Error)
	}
	badSha := pluginCall(t, hc, 6, "proxy", "mihomo.ensure", map[string]any{
		"url": srv.URL + "/mihomo.exe", "sha256": strings.Repeat("0", 64), "profile": "online",
	}, 20*time.Second)
	if badSha.Error == nil || badSha.Error.Code != -32004 || !strings.Contains(badSha.Error.Msg, "sha256 校验失败") {
		t.Fatalf("sha256 不符应 -32004: %+v", badSha.Error)
	}

	// 正例：online profile 下载 + 校验 + 写入；mihomo.version 执行 -v。
	ens := decodeResult(t, pluginCall(t, hc, 7, "proxy", "mihomo.ensure", map[string]any{
		"url": srv.URL + "/mihomo.exe", "sha256": mihomoSha, "profile": "online",
	}, 20*time.Second))
	if ens["verified"] != true || ens["sha256"] != mihomoSha {
		t.Fatalf("mihomo.ensure 结果不符: %+v", ens)
	}
	ver := decodeResult(t, pluginCall(t, hc, 8, "proxy", "mihomo.version", map[string]any{}, 15*time.Second))
	if !strings.Contains(fmt.Sprint(ver["version"]), "Mihomo Meta") {
		t.Fatalf("mihomo.version 结果不符: %+v", ver)
	}

	// 负例：未授权权限位时联网/执行被拒（-32005）。
	root2 := t.TempDir()
	assembleGoPlugin(t, root2, "proxy", proxyExe)
	grantPerms(t, root2, map[string][]string{"proxy": {}})
	inst2 := startOctd(t, root2, "normal", map[string]string{
		"FAKEREG_STATE": regState,
	})
	hc2 := inst2.client
	startPluginOK(t, hc2, "proxy")
	denied := pluginCall(t, hc2, 1, "proxy", "sysproxy.on", map[string]any{}, 15*time.Second)
	if denied.Error == nil || denied.Error.Code != -32005 {
		t.Fatalf("未授权 sysproxy.on 应 -32005: %+v", denied.Error)
	}
	deniedNet := pluginCall(t, hc2, 2, "proxy", "mihomo.ensure", map[string]any{
		"url": srv.URL + "/mihomo.exe", "sha256": mihomoSha, "profile": "online",
	}, 15*time.Second)
	if deniedNet.Error == nil || deniedNet.Error.Code != -32005 {
		t.Fatalf("未授权 mihomo.ensure 应 -32005: %+v", deniedNet.Error)
	}
}

// ── sync ─────────────────────────────────────────────────────────

// TestSyncDeclarationValidate 声明/设置面正负例。
func TestSyncDeclarationValidate(t *testing.T) {
	root := t.TempDir()
	assembleGoPlugin(t, root, "sync", syncExe)
	grantPerms(t, root, map[string][]string{})
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client
	startPluginOK(t, hc, "sync")

	st := decodeResult(t, pluginCall(t, hc, 1, "sync", "state", map[string]any{}, 15*time.Second))
	if st["engine"] != "host:clipboard-sync" || st["engineOwner"] != "host-main" ||
		st["intervalKey"] != "clipboardSyncMs" || st["event"] != "clipboard.changed" {
		t.Fatalf("state 声明不符: %+v", st)
	}
	if ps, _ := st["permissions"].([]any); len(ps) != 0 {
		t.Fatalf("sync 权限面应为空: %+v", st["permissions"])
	}
	if ec, _ := st["escapeChannels"].([]any); len(ec) != 0 {
		t.Fatalf("sync 不应声明逃逸通道: %+v", st["escapeChannels"])
	}

	ev := decodeResult(t, pluginCall(t, hc, 2, "sync", "events", map[string]any{}, 15*time.Second))
	evs, _ := ev["events"].([]any)
	if len(evs) != 1 || evs[0].(map[string]any)["type"] != "clipboard.changed" {
		t.Fatalf("events 契约不符: %+v", ev)
	}

	// 正例：校验并规范化候选设置。
	v := decodeResult(t, pluginCall(t, hc, 3, "sync", "validate", map[string]any{
		"intervalMs": 500, "deviceName": "  office  ", "enabled": true,
	}, 15*time.Second))
	n, _ := v["normalized"].(map[string]any)
	if n["intervalMs"].(float64) != 500 || n["deviceName"] != "office" || n["maxTextBytes"].(float64) != 1048576 {
		t.Fatalf("validate 规范化不符: %+v", v)
	}

	// 负例：越界/非法类型/未知字段。
	for i, bad := range []map[string]any{
		{"intervalMs": 400},
		{"intervalMs": 60001},
		{"intervalMs": 1.5},
		{"enabled": "yes"},
		{"maxTextBytes": 0},
		{"deviceName": strings.Repeat("字", 65)},
		{"unknownField": 1},
	} {
		r := pluginCall(t, hc, 10+i, "sync", "validate", bad, 15*time.Second)
		if r.Error == nil || r.Error.Code != -32602 {
			t.Fatalf("validate 负例 %v 应 -32602: %+v", bad, r.Error)
		}
	}
}

// TestSyncBoundaryStatic 引擎接线不破坏宿主既有模块边界 + 插件无逃逸通道（判据 3）。
func TestSyncBoundaryStatic(t *testing.T) {
	// ① manifest 声明面：permissions 空 + net=false。
	raw, err := os.ReadFile(filepath.Join(repoRoot, "plugins", "sync", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var mf struct {
		Permissions []string `json:"permissions"`
		Net         bool     `json:"net"`
	}
	if err := json.Unmarshal(raw, &mf); err != nil {
		t.Fatal(err)
	}
	if len(mf.Permissions) != 0 || mf.Net {
		t.Fatalf("sync manifest 应 permissions=[] net=false: %+v", mf)
	}

	// ② 插件源码无逃逸通道：不调 gate、不起进程、不建 socket、不联网。
	entries, err := os.ReadDir(filepath.Join(repoRoot, "plugins", "sync"))
	if err != nil {
		t.Fatal(err)
	}
	forbidden := []string{"gate.", "Gate()", "os/exec", "net.Dial", "net.Listen", "net/http", "http.Get", "http.Post"}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(repoRoot, "plugins", "sync", e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		for _, f := range forbidden {
			if strings.Contains(s, f) {
				t.Fatalf("sync 插件源码 %s 出现逃逸通道特征 %q", e.Name(), f)
			}
		}
	}

	// ③ 宿主引擎模块边界保持：clipboard-sync.ts 导出三函数 + 事件契约；
	//    index.ts 仍以 clipboardSyncMs 接线 startClipboardSync。
	eng, err := os.ReadFile(filepath.Join(repoRoot, "ui", "src", "main", "clipboard-sync.ts"))
	if err != nil {
		t.Fatal(err)
	}
	es := string(eng)
	for _, needle := range []string{
		"export function startClipboardSync", "export function stopClipboardSync",
		"export function hostWriteText", "clipboard.changed",
	} {
		if !strings.Contains(es, needle) {
			t.Fatalf("宿主 clipboard-sync.ts 缺 %q（引擎边界被破坏）", needle)
		}
	}
	idx, err := os.ReadFile(filepath.Join(repoRoot, "ui", "src", "main", "index.ts"))
	if err != nil {
		t.Fatal(err)
	}
	is := string(idx)
	if !strings.Contains(is, "startClipboardSync(") || !strings.Contains(is, "clipboardSyncMs") {
		t.Fatalf("宿主 index.ts 未保持 clipboard-sync 接线（startClipboardSync/clipboardSyncMs）")
	}
}

// ── oim ──────────────────────────────────────────────────────────

// mockBroker 是 oimd broker 的 TCP JSON-lines 语义替身（无真实 TSF/librime
// 环境时承载双向通道 + 上行事件语义）。
type mockBroker struct {
	ln      net.Listener
	mu      sync.Mutex
	lexicon map[string]string // word -> code
	history []string
	commits []string
	hotkeys map[string]string
	conns   []net.Conn
	closed  bool
}

func startMockBroker(t *testing.T) *mockBroker {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("mock broker listen: %v", err)
	}
	mb := &mockBroker{ln: ln, lexicon: map[string]string{}, hotkeys: map[string]string{}}
	t.Cleanup(func() { mb.close() })
	go mb.acceptLoop()
	return mb
}

func (m *mockBroker) addr() string { return m.ln.Addr().String() }

func (m *mockBroker) close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	conns := m.conns
	m.mu.Unlock()
	_ = m.ln.Close()
	for _, c := range conns {
		_ = c.Close()
	}
}

func (m *mockBroker) acceptLoop() {
	for {
		conn, err := m.ln.Accept()
		if err != nil {
			return
		}
		m.mu.Lock()
		m.conns = append(m.conns, conn)
		m.mu.Unlock()
		go m.serve(conn)
	}
}

func (m *mockBroker) writeLine(conn net.Conn, v any) {
	b, _ := json.Marshal(v)
	_, _ = conn.Write(append(b, '\n'))
}

func (m *mockBroker) serve(conn net.Conn) {
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		var req struct {
			ID     int64          `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if json.Unmarshal(sc.Bytes(), &req) != nil {
			continue
		}
		var result any
		var errObj map[string]any
		m.mu.Lock()
		switch req.Method {
		case "engine.status":
			result = map[string]any{"engine": "librime-mock", "schema": "luna_pinyin", "ready": true}
		case "candidates":
			input, _ := req.Params["input"].(string)
			result = map[string]any{"input": input, "candidates": []map[string]any{
				{"word": "你好", "code": "nihao"}, {"word": input + "!", "code": input},
			}}
		case "commit":
			text, _ := req.Params["text"].(string)
			m.commits = append(m.commits, text)
			m.history = append(m.history, text)
			result = map[string]any{"ok": true, "committed": text}
		case "lexicon.add":
			word, _ := req.Params["word"].(string)
			code, _ := req.Params["code"].(string)
			m.lexicon[word] = code
			result = map[string]any{"ok": true, "count": len(m.lexicon)}
		case "lexicon.list":
			entries := make([]map[string]any, 0, len(m.lexicon))
			for w, c := range m.lexicon {
				entries = append(entries, map[string]any{"word": w, "code": c})
			}
			result = map[string]any{"entries": entries, "count": len(entries)}
		case "lexicon.remove":
			word, _ := req.Params["word"].(string)
			if _, ok := m.lexicon[word]; !ok {
				errObj = map[string]any{"code": -32004, "message": "词条不存在: " + word}
			} else {
				delete(m.lexicon, word)
				result = map[string]any{"ok": true, "count": len(m.lexicon)}
			}
		case "lexicon.import":
			n := 0
			if entries, ok := req.Params["entries"].([]any); ok {
				for _, e := range entries {
					em, _ := e.(map[string]any)
					w, _ := em["word"].(string)
					c, _ := em["code"].(string)
					m.lexicon[w] = c
					n++
				}
			}
			result = map[string]any{"ok": true, "imported": n}
		case "deploy":
			result = map[string]any{"ok": true, "deployed": true, "hotkeys": len(m.hotkeys)}
		case "hotkey.set":
			key, _ := req.Params["key"].(string)
			combo, _ := req.Params["combo"].(string)
			m.hotkeys[key] = combo
			result = map[string]any{"ok": true, "key": key, "combo": combo}
		case "clipboard.bridge":
			result = map[string]any{"ok": true, "bridged": true}
		case "history.list":
			result = map[string]any{"entries": m.history, "count": len(m.history)}
		case "history.clear":
			m.history = nil
			result = map[string]any{"ok": true, "count": 0}
		default:
			errObj = map[string]any{"code": -32004, "message": "unknown method: " + req.Method}
		}
		text, _ := req.Params["text"].(string)
		m.mu.Unlock()
		if errObj != nil {
			m.writeLine(conn, map[string]any{"id": req.ID, "error": errObj})
			continue
		}
		m.writeLine(conn, map[string]any{"id": req.ID, "result": result})
		// commit 后 broker 主动推上行事件（双向通道：下行 RPC + 上行事件）。
		if req.Method == "commit" {
			m.writeLine(conn, map[string]any{"event": "commit", "data": map[string]any{"text": text}})
		}
	}
}

// TestOimMockBrokerBidirectional 双向通道最小连通（判据 4）：
// 下行 RPC（engine.status/candidates/lexicon/hotkey/deploy/clipboard.bridge/
// history/commit）+ 上行事件广播（oim.event）。
func TestOimMockBrokerBidirectional(t *testing.T) {
	mb := startMockBroker(t)

	root := t.TempDir()
	assembleGoPlugin(t, root, "oim", oimExe)
	writePluginData(t, root, "oim", "oim.json", fmt.Sprintf(`{"brokerAddr":%q}`, mb.addr()))
	grantPerms(t, root, map[string][]string{})
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client
	startPluginOK(t, hc, "oim")

	st := decodeResult(t, pluginCall(t, hc, 1, "oim", "state", map[string]any{}, 15*time.Second))
	if st["brokerAddr"] != mb.addr() || st["connected"] != false {
		t.Fatalf("初始 state 不符: %+v", st)
	}
	if ps, _ := st["permissions"].([]any); len(ps) != 0 {
		t.Fatalf("oim 权限面应为空（最小权限）: %+v", st["permissions"])
	}

	// 显式 connect + engine.status。
	cn := decodeResult(t, pluginCall(t, hc, 2, "oim", "connect", map[string]any{}, 15*time.Second))
	if cn["connected"] != true {
		t.Fatalf("connect 结果不符: %+v", cn)
	}
	es := decodeResult(t, pluginCall(t, hc, 3, "oim", "engine.status", map[string]any{}, 15*time.Second))
	if es["engine"] != "librime-mock" || es["ready"] != true {
		t.Fatalf("engine.status 结果不符: %+v", es)
	}

	// 候选词（下行 RPC）。
	cand := decodeResult(t, pluginCall(t, hc, 4, "oim", "candidates", map[string]any{"input": "nihao"}, 15*time.Second))
	cs, _ := cand["candidates"].([]any)
	if len(cs) != 2 || cs[0].(map[string]any)["word"] != "你好" {
		t.Fatalf("candidates 结果不符: %+v", cand)
	}

	// 词库：add → list → import → remove。
	decodeResult(t, pluginCall(t, hc, 5, "oim", "lexicon.add", map[string]any{"word": "超级软件", "code": "cjruanjian"}, 15*time.Second))
	ll := decodeResult(t, pluginCall(t, hc, 6, "oim", "lexicon.list", map[string]any{}, 15*time.Second))
	if ll["count"].(float64) != 1 {
		t.Fatalf("lexicon.list 应 1 条: %+v", ll)
	}
	im := decodeResult(t, pluginCall(t, hc, 7, "oim", "lexicon.import", map[string]any{
		"entries": []map[string]any{{"word": "甲"}, {"word": "乙"}},
	}, 15*time.Second))
	if im["imported"].(float64) != 2 {
		t.Fatalf("lexicon.import 应 2 条: %+v", im)
	}
	decodeResult(t, pluginCall(t, hc, 8, "oim", "lexicon.remove", map[string]any{"word": "甲"}, 15*time.Second))
	// 负例：删除不存在词条 → broker 错误原样透传 -32004。
	badRm := pluginCall(t, hc, 9, "oim", "lexicon.remove", map[string]any{"word": "不存在"}, 15*time.Second)
	if badRm.Error == nil || badRm.Error.Code != -32004 {
		t.Fatalf("删除不存在词条应 -32004: %+v", badRm.Error)
	}

	// 热键部署 / 剪贴板桥 / 上屏历史。
	decodeResult(t, pluginCall(t, hc, 10, "oim", "hotkey.set", map[string]any{"key": "toggle", "combo": "Ctrl+Space"}, 15*time.Second))
	dp := decodeResult(t, pluginCall(t, hc, 11, "oim", "deploy", map[string]any{}, 15*time.Second))
	if dp["deployed"] != true {
		t.Fatalf("deploy 结果不符: %+v", dp)
	}
	cb := decodeResult(t, pluginCall(t, hc, 12, "oim", "clipboard.bridge", map[string]any{"text": "剪贴板内容"}, 15*time.Second))
	if cb["bridged"] != true {
		t.Fatalf("clipboard.bridge 结果不符: %+v", cb)
	}

	// commit → broker 记录 + 上行事件广播（oim.event）。
	cm := decodeResult(t, pluginCall(t, hc, 13, "oim", "commit", map[string]any{"text": "你好世界"}, 15*time.Second))
	if cm["committed"] != "你好世界" {
		t.Fatalf("commit 结果不符: %+v", cm)
	}
	evRaw, ok := waitEventData(t, hc, "oim.event", 5*time.Second)
	if !ok {
		t.Fatal("未收到 oim.event 上行广播")
	}
	var ev struct {
		Event string         `json:"event"`
		Data  map[string]any `json:"data"`
	}
	if err := json.Unmarshal(evRaw, &ev); err != nil || ev.Event != "commit" || ev.Data["text"] != "你好世界" {
		t.Fatalf("oim.event 载荷不符: %v %s", err, evRaw)
	}
	evs := decodeResult(t, pluginCall(t, hc, 14, "oim", "events", map[string]any{}, 15*time.Second))
	if evs["count"].(float64) < 1 {
		t.Fatalf("events 缓冲应 ≥1: %+v", evs)
	}

	hl := decodeResult(t, pluginCall(t, hc, 15, "oim", "history.list", map[string]any{}, 15*time.Second))
	if hl["count"].(float64) != 1 {
		t.Fatalf("history.list 应 1 条: %+v", hl)
	}
	decodeResult(t, pluginCall(t, hc, 16, "oim", "history.clear", map[string]any{}, 15*time.Second))
	hl2 := decodeResult(t, pluginCall(t, hc, 17, "oim", "history.list", map[string]any{}, 15*time.Second))
	if hl2["count"].(float64) != 0 {
		t.Fatalf("history.clear 后应 0: %+v", hl2)
	}

	// 负例：非回环地址拒绝（-32602）；空输入 -32602；limit 越界 -32602。
	remote := pluginCall(t, hc, 18, "oim", "connect", map[string]any{"addr": "10.0.0.1:9999"}, 15*time.Second)
	if remote.Error == nil || remote.Error.Code != -32602 || !strings.Contains(remote.Error.Msg, "回环") {
		t.Fatalf("非回环地址应 -32602: %+v", remote.Error)
	}
	empty := pluginCall(t, hc, 19, "oim", "candidates", map[string]any{"input": "  "}, 15*time.Second)
	if empty.Error == nil || empty.Error.Code != -32602 {
		t.Fatalf("空 input 应 -32602: %+v", empty.Error)
	}
	badLimit := pluginCall(t, hc, 20, "oim", "history.list", map[string]any{"limit": 999}, 15*time.Second)
	if badLimit.Error == nil || badLimit.Error.Code != -32602 {
		t.Fatalf("limit 越界应 -32602: %+v", badLimit.Error)
	}

	// disconnect 后 state 回落未连接。
	decodeResult(t, pluginCall(t, hc, 21, "oim", "disconnect", map[string]any{}, 15*time.Second))
	st2 := decodeResult(t, pluginCall(t, hc, 22, "oim", "state", map[string]any{}, 15*time.Second))
	if st2["connected"] != false {
		t.Fatalf("disconnect 后应未连接: %+v", st2)
	}
}

// TestOimBrokerDown broker 不在线时明确报错且插件不崩（边界）。
func TestOimBrokerDown(t *testing.T) {
	// 拿一个已关闭的空闲端口，确保拨号失败。
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadAddr := ln.Addr().String()
	_ = ln.Close()

	root := t.TempDir()
	assembleGoPlugin(t, root, "oim", oimExe)
	writePluginData(t, root, "oim", "oim.json", fmt.Sprintf(`{"brokerAddr":%q}`, deadAddr))
	grantPerms(t, root, map[string][]string{})
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client
	startPluginOK(t, hc, "oim")

	bad := pluginCall(t, hc, 1, "oim", "engine.status", map[string]any{}, 15*time.Second)
	if bad.Error == nil || bad.Error.Code != -32004 || !strings.Contains(bad.Error.Msg, "broker") {
		t.Fatalf("broker 不在线应 -32004: %+v", bad.Error)
	}
	st := decodeResult(t, pluginCall(t, hc, 2, "oim", "state", map[string]any{}, 15*time.Second))
	if st["connected"] != false || st["lastError"] == "" {
		t.Fatalf("broker 不在线 state 应记录 lastError: %+v", st)
	}
}
