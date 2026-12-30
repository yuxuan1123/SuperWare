package lifecycle

// proc.go：插件进程管理（从 plugin.go 拆出，M3 A 段：§12.1 行数硬规则）。
// spawn（§5.5 环境注入 + §6.6 Job 严格序）/ injectEnv / waitLoop / kill。

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"superware/kernel/internal/config"
	"superware/kernel/internal/jobobj"
	"superware/kernel/internal/runtime"
	"superware/kernel/internal/transport"
	"superware/kernel/pkg/protocol"
)

// spawn 派生插件进程（§5.5 环境变量注入 + §5.2-4 污染变量清除 + §7.1 形态判定）。
// codeDeps 插件经 Provider Plan/Resolve 出 venv/node_modules 启动规格（§8.3）。
func (p *Plugin) spawn() error {
	spec, err := p.rt.Resolve(context.Background(), runtime.ManifestView{
		Type:      p.Manifest.Type,
		Entry:     p.Manifest.Entry,
		Dir:       p.Dir,
		CodeDeps:  p.Manifest.CodeDeps,
		Root:      p.rt.RuntimeRoot(),
		DepsIndex: p.rt.DepsIndex(),
	})
	if err != nil {
		return err
	}
	p.token = newToken()
	// go 形态 entry 是相对插件根的可执行名；exec.Command 的相对名只搜 PATH
	// 不搜 cmd.Dir（Windows 语义），必须拼绝对路径（§7.1）。
	cmdPath := spec.Command
	if !filepath.IsAbs(cmdPath) {
		cmdPath = filepath.Join(p.Dir, cmdPath)
	}
	cmd := exec.Command(cmdPath, spec.Args...)
	cmd.Dir = p.Dir
	// §5.5 内核注入清单 + §5.2-4 污染变量清除；Provider 隔离环境（VIRTUAL_ENV/
	// PATH 前缀，§8.3）追加在后（exec 去重以后者胜）。
	env := injectEnv(os.Environ(), p)
	env = append(env, spec.Env...)
	cmd.Env = env
	// §6.6 Windows 严格序第一步：CREATE_SUSPENDED（Unix：Setpgid）。
	sysAttrs := &syscall.SysProcAttr{}
	jobobj.PrepareAttrs(sysAttrs)
	cmd.SysProcAttr = sysAttrs
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("lifecycle: stdout 管道: %w", err)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("lifecycle: stdin 管道: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("lifecycle: 启动 %s: %w", p.ID, err)
	}
	// §6.6 严格序（Windows）：无条件建 Job → Assign → (mem 上限) → Resume。
	// 任一步失败 MUST 中止启动、清理挂起进程，不得降级裸跑
	// （先 Start 后 Assign 存在孙子进程逃逸窗口）。
	proc, releaseProc, err := jobobj.OpenProc(cmd.Process.Pid)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return fmt.Errorf("lifecycle: 打开进程句柄失败（中止启动，不得裸跑）: %w", err)
	}
	defer releaseProc()
	job, err := jobobj.New()
	if err != nil {
		_ = jobobj.KillProc(proc)
		_ = cmd.Wait()
		return fmt.Errorf("lifecycle: Job 创建失败（中止启动，不得裸跑）: %w", err)
	}
	if err := job.Assign(proc); err != nil {
		_ = jobobj.KillProc(proc)
		_ = cmd.Wait()
		job.Close()
		return fmt.Errorf("lifecycle: Job Assign 失败（中止启动，不得裸跑）: %w", err)
	}
	if mb := p.Manifest.Limits.MemBytes; mb > 0 {
		if err := job.SetMemLimit(mb); err != nil {
			_ = jobobj.KillProc(proc)
			_ = cmd.Wait()
			job.Close()
			return fmt.Errorf("lifecycle: Job 内存上限失败（中止启动，不得裸跑）: %w", err)
		}
	}
	if err := jobobj.Resume(proc); err != nil {
		_ = jobobj.KillProc(proc)
		_ = cmd.Wait()
		job.Close()
		return fmt.Errorf("lifecycle: Resume 失败（中止启动，不得裸跑）: %w", err)
	}
	sess := transport.NewSession(p.ID, p.token, stdout, stdin, p)
	sess.SetMaxLine(zeroDefault(p.Manifest.Limits.StdoutLineBytes, protocol.DefaultMaxLineBytes))
	sess.Start()
	p.mu.Lock()
	p.cmd = cmd
	p.job = job
	p.session = sess
	p.reject.Store(false)
	p.inflight.Store(0)
	p.mu.Unlock()
	go p.waitLoop(cmd)
	p.mgr.log.Infof("插件 %s 已 spawn（type=%s entry=%s，Job 已纳管）", p.ID, p.Manifest.Type, p.Manifest.Entry)
	return nil
}

// injectEnv 构造子进程环境（§5.5 注入清单；§5.2-4 清除污染变量）。
func injectEnv(base []string, p *Plugin) []string {
	drop := map[string]bool{
		"PYTHONVERBOSE": true, "PYTHONSTARTUP": true, "NODE_OPTIONS": true,
		"PYTHONUTF8": true, "PYTHONIOENCODING": true,
	}
	out := make([]string, 0, len(base)+5)
	for _, kv := range base {
		key := kv
		for i := 0; i < len(kv); i++ {
			if kv[i] == '=' {
				key = kv[:i]
				break
			}
		}
		if drop[key] {
			continue
		}
		out = append(out, kv)
	}
	// §5.5：OCT_PLUGIN_HOME 只读插件目录、OCT_PLUGIN_DATA 可写数据目录、
	// OCT_CHANNEL_TOKEN 一次性握手 token、PYTHONUNBUFFERED 即时输出。
	dataDir := filepath.Join(config.StateDir(p.mgr.root), "plugins", p.ID)
	out = append(out,
		"OCT_PLUGIN_HOME="+p.Dir,
		"OCT_PLUGIN_DATA="+dataDir,
		"OCT_CHANNEL_TOKEN="+p.token,
	)
	if p.Manifest.Type == "python" {
		out = append(out, "PYTHONUNBUFFERED=1")
	}
	_ = os.MkdirAll(dataDir, 0o755)
	return out
}

// waitLoop 等进程退出并投递权威 EvExit（§6.6 MUST：谁派生谁回收，必须 Wait）。
// 进程退出后关闭 Job 句柄：KILL_ON_JOB_CLOSE 兜底清除残留子孙进程（§6.6）。
func (p *Plugin) waitLoop(cmd *exec.Cmd) {
	err := cmd.Wait()
	p.mu.Lock()
	job := p.job
	p.job = nil
	p.mu.Unlock()
	if job != nil {
		job.Close()
	}
	code := -1
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		}
	} else {
		code = 0
	}
	p.fsm.Send(EvExit, EventArg{Detail: fmt.Sprintf("exit code %d", code)})
}

// kill 终止插件进程树（§6.6：Job Terminate 全树回收；job 未建时退化
// Process.Kill 保底——正常 spawn 路径不会发生）。
func (p *Plugin) kill() {
	p.mu.Lock()
	cmd := p.cmd
	job := p.job
	p.mu.Unlock()
	if job != nil {
		job.Terminate()
		return
	}
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}
