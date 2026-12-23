package lifecycle

// gates_proc.go：gate.execute_command / gate.spawn 的进程代生实现（§13.2）。
// M5 段 E 起含 §13.3 密钥占位符（{{secret:KEY}} 由内核代填，插件不接触明文）
// 与 cwd 参数（lark-cli 等 CLI 只允许写当前工作目录）。

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"time"

	"superware/kernel/internal/errs"
	"superware/kernel/internal/jobobj"
	"superware/kernel/internal/perms"
	"superware/kernel/pkg/protocol"
)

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

// secretRefRe 匹配 command/args 中的 §13.3 密钥占位符 {{secret:KEY}}。
var secretRefRe = regexp.MustCompile(`\{\{secret:([A-Za-z0-9_.-]+)\}\}`)

// resolveSecretRefs 把字符串里的 {{secret:KEY}} 替换为该插件密钥桶中的明文
// （M5 段 E 扩展：lark-cli 等 CLI 只能从命令行取令牌，插件自身不接触明文）。
// 缺凭据/密钥库未装配 → *errs.Error（E_PLUGIN_STATE），调用方不启动进程。
func (p *Plugin) resolveSecretRefs(s string, used *[]string) (string, error) {
	if !strings.Contains(s, "{{secret:") {
		return s, nil
	}
	var rerr error
	out := secretRefRe.ReplaceAllStringFunc(s, func(m string) string {
		if rerr != nil {
			return m
		}
		key := secretRefRe.FindStringSubmatch(m)[1]
		st := p.mgr.secretsStore()
		if st == nil {
			rerr = errs.New(protocol.CodeEPluginState, protocol.DiagEPluginState,
				"gate: 密钥库未装配（secret="+key+"）")
			return m
		}
		v, se := st.Get(p.ID, key)
		if se != nil {
			rerr = errs.New(protocol.CodeEPluginState, protocol.DiagEPluginState,
				fmt.Sprintf("gate: 密钥库缺少凭据 %s/%s（octctl secret set %s %s 配置）",
					p.ID, key, p.ID, key))
			return m
		}
		*used = append(*used, key)
		return v
	})
	if rerr != nil {
		return "", rerr
	}
	return out, nil
}

// runProcGate 内核代生进程（§13.2：不经 shell；纳入 Job 树，插件拿不到句柄）。
//
// M5 段 E 扩展（文档外扩展，PROBLEMS 登记待验收方追认）：
//   - command/args 中的 {{secret:KEY}} 由内核从该插件密钥桶代填（§13.3：
//     插件不接触明文；缺凭据回 E_PLUGIN_STATE 且不启动进程）。
//   - cwd 可选：子进程工作目录（lark-cli 只允许写当前工作目录/账户临时目录）。
func (p *Plugin) runProcGate(id json.RawMessage, params json.RawMessage, defTimeoutMs int) {
	var q struct {
		Command   string   `json:"command"`
		Args      []string `json:"args"`
		Cwd       string   `json:"cwd"`
		TimeoutMs int      `json:"timeout_ms"`
	}
	_ = json.Unmarshal(params, &q)
	if q.Command == "" {
		p.respondGate(id, nil, errs.InvalidParams("command 必填（§13.2 不经 shell）"))
		return
	}
	var usedSecrets []string
	cmdName, serr := p.resolveSecretRefs(q.Command, &usedSecrets)
	if serr != nil {
		p.respondGate(id, nil, serr)
		return
	}
	args := make([]string, len(q.Args))
	for i, a := range q.Args {
		v, e := p.resolveSecretRefs(a, &usedSecrets)
		if e != nil {
			p.respondGate(id, nil, e)
			return
		}
		args[i] = v
	}
	if len(usedSecrets) > 0 {
		// 审计只落键名，绝不落明文（§13.3/§14.1）。
		p.mgr.log.Infof("gate 进程审计：插件 %s 代填密钥库凭据 %s（不落明文）",
			p.ID, strings.Join(usedSecrets, ","))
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
	cmd := exec.Command(cmdName, args...)
	if q.Cwd != "" {
		cmd.Dir = q.Cwd
	}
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
