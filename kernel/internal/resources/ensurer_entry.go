package resources

// ensurer_entry.go：进程型 backend 的入口与解释器定位（M5 段 G 拆分自
// ensurer_process.go，§12.1 单文件 <500 行）。

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"superware/kernel/internal/errs"
)

// backendEntry 解析 backend 进程入口：plugins/<backend>/manifest.json 的
// entry/type 是唯一声明来源（M5 段 G：消除 hy_mt_server.py 硬编码——新增
// 进程型 backend 只改 manifest，不改内核；入口不得绝对路径或越界）。
func (e *ProcessEnsurer) backendEntry(backend string) (string, *errs.Error) {
	dir := filepath.Join(e.pluginsDir, backend)
	raw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return "", errs.ModelNotReady(fmt.Sprintf("backend %s 缺 manifest.json: %v", backend, err))
	}
	var mf struct {
		Entry string `json:"entry"`
		Type  string `json:"type"`
	}
	if err := json.Unmarshal(raw, &mf); err != nil || strings.TrimSpace(mf.Entry) == "" {
		return "", errs.ModelNotReady(fmt.Sprintf("backend %s manifest 缺 entry", backend))
	}
	if strings.ToLower(strings.TrimSpace(mf.Type)) != "python" {
		return "", errs.ModelNotReady(fmt.Sprintf("backend %s 类型 %q 不支持进程型 ensurer", backend, mf.Type))
	}
	entry := filepath.FromSlash(strings.TrimSpace(mf.Entry))
	if filepath.IsAbs(entry) || strings.Contains(entry, "..") {
		return "", errs.ModelNotReady(fmt.Sprintf("backend %s manifest entry 非法: %q", backend, mf.Entry))
	}
	script := filepath.Join(dir, entry)
	if _, err := os.Stat(script); err != nil {
		return "", errs.ModelNotReady(backend)
	}
	return script, nil
}

// pythonCmd 探测 backend 启动命令（进程型 backend 为纯标准库脚本 stub 模式；
// 真实推理依赖由部署环境提供 Python 解释器）：
// OCTRUN_PYTHON（测试钩子）→ uv run --no-project python（复用 §8.3 uv
// 探测链语义）→ PATH python。
func (e *ProcessEnsurer) pythonCmd() (string, []string) {
	if p := os.Getenv("OCTRUN_PYTHON"); p != "" {
		return p, nil
	}
	uv := os.Getenv("OCTRUN_UV")
	if uv == "" {
		uv, _ = exec.LookPath("uv")
	}
	if uv != "" {
		return uv, []string{"run", "--no-project", "python"}
	}
	return "python", nil
}
