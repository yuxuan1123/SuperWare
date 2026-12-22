// cmd_dev.go：octctl dev —— 开发态装载指定插件目录到临时 OCT_ROOT，起 octd
// 并完成 WS 握手 + kernel.hello + plugin.list 校验（可选 plugin.call 冒烟）。
//
// 用法：
//
//	octctl dev <插件目录> [--octd <路径>] [--root <目录>] [--call <method>]
//	               [--params <json>] [--watch] [--timeout 30s] [--keep] [--json]
//
// 缺省单次执行（装载 → 起 octd → 握手 → 校验插件可见 → 退出并清理临时 root）；
// --watch 监听插件目录改动，改动后自动重装并重启 octd（「装→改→重装」一键）。
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gorilla/websocket"

	"superware/kernel/internal/lifecycle"
	"superware/kernel/internal/validate"
)

type devOptions struct {
	srcDir     string
	pluginID   string
	octdPath   string
	root       string
	tempRoot   bool
	callMethod string
	callParams any
	timeout    time.Duration
	keep       bool
	asJSON     bool
}

func runDev(args []string) int {
	dfs := flag.NewFlagSet("octctl dev", flag.ContinueOnError)
	dfs.SetOutput(os.Stderr)
	octdPath := dfs.String("octd", "", "octd 可执行文件路径（缺省 build/kernel/octd.exe 或 OCT_OCTD）")
	rootDir := dfs.String("root", "", "OCT_ROOT 目录（缺省临时目录）")
	callMethod := dfs.String("call", "", "握手后调用插件方法（plugin.call）")
	callParams := dfs.String("params", "{}", "plugin.call 的 params（JSON）")
	timeout := dfs.Duration("timeout", 30*time.Second, "octd 启动/握手超时")
	watch := dfs.Bool("watch", false, "监听插件目录改动并自动重载（Ctrl+C 退出）")
	keep := dfs.Bool("keep", false, "保留临时 OCT_ROOT（便于排查）")
	asJSON := dfs.Bool("json", false, "机器可读输出")
	dfs.Usage = func() {
		w := dfs.Output()
		fmt.Fprintln(w, "用法: octctl dev <插件目录> [--octd <路径>] [--root <目录>] [--call <method>] [--params <json>] [--watch] [--timeout 30s] [--keep] [--json]")
		fmt.Fprintln(w)
		dfs.PrintDefaults()
	}
	valueFlags := map[string]bool{
		"--octd": true, "-octd": true, "--root": true, "-root": true,
		"--call": true, "-call": true, "--params": true, "-params": true,
		"--timeout": true, "-timeout": true,
	}
	args = reorderKnown(args, valueFlags)
	if code, ok := parseFlagSet(dfs, args); !ok {
		return code
	}
	if dfs.NArg() != 1 {
		dfs.Usage()
		return 2
	}
	srcAbs, err := filepath.Abs(dfs.Arg(0))
	if err != nil {
		fmt.Fprintf(os.Stderr, "octctl dev: 解析插件目录失败: %v\n", err)
		return 1
	}
	if st, err := os.Stat(srcAbs); err != nil || !st.IsDir() {
		fmt.Fprintf(os.Stderr, "octctl dev: 不是插件目录: %s\n", dfs.Arg(0))
		return 1
	}
	if res := validate.ValidateDir(srcAbs, validate.ModeLoad); res.HasError() {
		fmt.Fprintln(os.Stderr, "octctl dev: 插件校验失败（§7.4 加载期）:")
		for _, i := range res.Errors() {
			fmt.Fprintf(os.Stderr, "  ERROR %s: %s\n", i.Path, i.Msg)
		}
		return 1
	}
	mf, err := lifecycle.LoadManifest(srcAbs)
	if err != nil {
		fmt.Fprintf(os.Stderr, "octctl dev: manifest 解析失败: %v\n", err)
		return 1
	}
	octd, err := locateOctd(*octdPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "octctl dev:", err)
		return 1
	}
	paramsVal := any(map[string]any{})
	if strings.TrimSpace(*callParams) != "" {
		if err := json.Unmarshal([]byte(*callParams), &paramsVal); err != nil {
			fmt.Fprintf(os.Stderr, "octctl dev: --params 不是合法 JSON: %v\n", err)
			return 2
		}
	}
	opt := devOptions{
		srcDir: srcAbs, pluginID: mf.ID, octdPath: octd,
		callMethod: *callMethod, callParams: paramsVal, timeout: *timeout,
		keep: *keep, asJSON: *asJSON,
	}
	if *rootDir != "" {
		abs, err := filepath.Abs(*rootDir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "octctl dev: 解析 --root 失败: %v\n", err)
			return 1
		}
		opt.root = abs
		if err := os.MkdirAll(abs, 0o755); err != nil {
			fmt.Fprintf(os.Stderr, "octctl dev: 创建 --root 失败: %v\n", err)
			return 1
		}
	} else {
		tmp, err := os.MkdirTemp("", "octctl-dev-*")
		if err != nil {
			fmt.Fprintf(os.Stderr, "octctl dev: 创建临时 OCT_ROOT 失败: %v\n", err)
			return 1
		}
		opt.root = tmp
		opt.tempRoot = true
	}
	if !*watch {
		code := runDevOnce(opt)
		cleanupDevRoot(opt)
		return code
	}
	return runDevWatch(opt)
}

// runDevOnce 单次装载 → 起 octd → 握手 → 校验插件可见（可选 call）→ 停止。
func runDevOnce(opt devOptions) int {
	sess, err := startDevSession(opt)
	if err != nil {
		fmt.Fprintln(os.Stderr, "octctl dev:", err)
		return 1
	}
	defer sess.stop()
	if !opt.asJSON {
		fmt.Printf("PASS octd 握手成功（port=%d），插件 %s 已装载\n", sess.port, opt.pluginID)
		fmt.Printf("  root: %s\n", opt.root)
		fmt.Printf("  plugin.list: id=%s state=%s\n", opt.pluginID, sess.pluginState)
		if sess.callResult != nil {
			fmt.Printf("  plugin.call %s → %s\n", opt.callMethod, string(sess.callResult))
		}
	} else {
		out := map[string]any{
			"pluginId": opt.pluginID, "port": sess.port, "root": opt.root,
			"state": sess.pluginState, "handshake": true,
		}
		if sess.callResult != nil {
			out["callResult"] = json.RawMessage(sess.callResult)
		}
		b, _ := json.MarshalIndent(out, "", "  ")
		fmt.Println(string(b))
	}
	return 0
}

// runDevWatch 监听插件目录改动：改动后停 octd → 重装 → 重启 octd 并握手。
func runDevWatch(opt devOptions) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	defer cleanupDevRoot(opt)
	fp, _ := dirFingerprint(opt.srcDir)
	sess, err := startDevSession(opt)
	if err != nil {
		fmt.Fprintln(os.Stderr, "octctl dev:", err)
		return 1
	}
	fmt.Printf("dev watch: 插件 %s 已装载（root=%s），监听改动（Ctrl+C 退出）\n", opt.pluginID, opt.root)
	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			if sess != nil {
				sess.stop()
			}
			fmt.Println("octctl dev: 退出")
			return 0
		case <-ticker.C:
			nfp, err := dirFingerprint(opt.srcDir)
			if err != nil || nfp == fp {
				continue
			}
			fp = nfp
			fmt.Println("检测到插件目录改动，重新装载…")
			if sess != nil {
				sess.stop()
				sess = nil
			}
			ns, err := startDevSession(opt)
			if err != nil {
				fmt.Fprintln(os.Stderr, "octctl dev: 重载失败:", err)
				continue
			}
			sess = ns
			fmt.Printf("重载完成：octd 握手成功（port=%d），插件 %s 可见（state=%s）\n", ns.port, opt.pluginID, ns.pluginState)
		}
	}
}

func cleanupDevRoot(opt devOptions) {
	if opt.tempRoot && !opt.keep {
		if err := removeAllRetry(opt.root, 2*time.Second); err != nil {
			fmt.Fprintf(os.Stderr, "octctl dev: 清理临时 root 失败（%s）: %v\n", opt.root, err)
		}
		return
	}
	if opt.keep {
		fmt.Printf("  OCT_ROOT 已保留: %s\n", opt.root)
	}
}

// devSession 是一次「插件已装入 root → octd 已启动 → WS 已握手」的会话。
type devSession struct {
	opt         devOptions
	cmd         *exec.Cmd
	ws          *websocket.Conn
	writeMu     sync.Mutex
	stderr      *bytes.Buffer
	port        int
	seq         int
	pluginState string
	callResult  json.RawMessage
}

// startDevSession 拷贝插件到 root/plugins/<id>，起 octd，读 auth 行，WS 握手，
// kernel.hello，plugin.list 校验（可选 plugin.call）。
func startDevSession(opt devOptions) (*devSession, error) {
	dest := filepath.Join(opt.root, "plugins", opt.pluginID)
	if err := removeAllRetry(dest, 2*time.Second); err != nil {
		return nil, fmt.Errorf("清理旧安装目录失败: %w", err)
	}
	if err := copyDirTree(opt.srcDir, dest, map[string]bool{".git": true, "__pycache__": true}, map[string]bool{".pyc": true}); err != nil {
		return nil, fmt.Errorf("拷贝插件到 %s 失败: %w", dest, err)
	}
	s := &devSession{opt: opt, stderr: &bytes.Buffer{}}
	s.cmd = exec.Command(opt.octdPath, "--root", opt.root)
	s.cmd.Env = os.Environ()
	s.cmd.Stderr = s.stderr
	stdout, err := s.cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("octd stdout 管道: %w", err)
	}
	if err := s.cmd.Start(); err != nil {
		return nil, fmt.Errorf("启动 octd 失败: %w", err)
	}
	type authMsg struct {
		port  int
		token string
		err   error
	}
	authCh := make(chan authMsg, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for sc.Scan() {
			line := sc.Text()
			if !strings.Contains(line, `"auth"`) {
				continue
			}
			var a struct {
				Auth struct {
					Port  int    `json:"port"`
					Token string `json:"token"`
				} `json:"auth"`
			}
			if err := json.Unmarshal([]byte(line), &a); err != nil {
				authCh <- authMsg{err: fmt.Errorf("解析 auth 行失败: %w（%s）", err, line)}
				return
			}
			authCh <- authMsg{port: a.Auth.Port, token: a.Auth.Token}
			for sc.Scan() { // 继续排空 stdout，避免管道阻塞
			}
			return
		}
		if err := sc.Err(); err != nil {
			authCh <- authMsg{err: err}
			return
		}
		authCh <- authMsg{err: fmt.Errorf("octd 在输出 auth 行前退出")}
	}()
	var auth authMsg
	select {
	case auth = <-authCh:
	case <-time.After(opt.timeout):
		s.stop()
		return nil, fmt.Errorf("等待 octd auth 行超时（%v）", opt.timeout)
	}
	if auth.err != nil {
		s.stop()
		return nil, fmt.Errorf("%v\nstderr: %s", auth.err, strings.TrimSpace(s.stderr.String()))
	}
	s.port = auth.port
	dialer := &websocket.Dialer{HandshakeTimeout: opt.timeout}
	u := fmt.Sprintf("ws://127.0.0.1:%d/ws?token=%s", auth.port, auth.token)
	ws, _, err := dialer.Dial(u, nil)
	if err != nil {
		s.stop()
		return nil, fmt.Errorf("连接 octd（WS %s）失败: %v\nstderr: %s", u, err, strings.TrimSpace(s.stderr.String()))
	}
	s.ws = ws
	if err := s.notify("kernel.hello", map[string]any{
		"client": "octplugin-host", "token": auth.token,
	}); err != nil {
		s.stop()
		return nil, fmt.Errorf("kernel.hello 发送失败: %w", err)
	}
	raw, err := s.call("plugin.list", map[string]any{}, opt.timeout)
	if err != nil {
		s.stop()
		return nil, fmt.Errorf("plugin.list 失败: %w", err)
	}
	var list []map[string]any
	if err := json.Unmarshal(raw, &list); err != nil {
		s.stop()
		return nil, fmt.Errorf("plugin.list 响应解析失败: %w", err)
	}
	found := false
	for _, p := range list {
		if p["id"] == opt.pluginID {
			found = true
			if st, ok := p["state"].(string); ok {
				s.pluginState = st
			}
		}
	}
	if !found {
		s.stop()
		return nil, fmt.Errorf("plugin.list 未见插件 %s（root=%s）", opt.pluginID, opt.root)
	}
	if opt.callMethod != "" {
		res, err := s.call("plugin.call", map[string]any{
			"pluginId": opt.pluginID, "method": opt.callMethod, "params": opt.callParams,
		}, opt.timeout)
		if err != nil {
			s.stop()
			return nil, fmt.Errorf("plugin.call %s 失败: %w", opt.callMethod, err)
		}
		s.callResult = res
	}
	return s, nil
}

func (s *devSession) stop() {
	if s.ws != nil {
		_ = s.ws.Close()
		s.ws = nil
	}
	cmd := s.cmd
	s.cmd = nil
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
		done := make(chan struct{})
		go func() {
			_ = cmd.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
	}
}

func (s *devSession) notify(method string, params any) error {
	b, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
	if err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.ws.WriteMessage(websocket.TextMessage, b)
}

type devEnvelope struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func (s *devSession) call(method string, params any, timeout time.Duration) (json.RawMessage, error) {
	s.seq++
	id := s.seq
	wantID := strconv.Itoa(id)
	b, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	if err != nil {
		return nil, err
	}
	s.writeMu.Lock()
	err = s.ws.WriteMessage(websocket.TextMessage, b)
	s.writeMu.Unlock()
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(timeout)
	for {
		_ = s.ws.SetReadDeadline(deadline)
		_, data, err := s.ws.ReadMessage()
		if err != nil {
			return nil, err
		}
		var env devEnvelope
		if json.Unmarshal(data, &env) != nil {
			continue
		}
		if string(env.ID) != wantID {
			// 内核→宿主请求：回 -32601；事件/通知：忽略。
			if env.Method != "" && len(env.ID) > 0 {
				resp, _ := json.Marshal(map[string]any{
					"jsonrpc": "2.0", "id": env.ID,
					"error": map[string]any{"code": -32601, "message": "octctl dev 未注册宿主处理器: " + env.Method},
				})
				s.writeMu.Lock()
				_ = s.ws.WriteMessage(websocket.TextMessage, resp)
				s.writeMu.Unlock()
			}
			continue
		}
		if env.Error != nil {
			return nil, fmt.Errorf("%s 返回错误（%d）: %s", method, env.Error.Code, env.Error.Message)
		}
		return env.Result, nil
	}
}
