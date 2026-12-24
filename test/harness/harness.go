// harness.go：坏帧矩阵的装配、宿主客户端与断言辅助（非测试文件，
// 供 go build 与 cases.go 引用）。
package harness

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// ---- 全局构建产物（TestMain 一次构建，所有用例共享）----

var (
	repoRoot         string
	octdExe          string
	goExe            string
	graphExeMD2DOCX  string
	graphExeDOCX2PDF string
	graphExeDirect   string
	modelExe         string
	streamExe        string
	dataConvertExe   string
	imageConvertExe  string
	mediaConvertExe  string
	rapidocrExe      string
	// M4 E 段：conversion / capability-gateway / gwplug provider fixture。
	conversionExe    string
	gatewayExe       string
	gwOcrPrimaryExe  string
	gwOcrFallbackExe string
	gwTransExe       string
	gwIOErrExe       string
	// M4 F 段：translate 插件 + 采集 fixture。
	translateExe string
	captureExe   string
	// M5 C 段：octctl（init/dev 自举用例）。
	octctlExe string
	// M5 D 段：插件 batch 1（tree/hashcheck/hardware/mdeditor）。
	treeExe      string
	hashcheckExe string
	hardwareExe  string
	mdeditorExe  string
	// M5 E 段：插件 batch 2（home/colorpicker/seat-query；overlay 两件为 Node 源）。
	homeExe        string
	colorpickerExe string
	seatQueryExe   string
	// M5 F 段：插件 batch 3（proxy/sync/oim；napi_rs_tool 为 Node 源）+ 进程替身。
	proxyExe      string
	syncExe       string
	oimExe        string
	fakeRegExe    string
	fakeMihomoExe string
)

// mustJSON 序列化（测试内数据保证合法）。
func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func lookPath(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// ---- 宿主客户端（§5.4 唯一连接：请求响应 + 事件广播共用）----

// envelope 是宿主连接上的一帧（宽松解析：event 通知无 id）。
type envelope struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code int    `json:"code"`
		Msg  string `json:"message"`
		Data struct {
			Diag string `json:"diag"`
			// Hop 多跳编排失败跳序号（§10.2 data.hop 为 integer，0-based 对应 path.hops 下标）。
			Hop *int `json:"hop"`
		} `json:"data"`
	} `json:"error"`
	Params json.RawMessage `json:"params"`
}

type eventData struct {
	PluginID string `json:"pluginId"`
	State    string `json:"state"`
}

type hostClient struct {
	t        *testing.T
	tr       hostTransport // M2 A 段：传输抽象（默认 WS；TCP 回归对照）
	mu       sync.Mutex
	inflight map[string]chan envelope
	events   chan envelope
	closed   chan struct{}
	seenMu   sync.Mutex
	seen     []envelope

	// reqHandlers 内核→宿主请求桥（M4 F 段：gate.capture_screen 宿主侧
	// stub 采集源——harness 无真屏，注入式截图 mock，§13.2）。
	reqMu       sync.Mutex
	reqHandlers map[string]func(params json.RawMessage) (any, error)
}

// hostReqError 宿主请求 handler 的结构化错误（code/message 回错误帧）。
type hostReqError struct {
	Code int
	Msg  string
}

func (e *hostReqError) Error() string { return e.Msg }

// onRequest 注册内核→宿主请求处理器（M4 F 段；harness 宿主 stub）。
func (hc *hostClient) onRequest(method string, fn func(params json.RawMessage) (any, error)) {
	hc.reqMu.Lock()
	if hc.reqHandlers == nil {
		hc.reqHandlers = map[string]func(params json.RawMessage) (any, error){}
	}
	hc.reqHandlers[method] = fn
	hc.reqMu.Unlock()
}

// respond 回内核请求的响应/错误帧（id 原样回显，§5.6.1）。
func (hc *hostClient) respond(id json.RawMessage, result any, err error) {
	if err != nil {
		code := -32000
		msg := err.Error()
		var he *hostReqError
		if errors.As(err, &he) {
			code, msg = he.Code, he.Msg
		}
		_ = hc.tr.WriteFrame(mustJSON(map[string]any{
			"jsonrpc": "2.0", "id": id,
			"error": map[string]any{"code": code, "message": msg},
		}))
		return
	}
	_ = hc.tr.WriteFrame(mustJSON(map[string]any{
		"jsonrpc": "2.0", "id": id, "result": result,
	}))
}

func newHostClient(t *testing.T, tr hostTransport) *hostClient {
	hc := &hostClient{
		t:        t,
		tr:       tr,
		inflight: map[string]chan envelope{},
		events:   make(chan envelope, 256),
		closed:   make(chan struct{}),
	}
	go hc.readLoop()
	go hc.collect()
	t.Cleanup(func() { tr.Close() })
	return hc
}

func (hc *hostClient) readLoop() {
	for {
		line, err := hc.tr.ReadFrame()
		if err != nil {
			close(hc.closed)
			return
		}
		var e envelope
		if json.Unmarshal(line, &e) != nil {
			continue
		}
		if e.Method == "event" {
			select {
			case hc.events <- e:
			case <-hc.closed:
				return
			}
			continue
		}
		hc.mu.Lock()
		ch := hc.inflight[string(e.ID)]
		hc.mu.Unlock()
		if ch != nil {
			select {
			case ch <- e:
			default:
			}
			continue
		}
		// 内核→宿主请求帧（M4 F 段：id 不在宿主 inflight 且带 method）。
		// 有注册 handler → 执行并应答；无 → -32601（与宿主正式行为一致）。
		if e.Method != "" {
			hc.reqMu.Lock()
			fn := hc.reqHandlers[e.Method]
			hc.reqMu.Unlock()
			if fn == nil {
				hc.respond(e.ID, nil, &hostReqError{Code: -32601, Msg: "harness 宿主未注册请求处理器: " + e.Method})
				continue
			}
			go func() {
				res, herr := fn(e.Params)
				hc.respond(e.ID, res, herr)
			}()
		}
	}
}

func (hc *hostClient) collect() {
	for {
		select {
		case e := <-hc.events:
			hc.seenMu.Lock()
			hc.seen = append(hc.seen, e)
			hc.seenMu.Unlock()
		case <-hc.closed:
			return
		}
	}
}

// call 发请求并同步等响应（§5.1：id 由调用方生成，字符串或数字皆可）。
func (hc *hostClient) call(id any, method string, params any, timeout time.Duration) (envelope, error) {
	frame := map[string]any{"jsonrpc": "2.0", "id": id, "method": method}
	if params != nil {
		frame["params"] = params
	}
	b, err := json.Marshal(frame)
	if err != nil {
		return envelope{}, err
	}
	key := string(mustJSON(id))
	ch := make(chan envelope, 1)
	hc.mu.Lock()
	hc.inflight[key] = ch
	hc.mu.Unlock()
	defer func() {
		hc.mu.Lock()
		delete(hc.inflight, key)
		hc.mu.Unlock()
	}()
	if err := hc.tr.WriteFrame(b); err != nil {
		return envelope{}, err
	}
	select {
	case e := <-ch:
		return e, nil
	case <-time.After(timeout):
		return envelope{}, fmt.Errorf("%s 响应超时（%v）", method, timeout)
	case <-hc.closed:
		return envelope{}, fmt.Errorf("宿主连接关闭（octd 退出？）")
	}
}

// notify 发通知帧（无 id 无响应，§5.1）。
func (hc *hostClient) notify(method string, params any) error {
	b, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
	if err != nil {
		return err
	}
	return hc.tr.WriteFrame(b)
}

// waitEventState 等待第 n 个 plugin.state=state 事件（§5.7 事件帧）。
func (hc *hostClient) waitEventState(state string, wantCount int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		hc.seenMu.Lock()
		n := 0
		for _, e := range hc.seen {
			var p struct {
				Type string    `json:"type"`
				Data eventData `json:"data"`
			}
			if json.Unmarshal(e.Params, &p) == nil && p.Type == "plugin.state" && p.Data.State == state {
				n++
			}
		}
		hc.seenMu.Unlock()
		if n >= wantCount {
			return true
		}
		time.Sleep(200 * time.Millisecond)
	}
	return false
}

// ---- 断言辅助（registry / JSONL）----

type registryDoc struct {
	Plugins map[string]struct {
		State     string `json:"state"`
		DepsState string `json:"depsState"`
		CacheDir  string `json:"cacheDir"`
		JSONHash  string `json:"jsonHash"`
		Audit     []struct {
			Evt    string `json:"evt"`
			Detail string `json:"detail"`
		} `json:"audit"`
	} `json:"plugins"`
}

func readRegistry(t *testing.T, root string) registryDoc {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, "state", "registry.json"))
	if err != nil {
		t.Fatalf("读 registry.json: %v", err)
	}
	var d registryDoc
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatalf("解析 registry.json: %v", err)
	}
	return d
}

// waitAudit 轮询 registry 审计直到出现指定 evt（§6.8 审计唯一真源）。
func waitAudit(t *testing.T, root, pluginID, evt string, timeout time.Duration) (detail string, ok bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		d := readRegistry(t, root)
		rec, exists := d.Plugins[pluginID]
		if exists {
			for _, a := range rec.Audit {
				if a.Evt == evt {
					return a.Detail, true
				}
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	return "", false
}

// waitAuditDetail 轮询审计直到 evt 且 detail 含子串。
func waitAuditDetail(t *testing.T, root, pluginID, evt, substr string, timeout time.Duration) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if d, ok := waitAuditOnce(root, pluginID, evt); ok && strings.Contains(d, substr) {
			return true
		}
		time.Sleep(200 * time.Millisecond)
	}
	return false
}

func waitAuditOnce(root, pluginID, evt string) (string, bool) {
	raw, err := os.ReadFile(filepath.Join(root, "state", "registry.json"))
	if err != nil {
		return "", false
	}
	var d registryDoc
	if json.Unmarshal(raw, &d) != nil {
		return "", false
	}
	rec, exists := d.Plugins[pluginID]
	if !exists {
		return "", false
	}
	for _, a := range rec.Audit {
		if a.Evt == evt {
			return a.Detail, true
		}
	}
	return "", false
}

type jsonlEntry struct {
	Level  string         `json:"level"`
	Msg    string         `json:"msg"`
	Fields map[string]any `json:"fields"`
}

// scanJSONL 扫描 state/logs/*.jsonl（含轮转历史）找满足条件的条目。
// diag：fields.diag 精确匹配；fieldHas：fields[key] 字符串含 substr；msgHas：msg 含 substr。
func scanJSONL(root, diag, fieldHasKey, fieldHas, msgHas string) bool {
	dir := filepath.Join(root, "state", "logs")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		f, err := os.Open(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
		for sc.Scan() {
			var en jsonlEntry
			if json.Unmarshal(sc.Bytes(), &en) != nil {
				continue
			}
			if diag != "" && en.Fields["diag"] != diag {
				continue
			}
			if fieldHasKey != "" {
				v, ok := en.Fields[fieldHasKey]
				if !ok || !strings.Contains(fmt.Sprint(v), fieldHas) {
					continue
				}
			}
			if msgHas != "" && !strings.Contains(en.Msg, msgHas) {
				continue
			}
			f.Close()
			return true
		}
		f.Close()
	}
	return false
}

// waitJSONL 轮询 JSONL 直到出现目标条目。
func waitJSONL(t *testing.T, root string, timeout time.Duration,
	diag, fieldKey, fieldHas, msgHas string) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if scanJSONL(root, diag, fieldKey, fieldHas, msgHas) {
			return true
		}
		time.Sleep(200 * time.Millisecond)
	}
	return false
}

// ---- octd 装配（§5.4：读 auth 行 → 连接 → kernel.hello）----

type octdInstance struct {
	cmd    *exec.Cmd
	client *hostClient
	root   string
	port   int
}

// startOctd 起一个 octd 实例（HELLO_MODE 经环境继承给插件进程，§5.5 不拦截未知变量）。
// envPatch 覆盖 octd 继承环境（值为 "" 的 PATH 键替换为空目录，模拟无工具环境）。
// M2 A 段起宿主信道为 WS（/ws + token 查询参数）。
func startOctd(t *testing.T, root, mode string, envPatch ...map[string]string) *octdInstance {
	t.Helper()
	cmd := exec.Command(octdExe, "--root", root)
	env := append(os.Environ(), "HELLO_MODE="+mode)
	if len(envPatch) > 0 {
		for k, v := range envPatch[0] {
			if k == "PATH" && v == "" {
				v = t.TempDir() // 空目录：无 uv/python/pnpm
			}
			replaced := false
			for i, kv := range env {
				if strings.HasPrefix(kv, k+"=") {
					env[i] = k + "=" + v
					replaced = true
					break
				}
			}
			if !replaced {
				env = append(env, k+"="+v)
			}
		}
	}
	cmd.Env = env
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("octd stdout 管道: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("启动 octd: %v", err)
	}
	startAt := time.Now() // auth 实耗测量（G 段 flaky 归因数据）
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
			// M4 A 段（oversize 竞态修复）：兜底扫杀 PPID 后代。机理——
			// spawn 严格序下插件进程可能挂起在 Assign 前的挂起窗口（已
			// CreateProcess 未 Resume，未入 Job），octd 死亡后 KILL_ON_
			// JOB_CLOSE 不覆盖此类进程；残留导致 TempDir RemoveAll 的
			// Access denied 及后续用例干扰。killDescendants 按 PPID 链
			// 递归回收（见 stray_windows.go / stray_unix.go）。
			killDescendants(cmd.Process.Pid)
		}
		if t.Failed() {
			t.Logf("octd stderr:\n%s", stderr.String())
		}
	})
	// 读 auth 行（§5.4：宿主 60s 超时；harness 收紧到 20s——G 段全量跑
	// 负载下两次击穿，按 F 段窗口加固先例放宽到 45s，PROBLEMS 登记）。
	lineCh := make(chan string, 1)
	go func() {
		br := bufio.NewReader(stdout)
		for {
			line, err := br.ReadBytes('\n')
			if err != nil {
				if err != io.EOF {
					lineCh <- ""
				}
				return
			}
			if bytes.Contains(line, []byte(`"auth"`)) {
				lineCh <- string(line)
				return
			}
		}
	}()
	var auth struct {
		Auth struct {
			Port  int    `json:"port"`
			Token string `json:"token"`
		} `json:"auth"`
	}
	select {
	case line := <-lineCh:
		if line == "" {
			t.Fatalf("octd 在输出 auth 行前退出\nstderr:\n%s", stderr.String())
		}
		if err := json.Unmarshal([]byte(line), &auth); err != nil {
			t.Fatalf("auth 行解析失败: %v（%s）", err, line)
		}
		t.Logf("auth 实耗 %v（自 octd Start 到 auth 行）", time.Since(startAt))
	case <-time.After(45 * time.Second):
		t.Fatalf("45s 内未读到 auth 行\nstderr:\n%s", stderr.String())
	}
	if len(auth.Auth.Token) != 64 {
		t.Fatalf("内核 token 应为 64 hex，got %d", len(auth.Auth.Token))
	}
	// M2 A 段：WS 传输（/ws + token 查询参数）。失败附 stderr 快照——
	// H-fix3 后 CI 实测 runner 上 ConnectEx 挂起（见 transport.go dialTimeout），
	// 快速失败时 stderr 能区分「octd 未就绪」与「环境 connect 异常」。
	tr, err := dialHostWS(t, auth.Auth.Port, auth.Auth.Token)
	if err != nil {
		t.Fatalf("%v\noctd stderr:\n%s", err, stderr.String())
	}
	hc := newHostClient(t, tr)
	// §5.4：首帧 kernel.hello（单向，无响应）。
	if err := hc.notify("kernel.hello", map[string]any{
		"client": "octplugin-host", "token": auth.Auth.Token,
	}); err != nil {
		t.Fatalf("kernel.hello: %v", err)
	}
	return &octdInstance{cmd: cmd, client: hc, root: root, port: auth.Auth.Port}
}

// assemblePlugin 把被测插件装配进临时 root 的 plugins/<id>/（§4.2 布局）。
func assemblePlugin(t *testing.T, root string, l lang) string {
	t.Helper()
	id := l.pluginID()
	dst := filepath.Join(root, "plugins", id)
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	cp := func(src, name string) {
		b, err := os.ReadFile(src)
		if err != nil {
			t.Fatalf("读 %s: %v", src, err)
		}
		if err := os.WriteFile(filepath.Join(dst, name), b, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cp(filepath.Join(repoRoot, "examples", l.dir(), "manifest.json"), "manifest.json")
	switch l {
	case langGo:
		cp(goExe, "oct.hello-go.exe")
	case langPy:
		cp(filepath.Join(repoRoot, "examples", "hello-py", "main.py"), "main.py")
		// §8.3 依赖面：requirements.txt + 预生成 start.lock（离线优先 §15.1）。
		cp(filepath.Join(repoRoot, "examples", "hello-py", "requirements.txt"), "requirements.txt")
		cp(filepath.Join(repoRoot, "examples", "hello-py", "start.lock"), "start.lock")
		// M1 H 段：官方 SDK 随插件装配（oct_sdk 包；打包布局 §15.1 resources/sdk/）。
		copyDir(filepath.Join(repoRoot, "sdk", "python", "oct_sdk"),
			filepath.Join(dst, "oct_sdk"))
	case langNode:
		cp(filepath.Join(repoRoot, "examples", "hello-node", "main.js"), "main.js")
		// M1 H 段：官方 SDK 随插件装配（相对路径 require）。
		copyDir(filepath.Join(repoRoot, "sdk", "node", "oct-sdk"),
			filepath.Join(dst, "oct-sdk"))
	}
	return id
}

// copyDir 递归复制目录（SDK 装配用）。
func copyDir(src, dst string) {
	entries, err := os.ReadDir(src)
	if err != nil {
		panic(fmt.Sprintf("读 SDK 目录 %s: %v", src, err))
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		panic(err)
	}
	for _, e := range entries {
		if e.IsDir() {
			copyDir(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name()))
			continue
		}
		b, err := os.ReadFile(filepath.Join(src, e.Name()))
		if err != nil {
			panic(err)
		}
		if err := os.WriteFile(filepath.Join(dst, e.Name()), b, 0o755); err != nil {
			panic(err)
		}
	}
}
