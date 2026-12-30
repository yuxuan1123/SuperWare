// m6_host_cases_test.go：M6 段 A 判据用例——
//   - TestM6OverlayBridgeStatic：overlay 事件归属转发 / 选区穿透切换 / 无私有通道静态约束；
//   - TestM6HostSecretsRPC：E1 宿主凭据 RPC 正负例 + 明文不回显/不落盘日志/审计。
package harness

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func readRepoFile(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot, rel))
	if err != nil {
		t.Fatalf("读 %s: %v", rel, err)
	}
	return string(b)
}

func mustContain(t *testing.T, src, what, needle string) {
	t.Helper()
	if !strings.Contains(src, needle) {
		t.Errorf("%s 缺少 %q", what, needle)
	}
}

func mustNotContain(t *testing.T, src, what, needle string) {
	t.Helper()
	if strings.Contains(src, needle) {
		t.Errorf("%s 不得包含 %q（越权/私有通道）", what, needle)
	}
}

// TestM6OverlayBridgeStatic：A1 静态约束。
func TestM6OverlayBridgeStatic(t *testing.T) {
	bridge := readRepoFile(t, "ui/src/main/bridge.ts")
	overlay := readRepoFile(t, "ui/src/main/overlay.ts")
	preload := readRepoFile(t, "ui/src/preload/overlay.ts")
	sel := readRepoFile(t, "plugins/translate_overlay/ui/sel.js")
	mainJS := readRepoFile(t, "plugins/translate_overlay/main.js")

	// 1) 事件归属过滤：仅 source === pluginId 转发标准桥 evt 帧。
	mustContain(t, bridge, "bridge.ts", "export function pluginEventFrame")
	mustContain(t, bridge, "bridge.ts", "ev.source !== pluginId")
	mustContain(t, overlay, "overlay.ts", "pluginEventFrame")
	mustContain(t, overlay, "overlay.ts", "forwardOverlayKernelEvent")
	mustContain(t, overlay, "overlay.ts", "deps.kernel.onEvent")
	mustContain(t, overlay, "overlay.ts", "overlay:frame-msg")

	// 2) 穿透状态切换：默认固定穿透；interactive 关穿透；close/取消恢复。
	mustContain(t, overlay, "overlay.ts", "setIgnoreMouseEvents(!interactive, { forward: true })")
	mustContain(t, overlay, "overlay.ts", "win.setIgnoreMouseEvents(true, { forward: true })")
	mustContain(t, overlay, "overlay.ts", "applyOverlayInteractive(pluginId, false)")
	mustContain(t, preload, "preload/overlay.ts", "overlay:set-interactive")
	mustContain(t, sel, "sel.js", "translate.select.begin")
	mustContain(t, sel, "sel.js", "translate.select.reset")
	mustContain(t, sel, "sel.js", "setInteractive(true)")
	mustContain(t, sel, "sel.js", "setInteractive(false)")
	mustContain(t, mainJS, "translate_overlay/main.js", "translate.select.reset")

	// 3) 禁私有通道：overlay 无直连内核/WS/额外 RPC 通道；内核调用仍走标准桥 dispatchFrameRpc。
	mustContain(t, overlay, "overlay.ts", "dispatchFrameRpc")
	for _, bad := range []string{"ws://", "new WebSocket", "net.request", "ipcRenderer.send('kernel:", "ipcRenderer.send(\"kernel:", "ipcRenderer.sendSync"} {
		mustNotContain(t, overlay, "overlay.ts", bad)
		mustNotContain(t, preload, "preload/overlay.ts", bad)
	}
	// preload 唯一 send 通道 = 标准桥帧 overlay:frame-msg（非内核私有通道）。
	if got := strings.Count(preload, "ipcRenderer.send("); got != 1 {
		t.Errorf("preload/overlay.ts 应只有 1 处 ipcRenderer.send（overlay:frame-msg 标准桥），got %d", got)
	}
	mustContain(t, preload, "preload/overlay.ts", "ipcRenderer.send('overlay:frame-msg', msg)")
	mustNotContain(t, preload, "preload/overlay.ts", "require(")
	mustNotContain(t, preload, "preload/overlay.ts", "node:")
	mustNotContain(t, sel, "sel.js", "fetch(")
}

// scanNoSecret 递归扫描 root 下（跳过 plugins 二进制目录）所有文本文件不含 secret。
func scanNoSecret(t *testing.T, root, secret string) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "plugins" {
				return filepath.SkipDir
			}
			return nil
		}
		b, rerr := os.ReadFile(path)
		if rerr != nil {
			return nil
		}
		if strings.Contains(string(b), secret) {
			t.Errorf("明文凭据泄露到文件 %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("扫描落盘文件: %v", err)
	}
}

// TestM6HostSecretsRPC：E1 宿主凭据 RPC 正负例（A2）。
func TestM6HostSecretsRPC(t *testing.T) {
	root := t.TempDir()
	inst := startOctd(t, root, "default")
	hc := inst.client
	secret := "M6-SECRET-PLAINTEXT-9f3c1e7a"

	// 1) set：响应不回显明文。
	resp, err := hc.call("sec-set", "host.secrets.set", map[string]any{
		"pluginId": "home", "key": "CHECKIN_TOKEN", "value": secret,
	}, 10*time.Second)
	if err != nil {
		t.Fatalf("host.secrets.set: %v", err)
	}
	if resp.Error != nil {
		t.Fatalf("host.secrets.set 失败: %+v", resp.Error)
	}
	if strings.Contains(string(resp.Result), secret) {
		t.Fatalf("set 响应泄露明文: %s", resp.Result)
	}
	got := decodeResult(t, resp)
	if got["pluginId"] != "home" || got["key"] != "CHECKIN_TOKEN" || got["set"] != true {
		t.Fatalf("set 响应缺字段/错: %+v", got)
	}

	// 2) list：只见键名/已设置，不含明文。
	resp, err = hc.call("sec-list", "host.secrets.list", map[string]any{}, 10*time.Second)
	if err != nil {
		t.Fatalf("host.secrets.list: %v", err)
	}
	if resp.Error != nil {
		t.Fatalf("host.secrets.list 失败: %+v", resp.Error)
	}
	if strings.Contains(string(resp.Result), secret) {
		t.Fatalf("list 响应泄露明文: %s", resp.Result)
	}
	var rows []map[string]any
	if err := json.Unmarshal(resp.Result, &rows); err != nil {
		t.Fatalf("list 结果应为数组: %v（%s）", err, resp.Result)
	}
	if len(rows) != 1 || rows[0]["pluginId"] != "home" || rows[0]["key"] != "CHECKIN_TOKEN" || rows[0]["set"] != true {
		t.Fatalf("list 行不符: %+v", rows)
	}
	for _, r := range rows {
		if _, leaked := r["value"]; leaked {
			t.Fatalf("list 行不得含 value 字段: %+v", r)
		}
	}

	// 3) 明文不得出现在状态文件/日志（DPAPI 密文也须不含明文）。
	scanNoSecret(t, root, secret)

	// 4) 负例：缺 value / 非法 key / 非法 pluginId 均 -32602。
	for _, tc := range []struct {
		name   string
		method string
		params map[string]any
	}{
		{"missing-value", "host.secrets.set", map[string]any{"pluginId": "home", "key": "K"}},
		{"empty-value", "host.secrets.set", map[string]any{"pluginId": "home", "key": "K", "value": "   "}},
		{"bad-key", "host.secrets.set", map[string]any{"pluginId": "home", "key": "../escape", "value": "v"}},
		{"bad-plugin", "host.secrets.set", map[string]any{"pluginId": "../home", "key": "K", "value": "v"}},
	} {
		r, e := hc.call("neg-"+tc.name, tc.method, tc.params, 10*time.Second)
		if e != nil {
			t.Fatalf("%s 调用错误: %v", tc.name, e)
		}
		if r.Error == nil {
			t.Fatalf("%s 应被拒绝，实际成功: %s", tc.name, r.Result)
		}
	}

	// 5) remove：成功且幂等；list 为空；明文仍未落盘。
	for i := 0; i < 2; i++ {
		r, e := hc.call("sec-rm", "host.secrets.remove", map[string]any{
			"pluginId": "home", "key": "CHECKIN_TOKEN",
		}, 10*time.Second)
		if e != nil {
			t.Fatalf("host.secrets.remove[%d]: %v", i, e)
		}
		if r.Error != nil {
			t.Fatalf("host.secrets.remove[%d] 失败: %+v", i, r.Error)
		}
		rm := decodeResult(t, r)
		if rm["set"] != false {
			t.Fatalf("remove 响应 set 应 false: %+v", rm)
		}
	}
	resp, err = hc.call("sec-list2", "host.secrets.list", map[string]any{"pluginId": "home"}, 10*time.Second)
	if err != nil || resp.Error != nil {
		t.Fatalf("list after remove: err=%v respErr=%+v", err, resp.Error)
	}
	var rows2 []map[string]any
	if err := json.Unmarshal(resp.Result, &rows2); err != nil {
		t.Fatalf("list2 解析: %v", err)
	}
	if len(rows2) != 0 {
		t.Fatalf("remove 后列表应为空: %+v", rows2)
	}
	scanNoSecret(t, root, secret)

	// 6) 插件面不可达：OnPluginRequest 只接 sdk.busy/event.emit/gate.*/registry.*/$/stream.open，
	//    host.secrets.* 落默认 -32601（静态核验路由源码，避免与宿主面混淆）。
	rpcSrc := readRepoFile(t, "kernel/internal/lifecycle/rpc.go")
	mustContain(t, rpcSrc, "lifecycle/rpc.go", "func (p *Plugin) OnPluginRequest")
	mustNotContain(t, rpcSrc, "lifecycle/rpc.go", "host.secrets")
	mustContain(t, rpcSrc, "lifecycle/rpc.go", "p.respondMethodNotFound(id, method)")
}
