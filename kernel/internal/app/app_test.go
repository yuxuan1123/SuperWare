package app

// 集成测试：装配 → RegisterAll → auth 行 → StartAll → 关闭阶梯。
// 用最小 go 形态插件 fixture（脚本式 stdin/stdout）验证运行时闭环。

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"superware/kernel/internal/config"
	"superware/kernel/pkg/protocol"
)

// writeFixturePlugin 在 root/plugins/<id>/ 写入最小插件（go 形态脚本 + manifest）。
// entry 用真实可执行：为测试可移植性，用当前测试进程自身（os.Executable）
// 不支持参数行为——改为写一个 .cmd/.bat？Windows 下 exec.Command 不能直接跑 .bat。
// 更稳的方案：entry 指向一个小 Go 程序由 harness 预编译（步骤 3 dev-build 产物）。
// 本测试因此只验证「装配 + 无插件启动 + auth 行 + 关闭」闭环，插件级闭环由
// test/harness 覆盖（步骤 3）。
func TestAppAssembleAndShutdown(t *testing.T) {
	root := t.TempDir()
	cfg := &config.Config{Root: root}
	a, err := New(cfg)
	if err != nil {
		t.Fatalf("装配失败: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(300 * time.Millisecond)
		cancel()
	}()
	if err := a.Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}
	// state/logs 与 state/registry.json 应已初始化（§6.1 ②④）。
	if _, err := os.Stat(filepath.Join(root, "state", "logs", "octd.jsonl")); err != nil {
		t.Errorf("日志文件未初始化: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "state", "registry.json")); err != nil {
		t.Errorf("registry 未初始化: %v", err)
	}
}

// TestAppNoPluginsAuthLine 端到端验证 §5.4：装配 → RegisterAll → auth 行
// → WS 连接（/ws + token 查询参数，M2 A 段）→ kernel.hello → kernel.ping。
func TestAppNoPluginsAuthLine(t *testing.T) {
	root := t.TempDir()
	cfg := &config.Config{Root: root}
	a, err := New(cfg)
	if err != nil {
		t.Fatalf("装配失败: %v", err)
	}
	t.Cleanup(a.log.Close)
	// 直接调用 RegisterAll + 验证 manager 空表。
	if err := a.mgr.RegisterAll(); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}
	if a.mgr.Count() != 0 {
		t.Fatalf("空 plugins/ 应登记 0 个插件")
	}
	// auth 行含 port 与 64 位 hex token（§2.4 32 字节 hex）。
	line := a.ipc.AuthLine()
	var parsed struct {
		Auth struct {
			Port  int    `json:"port"`
			Token string `json:"token"`
		} `json:"auth"`
	}
	if err := json.Unmarshal([]byte(line), &parsed); err != nil {
		t.Fatalf("auth 行非 JSON: %v（%s）", err, line)
	}
	if parsed.Auth.Port <= 0 {
		t.Fatalf("auth 行端口非法: %s", line)
	}
	if len(parsed.Auth.Token) != 64 {
		t.Fatalf("内核 token 应为 32 字节 hex（64 字符），got %d", len(parsed.Auth.Token))
	}
	go a.ipc.Serve(context.Background())
	// WS 连接（M2 A 段：/ws + token 查询参数）。
	u := fmt.Sprintf("ws://127.0.0.1:%d/ws?token=%s", parsed.Auth.Port, parsed.Auth.Token)
	ws, _, err := websocket.DefaultDialer.Dial(u, nil)
	if err != nil {
		t.Fatalf("WS 连接失败: %v", err)
	}
	defer ws.Close()
	hello, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "kernel.hello",
		"params": map[string]any{"client": "octplugin-host", "token": parsed.Auth.Token},
	})
	if err := ws.WriteMessage(websocket.TextMessage, hello); err != nil {
		t.Fatal(err)
	}
	ping, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 2, "method": "kernel.ping"})
	if err := ws.WriteMessage(websocket.TextMessage, ping); err != nil {
		t.Fatal(err)
	}
	_ = ws.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, line2, err := ws.ReadMessage()
	if err != nil {
		t.Fatalf("读响应失败: %v", err)
	}
	var resp protocol.Envelope
	if err := json.Unmarshal(line2, &resp); err != nil {
		t.Fatalf("响应解析: %v", err)
	}
	if string(resp.ID) != "2" || string(resp.Result) != `{"pong":true}` {
		t.Fatalf("kernel.ping 响应 = id:%s result:%s", resp.ID, resp.Result)
	}
}
