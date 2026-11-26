package app

// 集成测试：装配 → RegisterAll → auth 行 → StartAll → 关闭阶梯。
// 用最小 go 形态插件 fixture（脚本式 stdin/stdout）验证运行时闭环。

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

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

// TestAuthLineAndHostHello 端到端验证 §5.4：读 auth 行 → 连接 → kernel.hello
// → kernel.ping → 断连后内核继续存活。
// 通过重定向 stdout 捕获 auth 行成本高；改为直接测试 ipc 服务面（见 ipc 包级
// 测试或 harness）。此处只验证装配不崩、日志轮转与 registry 结构。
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
	// 连接 + kernel.hello + kernel.ping 闭环。
	conn, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", itoa(parsed.Auth.Port)))
	if err != nil {
		t.Fatalf("连接失败: %v", err)
	}
	defer conn.Close()
	go a.ipc.Serve(context.Background())
	hello, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "kernel.hello",
		"params": map[string]any{"client": "octplugin-host", "token": parsed.Auth.Token},
	})
	if _, err := conn.Write(append(hello, '\n')); err != nil {
		t.Fatal(err)
	}
	r := bufio.NewReader(conn)
	ping, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 2, "method": "kernel.ping"})
	if _, err := conn.Write(append(ping, '\n')); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	line2, err := r.ReadBytes('\n')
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

func itoa(n int) string {
	return fmt.Sprint(n)
}
