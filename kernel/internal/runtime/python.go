// Package runtime：python Provider（§8.1 单文件实现，§8.3 uv 全量流程）。
//
// 流程：uv 探测（OCTRUN_UV env → runtime/tools/uv → PATH）→
// Plan（jsonHash 变化或 lock 缺失 → uv pip compile requirements.txt → start.lock；
// 解释器版本进缓存目录名）→ Install（事务化 tmp→rename；uv venv 优先托管
// CPython → uv pip install → uv pip check 幂等判据；失败清理重试 3 次）→
// Resolve（venv python.exe + 隔离环境变量）。
package runtime

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// uvProvider 处理 python 插件（§8.1/§8.3）。
type uvProvider struct {
	// findUV 探测 uv 可执行（测试注入）；nil 用默认探测链。
	findUV func() (string, error)
	// installer 命令执行器（测试注入 mock）；nil 用 execInstaller。
	installer Installer
}

func newUVProvider() *uvProvider {
	return &uvProvider{
		findUV:    defaultFindUV,
		installer: execInstaller{},
	}
}

func (p *uvProvider) Lang() string { return "python" }

func (p *uvProvider) Supports(mf ManifestView) bool {
	return mf.Type == "python"
}

// execInstaller 真实命令执行器。
type execInstaller struct{}

func (execInstaller) Run(ctx context.Context, cwd string, env []string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir = cwd
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	return cmd.CombinedOutput()
}

// defaultFindUV 探测链（§8.3）：OCTRUN_UV env → runtime/tools/uv/uv.exe → PATH。
func defaultFindUV() (string, error) {
	if v := os.Getenv("OCTRUN_UV"); v != "" {
		return v, nil
	}
	if exe, err := exec.LookPath("uv"); err == nil {
		return exe, nil
	}
	return "", depsMissing("runtime: 未找到 uv（OCTRUN_UV 未设且 PATH 无 uv；§8.3 请安装 uv 或随包托管到 runtime/tools/uv/）")
}

// Plan 解析 python 依赖计划（§8.2/§8.3）。
// 无 codeDeps 插件：直返空计划（Resolve 走系统解释器，§7.1）。
func (p *uvProvider) Plan(ctx context.Context, mf ManifestView) (Plan, error) {
	if !mf.HasCodeDeps() {
		return Plan{}, nil
	}
	doc, err := parseCodeDeps(mf.CodeDeps)
	if err != nil {
		return Plan{}, fmt.Errorf("runtime: codeDeps 解析: %w", err)
	}
	// §8.2 MUST：jsonHash 只覆盖 codeDeps 子树（规范化序列化）。
	norm, err := canonicalJSON(mf.CodeDeps)
	if err != nil {
		return Plan{}, fmt.Errorf("runtime: codeDeps 规范化: %w", err)
	}
	jsonHash := sha256Hex(norm)
	lockfile := doc.Lockfile
	if lockfile == "" {
		lockfile = "start.lock"
	}
	lockPath := filepath.Join(mf.Dir, lockfile)
	// §8.3：jsonHash 变化 或 lock 缺失 → GenerateLock。
	if jsonHash != mf.PrevJSONHash || !fileExists(lockPath) {
		uv, err := p.findUV()
		if err != nil {
			return Plan{}, err
		}
		req := filepath.Join(mf.Dir, "requirements.txt")
		if !fileExists(req) {
			return Plan{}, depsMissing("runtime: 插件未提供 requirements.txt（§8.3 uv pip compile 输入）")
		}
		if _, err := p.run(ctx, uv, mf.Dir, uvEnv(mf), "pip", "compile", "requirements.txt", "-o", lockfile); err != nil {
			return Plan{}, fmt.Errorf("runtime: uv pip compile: %w", err)
		}
	}
	lockRaw, err := os.ReadFile(lockPath)
	if err != nil {
		return Plan{}, fmt.Errorf("runtime: 读锁文件 %s: %w", lockPath, err)
	}
	lockHash := sha256Hex(lockRaw)[:16] // §8.2：锁文件内容 sha256 前 16 位
	ver, err := p.interpVersion(ctx, uvOr(""), mf)
	if err != nil {
		return Plan{}, err
	}
	return Plan{
		JSONHash:      jsonHash,
		LockHash:      lockHash,
		CacheDir:      fmt.Sprintf("py-%s-%s", ver, lockHash[:8]), // §8.4：解释器版本进目录名
		InterpVersion: ver,
	}, nil
}

// uvOr 返回探测到的 uv（缓存未提供时现场探测）。
func uvOr(v string) string { return v }

// interpVersion 探测解释器 major.minor（§8.3 MUST：进缓存目录名）。
// 优先托管 CPython（runtime/python/），否则 uv python find（--only-installed）。
// 自愈链（文档外扩展）：uv 输出多行/候选不可执行/版本解析失败时逐个
// 候选试跑，再兜底 PATH 的 python/python3；WindowsApps 的 python.exe
// 是占位 stub（--version 静默无输出），pythonVersion 失败即跳过。
func (p *uvProvider) interpVersion(ctx context.Context, uv string, mf ManifestView) (string, error) {
	bundled := filepath.Join(mf.Root, "python")
	if exe := findPythonExe(bundled); exe != "" {
		if v, err := pythonVersion(exe); err == nil {
			return v, nil
		}
	}
	if uv == "" {
		found, err := p.findUV()
		if err != nil {
			return "", err
		}
		uv = found
	}
	var tried []string
	out, err := p.run(ctx, uv, mf.Dir, nil, "python", "find", "--only-installed")
	if err == nil {
		// 输出可能多行（发现多解释器）：逐行取第一个可解析版本的候选。
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			exe := strings.TrimSpace(line)
			if exe == "" || !fileExists(exe) {
				continue
			}
			tried = append(tried, exe)
			if v, err := pythonVersion(exe); err == nil {
				return v, nil
			}
		}
	} else {
		tried = append(tried, fmt.Sprintf("uv python find: %v", err))
	}
	// 兜底：系统 python（§8.3）。stub（如 WindowsApps python.exe）会
	// 在这里被 pythonVersion 拒绝后继续下一候选。
	for _, name := range []string{"python", "python3"} {
		exe2, err2 := exec.LookPath(name)
		if err2 != nil || !fileExists(exe2) {
			continue
		}
		tried = append(tried, exe2)
		if v, err3 := pythonVersion(exe2); err3 == nil {
			return v, nil
		}
	}
	return "", fmt.Errorf("runtime: 探测 python 版本失败（候选: %s）",
		strings.Join(tried, "; "))
}

// pythonVersion 取解释器 major.minor（"Python 3.12.3" → "3.12"）。
func pythonVersion(exe string) (string, error) {
	out, err := exec.Command(exe, "--version").CombinedOutput()
	if err != nil {
		return "", err
	}
	m := regexp.MustCompile(`Python (\d+)\.(\d+)`).FindStringSubmatch(string(out))
	if m == nil {
		return "", fmt.Errorf("无法解析版本输出 %q", string(out))
	}
	return m[1] + "." + m[2], nil
}

// findPythonExe 在目录下找 python.exe（Windows）/python（Unix）。
func findPythonExe(dir string) string {
	for _, name := range []string{"python.exe", "python"} {
		p := filepath.Join(dir, name)
		if fileExists(p) {
			return p
		}
	}
	return ""
}

// IsReady 幂等判据（§8.3）：venv 完整 + uv pip check 通过。
func (p *uvProvider) IsReady(ctx context.Context, mf ManifestView, plan Plan) (bool, error) {
	venvPython := filepath.Join(mf.Root, plan.CacheDir, venvPythonRel())
	if !fileExists(venvPython) {
		return false, nil // 空壳/半装（无解释器）判未就绪
	}
	uv, err := p.findUV()
	if err != nil {
		return false, err
	}
	// uv pip check 全装判据；半装 venv 判未就绪并补装（§8.3）。
	_, err = p.run(ctx, uv, filepath.Join(mf.Root, plan.CacheDir), venvEnv(venvPython), "pip", "check")
	return err == nil, nil
}

// Install 安装（§8.3）：事务化 tmp→rename，失败清理重试 3 次。
func (p *uvProvider) Install(ctx context.Context, mf ManifestView, plan Plan,
	progress func(phase string, pct int)) error {
	ready, err := p.IsReady(ctx, mf, plan)
	if err != nil {
		return err
	}
	if ready {
		if progress != nil {
			progress("done", 100)
		}
		return nil
	}
	uv, err := p.findUV()
	if err != nil {
		return err
	}
	reqPath := filepath.Join(mf.Dir, "requirements.txt")
	if !fileExists(reqPath) {
		return depsMissing("runtime: 插件未提供 requirements.txt（§8.3）")
	}
	if progress != nil {
		progress("venv", 20)
	}
	// 事务化：tmp-<rand> → 完成原子 rename（§8.3）。
	var lastErr error
	for attempt := 1; attempt <= 3; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := p.installOnce(ctx, uv, mf, plan, progress); err != nil {
			lastErr = err
			time.Sleep(time.Duration(attempt) * 200 * time.Millisecond)
			continue
		}
		if progress != nil {
			progress("done", 100)
		}
		return nil
	}
	return fmt.Errorf("runtime: 依赖安装 3 次重试后仍失败（§8.3）：%w", lastErr)
}

// installOnce 单次事务化安装。
func (p *uvProvider) installOnce(ctx context.Context, uv string, mf ManifestView,
	plan Plan, progress func(phase string, pct int)) error {
	cacheDir := filepath.Join(mf.Root, plan.CacheDir)
	// 半装 venv 补装：已有残留先移走（§17-6 场景）。
	tmp := cacheDir + ".tmp-" + randHex(6)
	defer os.RemoveAll(tmp)
	// ① uv venv（优先随包托管 CPython，§8.3）。
	bundled := filepath.Join(mf.Root, "python")
	venvArgs := []string{"venv", tmp}
	if exe := findPythonExe(bundled); exe != "" {
		venvArgs = append(venvArgs, "--python", exe)
	}
	if _, err := p.run(ctx, uv, mf.Dir, uvEnv(mf), venvArgs...); err != nil {
		return fmt.Errorf("uv venv: %w", err)
	}
	if progress != nil {
		progress("venv", 40)
	}
	// ② uv pip install（VIRTUAL_ENV 注入 tmp venv）。
	venvPython := filepath.Join(tmp, venvPythonRel())
	installArgs := []string{"pip", "install", "--python", venvPython, "-r", "requirements.txt"}
	if _, err := p.run(ctx, uv, mf.Dir, uvEnv(mf), installArgs...); err != nil {
		return fmt.Errorf("uv pip install: %w", err)
	}
	if progress != nil {
		progress("install", 80)
	}
	// ③ uv pip check 幂等判据（§8.3：依赖全装才算就绪）。
	if _, err := p.run(ctx, uv, tmp, venvEnv(venvPython), "pip", "check"); err != nil {
		return fmt.Errorf("uv pip check: %w", err)
	}
	if progress != nil {
		progress("check", 90)
	}
	// ④ 原子 rename（Windows 目标已存在时先移除半装残留）。
	if err := os.RemoveAll(cacheDir); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(cacheDir), 0o755); err != nil {
		return err
	}
	return os.Rename(tmp, cacheDir)
}

// Resolve 启动规格：codeDeps 插件走 venv python；无 codeDeps 走系统解释器。
func (p *uvProvider) Resolve(_ context.Context, mf ManifestView, plan Plan) (ExecSpec, error) {
	if !mf.HasCodeDeps() {
		exe, err := exec.LookPath("python")
		if err != nil {
			return ExecSpec{}, depsMissing("runtime: 系统未找到解释器 python（§7.1）")
		}
		return ExecSpec{Command: exe, Args: []string{mf.Entry}, Dir: "."}, nil
	}
	venvPython := filepath.Join(mf.Root, plan.CacheDir, venvPythonRel())
	if !fileExists(venvPython) {
		return ExecSpec{}, depsMissing("runtime: venv 未就绪（" + plan.CacheDir + "），请先 Install（§8.3）")
	}
	return ExecSpec{
		Command: venvPython,
		Args:    []string{mf.Entry},
		Env:     venvEnv(venvPython),
		Dir:     ".",
	}, nil
}

// venvEnv 构造 venv 隔离环境（VIRTUAL_ENV + PATH 前缀）。
func venvEnv(venvPython string) []string {
	bin := filepath.Dir(venvPython)
	return []string{
		"VIRTUAL_ENV=" + filepath.Dir(bin),
		"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"),
	}
}

// uvEnv 注入 deps.index 镜像源（§8.3：对全部安装路径生效）。
func uvEnv(mf ManifestView) []string {
	if mf.DepsIndex == "" {
		return nil
	}
	return []string{"UV_DEFAULT_INDEX=" + mf.DepsIndex, "PIP_INDEX_URL=" + mf.DepsIndex}
}

// venvPythonRel venv 内解释器相对路径（平台差异）。
func venvPythonRel() string {
	return filepath.Join("Scripts", "python.exe") // Windows 主机语义
}

// run 执行安装器命令（真实或 mock）。
func (p *uvProvider) run(ctx context.Context, exe string, cwd string, env []string, args ...string) ([]byte, error) {
	full := append([]string{exe}, args...)
	return p.installer.Run(ctx, cwd, env, full...)
}

// ---- 工具 ----

// canonicalJSON 规范化序列化（§8.2 jsonHash 输入：键序稳定 + 无空白）。
func canonicalJSON(raw json.RawMessage) ([]byte, error) {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

// sha256Hex 计算 sha256 hex。
func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// randHex 随机 hex（事务目录后缀）。
func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)[:n]
}

// fileExists 文件存在性。
func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}
