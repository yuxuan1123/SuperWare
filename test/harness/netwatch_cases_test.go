// netwatch_cases_test.go：M6 D1 netwatch 迁移用例（PROBLEMS 257）——
//   - TestNetwatchEventsList：真实起 netwatch 进程（load_mode=always，官方 SDK 重接）
//     → set_gateway 127.0.0.1（本机回环，不依赖外网）→ status 在线 → events 列表正例
//     → 非法网关负例 → clear。
//   - TestNetwatchDisconnectEvent：gateway 置 192.0.2.1（TEST-NET-1 不可达）→ 真实
//     ping 连续失败 → 状态 offline + 断连事件落 events 列表 + 广播 netwatch.event(down)。
package harness

import (
	"strings"
	"testing"
	"time"
)

func TestNetwatchEventsList(t *testing.T) {
	root := t.TempDir()
	assembleNodePlugin(t, root, "netwatch")
	grantPerms(t, root, map[string][]string{"netwatch": {"network"}})
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client
	// load_mode=always：等 running。
	deadline := time.Now().Add(10 * time.Second)
	for {
		resp, err := hc.call(1, "plugin.list", map[string]any{}, 5*time.Second)
		if err == nil && resp.Error == nil && strings.Contains(string(resp.Result), `"netwatch"`) &&
			strings.Contains(string(resp.Result), `"running"`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("netwatch 未在 10s 内进入 running")
		}
		time.Sleep(200 * time.Millisecond)
	}
	// set_gateway：本机回环网关（ping 127.0.0.1 稳定成功）。
	sg := decodeResult(t, pluginCall(t, hc, 2, "netwatch", "set_gateway", map[string]any{"gateway": "127.0.0.1"}, 15*time.Second))
	if sg["gateway"] != "127.0.0.1" || sg["online"] != true {
		t.Fatalf("set_gateway 127.0.0.1 应在线: %+v", sg)
	}
	st := decodeResult(t, pluginCall(t, hc, 3, "netwatch", "status", map[string]any{}, 15*time.Second))
	if st["ok"] != true || st["gateway"] != "127.0.0.1" || st["gatewaySource"] != "config" {
		t.Fatalf("status 字段不符: %+v", st)
	}
	if s, _ := st["state"].(string); s != "online" && s != "unknown" {
		t.Fatalf("state 应 online/unknown: %+v", st["state"])
	}
	// events 列表正例（空集也可，字段结构必须完整）。
	ev := decodeResult(t, pluginCall(t, hc, 4, "netwatch", "events", map[string]any{"days": 7, "limit": 20}, 15*time.Second))
	if ev["ok"] != true || ev["days"] != float64(7) {
		t.Fatalf("events 列表字段不符: %+v", ev)
	}
	if arr, ok := ev["events"].([]any); !ok || arr == nil {
		t.Fatalf("events.events 应为数组: %+v", ev)
	}
	if _, ok := ev["count"].(float64); !ok {
		t.Fatalf("events.count 缺失: %+v", ev)
	}
	// 非法网关参数负例。
	bad := decodeResult(t, pluginCall(t, hc, 5, "netwatch", "set_gateway", map[string]any{"gateway": "not-an-ip"}, 15*time.Second))
	if bad["ok"] != false || bad["error"] == nil {
		t.Fatalf("非法网关应 ok:false + error: %+v", bad)
	}
	// clear 正例。
	cl := decodeResult(t, pluginCall(t, hc, 6, "netwatch", "clear", map[string]any{}, 15*time.Second))
	if cl["ok"] != true || cl["cleared"] != true {
		t.Fatalf("clear 失败: %+v", cl)
	}
}

func TestNetwatchDisconnectEvent(t *testing.T) {
	root := t.TempDir()
	assembleNodePlugin(t, root, "netwatch")
	grantPerms(t, root, map[string][]string{"netwatch": {"network"}})
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client
	// 等 running。
	deadline := time.Now().Add(10 * time.Second)
	for {
		resp, err := hc.call(1, "plugin.list", map[string]any{}, 5*time.Second)
		if err == nil && resp.Error == nil && strings.Contains(string(resp.Result), `"netwatch"`) &&
			strings.Contains(string(resp.Result), `"running"`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("netwatch 未在 10s 内进入 running")
		}
		time.Sleep(200 * time.Millisecond)
	}
	// 事件监听：断连翻转广播 netwatch.event(kind=down)。
	evCh := make(chan map[string]any, 1)
	go func() {
		if ev, ok := hc.waitCustomEvent("netwatch.event", 20*time.Second); ok {
			evCh <- ev
		}
	}()
	// 不可达网关（TEST-NET-1）→ 连续 2 次 ping 失败（间隔 1s）→ offline + 断连事件。
	sg := decodeResult(t, pluginCall(t, hc, 2, "netwatch", "set_gateway", map[string]any{"gateway": "192.0.2.1"}, 15*time.Second))
	if sg["gateway"] != "192.0.2.1" || sg["online"] != false {
		t.Fatalf("set_gateway 192.0.2.1 应离线: %+v", sg)
	}
	// 轮询 status 等 offline（最多 15s：2 次失败阈值 + ping 超时）。
	var last map[string]any
	offlineAt := time.Time{}
	pollEnd := time.Now().Add(15 * time.Second)
	for time.Now().Before(pollEnd) {
		last = decodeResult(t, pluginCall(t, hc, 3, "netwatch", "status", map[string]any{}, 15*time.Second))
		if last["state"] == "offline" {
			offlineAt = time.Now()
			break
		}
		time.Sleep(400 * time.Millisecond)
	}
	if offlineAt.IsZero() {
		t.Fatalf("15s 内未进入 offline（last=%+v）", last)
	}
	// events 列表应含 ongoing 断连事件（gateway=192.0.2.1, end=null）。
	ev := decodeResult(t, pluginCall(t, hc, 4, "netwatch", "events", map[string]any{"days": 7, "limit": 50}, 15*time.Second))
	arr, _ := ev["events"].([]any)
	if len(arr) == 0 {
		t.Fatalf("断连后 events 列表为空: %+v", ev)
	}
	foundHang := false
	for _, it := range arr {
		m, _ := it.(map[string]any)
		if m["gateway"] == "192.0.2.1" && m["ongoing"] == true && m["end"] == nil {
			foundHang = true
		}
	}
	if !foundHang {
		t.Fatalf("events 未含 192.0.2.1 的 ongoing 断连事件: %+v", arr)
	}
	// 广播事件 netwatch.event kind=down。
	select {
	case e := <-evCh:
		if e["kind"] != "down" || e["gateway"] != "192.0.2.1" {
			t.Fatalf("netwatch.event 载荷不符: %+v", e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("未收到 netwatch.event(down) 广播")
	}
}
