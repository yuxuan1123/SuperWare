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
	"os/exec"
	"strings"
	"syscall"
	"time"

	"superware/kernel/internal/datach"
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
	// M4 D 段（文档外扩展，PROBLEMS 登记）：响应带解析后的模型文件路径，
	// 供进程内推理插件（rapidocr-onnx）读取权重。先解析路径再 Acquire，
	// 解析失败不占信号量/引用（避免错误路径下 refCount 泄漏）。
	path, pe := p.mgr.resolveModelPath(q.ModelID)
	if pe != nil {
		p.respondGate(id, nil, pe)
		return
	}
	ctx, cancel := p.modelOpCtx()
	defer cancel()
	state, e := p.mgr.AcquireModel(ctx, q.ModelID)
	if e != nil {
		p.respondGate(id, nil, e)
		return
	}
	p.respondGate(id, map[string]any{"modelId": q.ModelID, "state": state, "path": path}, nil)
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

// ---- gate.capture_*（screen / mic 位；§13.2 OS 采集由宿主执行，M4 F 段）----

// captureFrameThreshold 截图控制面分流阈值：PNG 字节数超过则经数据面
// 送插件（PLAN-M4 §6 判据：>256KB 走 §3.5 数据面）。
const captureFrameThreshold = 256 << 10

// captureHostTimeout 内核等待宿主截图响应的超时（§5.8 E_TIMEOUT）。
const captureHostTimeout = 10 * time.Second

// gateCaptureScreen（M4 F 段真实现，§13.2）：Check(screen) → 宿主桥请求
// host.capture_screen → 宿主回 {format,width,height,size,bytes}（base64 PNG）。
// size > captureFrameThreshold 时 bytes 不入响应，改开数据面流
// {streamId,pipeName,hostPipe,maxFrameBytes}，插件经 A 端自读。
func (p *Plugin) gateCaptureScreen(id json.RawMessage) {
	if err := p.mgr.gate.Check(p.ID, perms.PermScreen); err != nil {
		p.respondGate(id, nil, err)
		return
	}
	p.mgr.mu.Lock()
	hostReq := p.mgr.hostReq
	p.mgr.mu.Unlock()
	if hostReq == nil {
		p.respondGate(id, nil, errs.ToolUnavailable("宿主请求桥未注入（§13.2 OS 采集由宿主执行）"))
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), captureHostTimeout)
	defer cancel()
	raw, he, e := hostReq.RequestHost(ctx, "host.capture_screen", json.RawMessage(`{}`))
	if e != nil {
		p.respondGate(id, nil, e)
		return
	}
	if he != nil {
		// 宿主错误帧透传（码不强制单源）：errs.FromCode 反查保码。
		p.respondGate(id, nil, errs.FromCode(he.Code, "宿主采集失败: "+he.Message))
		return
	}
	var shot struct {
		Format string `json:"format"`
		Width  int    `json:"width"`
		Height int    `json:"height"`
		Size   int    `json:"size"`
		Bytes  string `json:"bytes"`
	}
	if err := json.Unmarshal(raw, &shot); err != nil {
		p.respondGate(id, nil, errs.IO("宿主截图响应解析失败: "+err.Error()))
		return
	}
	png, err := base64.StdEncoding.DecodeString(shot.Bytes)
	if err != nil || len(png) != shot.Size {
		p.respondGate(id, nil, errs.IO("宿主截图字节校验失败（§5.8 E_IO）"))
		return
	}
	meta := map[string]any{
		"format": shot.Format,
		"width":  shot.Width,
		"height": shot.Height,
		"size":   shot.Size,
	}
	if len(png) <= captureFrameThreshold {
		meta["bytes"] = shot.Bytes
		p.respondGate(id, meta, nil)
		return
	}
	// 大帧分流（PLAN-M4 §6：PNG >256KB 经数据面）。
	info, e := p.mgr.OpenPluginStream(p.ID, "capture")
	if e != nil {
		p.respondGate(id, nil, e)
		return
	}
	streamID, _ := info["streamId"].(string)
	pipeName, _ := info["pipeName"].(string)
	hostPipe, _ := info["hostPipe"].(string)
	maxFrame, _ := info["maxFrameBytes"].(int64)
	// 后台写流：内核自占 B 端（serve 双侧 accept 10s 超时防关流）→ 轮询
	// WriteHost 直写 A 端（插件收到响应后才连）→ 写毕关流。
	go func() {
		bconn, err := datach.DialHost(streamID)
		if err != nil {
			p.mgr.log.Warnf("capture: dial B 失败: %v", err)
			_ = p.mgr.datach.Close(streamID)
			return
		}
		defer bconn.Close()
		chunk := 512 << 10 // 分包上限（1MB maxFrame 之内）
		if maxFrame > 0 && int64(chunk) > maxFrame {
			chunk = int(maxFrame)
		}
		deadline := time.Now().Add(15 * time.Second)
		off := 0
		for off < len(png) {
			end := off + chunk
			if end > len(png) {
				end = len(png)
			}
			payload := png[off:end]
			for {
				err := p.mgr.datach.WriteHost(streamID, payload)
				if err == nil {
					break
				}
				if time.Now().After(deadline) {
					p.mgr.log.Warnf("capture: 写流超时: %v", err)
					_ = p.mgr.datach.Close(streamID)
					return
				}
				time.Sleep(100 * time.Millisecond)
			}
			off = end
		}
		// 数据写完关流 → 插件 A 端读到 EOF 判结束。
		_ = p.mgr.datach.Close(streamID)
	}()
	meta["streamId"] = streamID
	meta["pipeName"] = pipeName
	meta["hostPipe"] = hostPipe
	meta["maxFrameBytes"] = maxFrame
	p.respondGate(id, meta, nil)
}

func (p *Plugin) gateCaptureAudio(id json.RawMessage) {
	if err := p.mgr.gate.Check(p.ID, perms.PermMic); err != nil {
		p.respondGate(id, nil, err)
		return
	}
	p.respondMethodNotFound(id, "gate.capture_audio")
}
