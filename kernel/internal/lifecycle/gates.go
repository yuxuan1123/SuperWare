package lifecycle

// gates.go：§13.2 强制接线表的 gate.* 方法实现（插件→内核方向）。
// 每个入口第一行 g.Check(pluginID, perm)（强制接线，CI 静态检查
// perms/wiring_test.go 断言八位各至少一个 Check 调用点）。
//
// M1 边界（PLAN-M1.md §3）：
//   - gate.capture_screen / gate.capture_audio：Check screen/mic 后返回
//     -32601（OS 采集由宿主执行，M2 落地）。
//   - gate.net_request：network 位即执行闸（§13.2）；net/profile 细粒度
//     放行规则随 M2+ 细化（文档外扩展，见 PROBLEMS.md）。
//   - gate.model_*：接 ResourceMap（B 段）；权重加载属 M3，ensurer 缺席
//     时 Acquire 返回 E_MODEL_NOT_READY（§9.5）。

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"superware/kernel/internal/errs"
	"superware/kernel/internal/jobobj"
	"superware/kernel/internal/perms"
	"superware/kernel/pkg/protocol"
)

// gate 请求响应（id 字节级回显经 session.Respond）。
func (p *Plugin) handleGate(id json.RawMessage, method string, params json.RawMessage) {
	switch method {
	case "gate.file_read":
		p.gateFileRead(id, params)
	case "gate.file_write":
		p.gateFileWrite(id, params)
	case "gate.file_exists":
		p.gateFileExists(id, params)
	case "gate.execute_command":
		p.gateExecuteCommand(id, params)
	case "gate.net_request":
		p.gateNetRequest(id, params)
	case "gate.spawn":
		p.gateSpawn(id, params)
	case "gate.model_acquire":
		p.gateModelAcquire(id, params)
	case "gate.model_release":
		p.gateModelRelease(id, params)
	case "gate.model_ensure":
		p.gateModelEnsure(id, params)
	case "gate.model_list":
		p.gateModelList(id, params)
	case "gate.capture_screen":
		p.gateCaptureScreen(id)
	case "gate.capture_audio":
		p.gateCaptureAudio(id)
	default:
		p.respondMethodNotFound(id, method)
	}
}

// respondGate 回响应（err 为 nil 时回 result）。
func (p *Plugin) respondGate(id json.RawMessage, result any, err error) {
	if s := p.currentSession(); s != nil {
		if err == nil {
			_ = s.Respond(id, result, nil)
			return
		}
		// typed-nil 防护（M4 C 段）：*errs.Error 类型的 nil 值转 error
		// 接口后 err != nil 但解引用为空——识别出后按成功响应处理
		// （result 已由调用方填充；如 OpenPluginStream 成功路径）。
		if ee, ok := err.(*errs.Error); ok && ee == nil {
			_ = s.Respond(id, result, nil)
			return
		}
		if ee, ok := err.(*errs.Error); ok {
			_ = s.Respond(id, nil, ee)
			return
		}
		_ = s.Respond(id, nil, errs.New(protocol.CodeEIo, protocol.DiagEIo, err.Error()))
	}
}

// ---- gate.file_*（file_read / file_write 位；file_exists 同样 Check file_read）----

func (p *Plugin) gateFileRead(id json.RawMessage, params json.RawMessage) {
	if err := p.mgr.gate.Check(p.ID, perms.PermFileRead); err != nil {
		p.respondGate(id, nil, err)
		return
	}
	var q struct {
		Path     string `json:"path"`
		Offset   int64  `json:"offset"`
		Limit    int64  `json:"limit"`
		Encoding string `json:"encoding"` // "" | "base64"（M4 C 段：二进制小文件无损过控制面）
	}
	_ = json.Unmarshal(params, &q)
	if q.Path == "" {
		p.respondGate(id, nil, errs.InvalidParams("gate.file_read: path 必填"))
		return
	}
	f, err := os.Open(q.Path)
	if err != nil {
		p.respondGate(id, nil, errs.New(protocol.CodeEIo, protocol.DiagEIo, "gate.file_read: "+err.Error()))
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		p.respondGate(id, nil, errs.New(protocol.CodeEIo, protocol.DiagEIo, "gate.file_read: "+err.Error()))
		return
	}
	// §13.2：分页读取 offset/limit（大文件走数据面——数据面随 M2+，此处
	// limit 缺省全读，单次上限 8MB 控制面口径；base64 模式输出膨胀 4/3，
	// 原文上限按 6MB 折算）。
	if q.Offset > 0 {
		if _, err := f.Seek(q.Offset, io.SeekStart); err != nil {
			p.respondGate(id, nil, errs.New(protocol.CodeEIo, protocol.DiagEIo, "gate.file_read: "+err.Error()))
			return
		}
	}
	n := st.Size() - q.Offset
	if q.Limit > 0 && q.Limit < n {
		n = q.Limit
	}
	maxN := int64(protocol.DefaultMaxLineBytes)
	if q.Encoding == "base64" {
		maxN = int64(protocol.DefaultMaxLineBytes) * 3 / 4
	}
	if n > maxN {
		p.respondGate(id, nil, errs.New(protocol.CodeEFrameTooLarge, protocol.DiagEFrameTooLarge,
			fmt.Sprintf("gate.file_read: 请求 %d 字节超控制面上限，请分页或走数据面（§13.2/§5.2-7）", n)))
		return
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(f, buf); err != nil {
		p.respondGate(id, nil, errs.New(protocol.CodeEIo, protocol.DiagEIo, "gate.file_read: "+err.Error()))
		return
	}
	if q.Encoding == "base64" {
		p.respondGate(id, map[string]any{
			"content":  base64.StdEncoding.EncodeToString(buf),
			"encoding": "base64",
			"size":     n,
		}, nil)
		return
	}
	p.respondGate(id, map[string]any{"content": string(buf), "size": n}, nil)
}

func (p *Plugin) gateFileWrite(id json.RawMessage, params json.RawMessage) {
	if err := p.mgr.gate.Check(p.ID, perms.PermFileWrite); err != nil {
		p.respondGate(id, nil, err)
		return
	}
	var q struct {
		Path     string `json:"path"`
		Content  string `json:"content"`
		Encoding string `json:"encoding"` // "" | "base64"（M4 C 段：二进制无损写）
	}
	_ = json.Unmarshal(params, &q)
	if q.Path == "" {
		p.respondGate(id, nil, errs.InvalidParams("gate.file_write: path 必填"))
		return
	}
	data := []byte(q.Content)
	if q.Encoding == "base64" {
		dec, err := base64.StdEncoding.DecodeString(q.Content)
		if err != nil {
			p.respondGate(id, nil, errs.InvalidParams("gate.file_write: content 非 base64: "+err.Error()))
			return
		}
		data = dec
	}
	if err := os.WriteFile(q.Path, data, 0o644); err != nil {
		p.respondGate(id, nil, errs.New(protocol.CodeEIo, protocol.DiagEIo, "gate.file_write: "+err.Error()))
		return
	}
	p.respondGate(id, map[string]any{"bytes": len(data)}, nil)
}

func (p *Plugin) gateFileExists(id json.RawMessage, params json.RawMessage) {
	// §13.2：gate.file_exists 同样 Check 权限（file_read）。
	if err := p.mgr.gate.Check(p.ID, perms.PermFileRead); err != nil {
		p.respondGate(id, nil, err)
		return
	}
	var q struct {
		Path string `json:"path"`
	}
	_ = json.Unmarshal(params, &q)
	_, err := os.Stat(q.Path)
	p.respondGate(id, map[string]any{"exists": err == nil}, nil)
}

// ---- gate.execute_command / gate.spawn（execute_command / spawn_process 位）----

func (p *Plugin) gateExecuteCommand(id json.RawMessage, params json.RawMessage) {
	if err := p.mgr.gate.Check(p.ID, perms.PermExecuteCommand); err != nil {
		p.respondGate(id, nil, err)
		return
	}
	p.runProcGate(id, params, 15000) // §13.2：15s 默认超时
}

func (p *Plugin) gateSpawn(id json.RawMessage, params json.RawMessage) {
	if err := p.mgr.gate.Check(p.ID, perms.PermSpawnProcess); err != nil {
		p.respondGate(id, nil, err)
		return
	}
	p.runProcGate(id, params, 0) // 无默认超时（常驻进程语义；timeout_ms 可选）
}

// runProcGate 内核代生进程（§13.2：不经 shell；纳入 Job 树，插件拿不到句柄）。
func (p *Plugin) runProcGate(id json.RawMessage, params json.RawMessage, defTimeoutMs int) {
	var q struct {
		Command   string   `json:"command"`
		Args      []string `json:"args"`
		TimeoutMs int      `json:"timeout_ms"`
	}
	_ = json.Unmarshal(params, &q)
	if q.Command == "" {
		p.respondGate(id, nil, errs.InvalidParams("command 必填（§13.2 不经 shell）"))
		return
	}
	timeout := time.Duration(q.TimeoutMs) * time.Millisecond
	if q.TimeoutMs <= 0 {
		timeout = time.Duration(defTimeoutMs) * time.Millisecond
	}
	ctx := context.Background()
	cancel := func() {}
	if timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, timeout)
	}
	defer cancel()
	// §6.6 严格序：挂起 → Job → Resume（代生进程同插件同享树回收保证）。
	cmd := exec.Command(q.Command, q.Args...)
	sysAttrs := &syscall.SysProcAttr{}
	jobobj.PrepareAttrs(sysAttrs)
	cmd.SysProcAttr = sysAttrs
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		p.respondGate(id, nil, errs.New(protocol.CodeEIo, protocol.DiagEIo, "spawn: "+err.Error()))
		return
	}
	proc, release, err := jobobj.OpenProc(cmd.Process.Pid)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		p.respondGate(id, nil, errs.New(protocol.CodeEIo, protocol.DiagEIo, "spawn: "+err.Error()))
		return
	}
	job, err := jobobj.New()
	if err != nil {
		_ = jobobj.KillProc(proc)
		_ = cmd.Wait()
		release()
		p.respondGate(id, nil, errs.New(protocol.CodeEIo, protocol.DiagEIo, "spawn: "+err.Error()))
		return
	}
	if err := job.Assign(proc); err != nil {
		_ = jobobj.KillProc(proc)
		_ = cmd.Wait()
		job.Close()
		release()
		p.respondGate(id, nil, errs.New(protocol.CodeEIo, protocol.DiagEIo, "spawn: "+err.Error()))
		return
	}
	if err := jobobj.Resume(proc); err != nil {
		_ = jobobj.KillProc(proc)
		_ = cmd.Wait()
		job.Close()
		release()
		p.respondGate(id, nil, errs.New(protocol.CodeEIo, protocol.DiagEIo, "spawn: "+err.Error()))
		return
	}
	release()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-ctx.Done():
		job.Terminate()
		<-done
		job.Close()
		p.respondGate(id, nil, errs.New(protocol.CodeETimeout, protocol.DiagETimeout,
			fmt.Sprintf("进程超时（%v）已回收", timeout)))
	case err := <-done:
		job.Close() // KILL_ON_JOB_CLOSE 兜底清残留子孙
		code := 0
		if err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				code = ee.ExitCode()
			} else {
				p.respondGate(id, nil, errs.New(protocol.CodeEIo, protocol.DiagEIo, "spawn: "+err.Error()))
				return
			}
		}
		p.respondGate(id, map[string]any{
			"exitCode": code, "stdout": stdout.String(), "stderr": stderr.String(),
		}, nil)
	}
}

// ---- gate.net_request（network 位：唯一联网通道，§13.2）----

func (p *Plugin) gateNetRequest(id json.RawMessage, params json.RawMessage) {
	if err := p.mgr.gate.Check(p.ID, perms.PermNetwork); err != nil {
		p.respondGate(id, nil, err)
		return
	}
	var q struct {
		URL       string            `json:"url"`
		Method    string            `json:"method"`
		Headers   map[string]string `json:"headers"`
		Body      string            `json:"body"`
		Encoding  string            `json:"encoding"` // "" | "base64"（响应体二进制无损，M4 C 段）
		TimeoutMs int               `json:"timeout_ms"`
	}
	_ = json.Unmarshal(params, &q)
	if q.URL == "" || (!strings.HasPrefix(q.URL, "http://") && !strings.HasPrefix(q.URL, "https://")) {
		p.respondGate(id, nil, errs.InvalidParams("gate.net_request: url 必须为 http/https"))
		return
	}
	method := q.Method
	if method == "" {
		method = http.MethodGet
	}
	timeout := time.Duration(q.TimeoutMs) * time.Millisecond
	if q.TimeoutMs <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, q.URL, strings.NewReader(q.Body))
	if err != nil {
		p.respondGate(id, nil, errs.InvalidParams("gate.net_request: "+err.Error()))
		return
	}
	for k, v := range q.Headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		p.respondGate(id, nil, errs.New(protocol.CodeEIo, protocol.DiagEIo, "gate.net_request: "+err.Error()))
		return
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, protocol.DefaultMaxLineBytes))
	if err != nil {
		p.respondGate(id, nil, errs.New(protocol.CodeEIo, protocol.DiagEIo, "gate.net_request: "+err.Error()))
		return
	}
	// §13.2：内核按 net/profile 放行并审计——审计 URL（日志 + registry）。
	p.mgr.log.Infof("gate.net_request 审计：插件 %s → %s %s（%d）", p.ID, method, q.URL, resp.StatusCode)
	if q.Encoding == "base64" {
		// 二进制响应无损承载（M4 C 段：string body 会破坏非 UTF-8 字节）。
		p.respondGate(id, map[string]any{
			"status":   resp.StatusCode,
			"body":     base64.StdEncoding.EncodeToString(body),
			"encoding": "base64",
			"headers":  resp.Header,
		}, nil)
		return
	}
	p.respondGate(id, map[string]any{
		"status": resp.StatusCode, "body": string(body), "headers": resp.Header,
	}, nil)
}

// ---- gate.model_*（local_model 位，§9.5/§13.2：gate.model_* 全部 Check）----

// modelOpCtx 构造插件侧模型操作超时 ctx（§7.3：排队超 request_timeout_ms
// 报 E_TIMEOUT——拍板，与 §7.3 一致；未声明取 30s 默认，与 §7.2 示例一致）。
func (p *Plugin) modelOpCtx() (context.Context, context.CancelFunc) {
	timeout := p.Manifest.Limits.RequestTimeoutMs
	if timeout <= 0 {
		timeout = 30000
	}
	return context.WithTimeout(context.Background(), time.Duration(timeout)*time.Millisecond)
}

func (p *Plugin) gateModelAcquire(id json.RawMessage, params json.RawMessage) {
	if err := p.mgr.gate.Check(p.ID, perms.PermLocalModel); err != nil {
		p.respondGate(id, nil, err)
		return
	}
	var q struct {
		ModelID string `json:"modelId"`
	}
	_ = json.Unmarshal(params, &q)
	ctx, cancel := p.modelOpCtx()
	defer cancel()
	state, e := p.mgr.AcquireModel(ctx, q.ModelID)
	if e != nil {
		p.respondGate(id, nil, e)
		return
	}
	p.respondGate(id, map[string]any{"modelId": q.ModelID, "state": state}, nil)
}

func (p *Plugin) gateModelRelease(id json.RawMessage, params json.RawMessage) {
	if err := p.mgr.gate.Check(p.ID, perms.PermLocalModel); err != nil {
		p.respondGate(id, nil, err)
		return
	}
	var q struct {
		ModelID string `json:"modelId"`
	}
	_ = json.Unmarshal(params, &q)
	p.mgr.ReleaseModel(q.ModelID)
	p.respondGate(id, map[string]any{"modelId": q.ModelID, "state": p.mgr.ModelState(q.ModelID)}, nil)
}

func (p *Plugin) gateModelEnsure(id json.RawMessage, params json.RawMessage) {
	if err := p.mgr.gate.Check(p.ID, perms.PermLocalModel); err != nil {
		p.respondGate(id, nil, err)
		return
	}
	var q struct {
		ModelID string `json:"modelId"`
	}
	_ = json.Unmarshal(params, &q)
	// ensure = 就绪一次，不长期持有（§9.5）：Acquire 后立即 Release，
	// resident 策略下模型保持 ready（§9.3）。
	ctx, cancel := p.modelOpCtx()
	defer cancel()
	if _, e := p.mgr.AcquireModel(ctx, q.ModelID); e != nil {
		p.respondGate(id, nil, e)
		return
	}
	p.mgr.ReleaseModel(q.ModelID)
	p.respondGate(id, map[string]any{"modelId": q.ModelID}, nil)
}

func (p *Plugin) gateModelList(id json.RawMessage, _ json.RawMessage) {
	if err := p.mgr.gate.Check(p.ID, perms.PermLocalModel); err != nil {
		p.respondGate(id, nil, err)
		return
	}
	var models []map[string]any
	for _, e := range p.mgr.ModelsList() {
		models = append(models, map[string]any{"modelId": e.ID, "state": e.State})
	}
	p.respondGate(id, map[string]any{"models": models}, nil)
}

// ---- gate.capture_*（screen / mic 位；采集本体 M2 宿主，M1 -32601）----

func (p *Plugin) gateCaptureScreen(id json.RawMessage) {
	if err := p.mgr.gate.Check(p.ID, perms.PermScreen); err != nil {
		p.respondGate(id, nil, err)
		return
	}
	p.respondMethodNotFound(id, "gate.capture_screen")
}

func (p *Plugin) gateCaptureAudio(id json.RawMessage) {
	if err := p.mgr.gate.Check(p.ID, perms.PermMic); err != nil {
		p.respondGate(id, nil, err)
		return
	}
	p.respondMethodNotFound(id, "gate.capture_audio")
}
