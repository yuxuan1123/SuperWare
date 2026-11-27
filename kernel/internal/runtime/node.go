// Package runtime：node Provider（§8.1 单文件实现，§8.3 pnpm 全量流程）。
//
// 流程：pnpm 探测（OCTRUN_PNPM env → runtime/tools/pnpm → PATH；缺失时
// 下载单文件 pnpm.cjs 到 runtime/tools/pnpm/）→ Plan（复用 pnpm-lock.yaml，
// 不强制生成；解释器版本进缓存目录名）→ Install（事务化 tmp→rename；
// pnpm install --prod --ignore-scripts；失败清理重试 3 次）→
// Resolve（node + entry + node_modules/.bin 前置 PATH）。
package runtime

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// pnpmDownloadURL 单文件 pnpm 下载源（§8.3：内核下载到 runtime/tools/）。
const pnpmDownloadURL = "https://unpkg.com/pnpm@9/dist/pnpm.cjs"

// pnpmProvider 处理 node 插件（§8.1/§8.3）。
type pnpmProvider struct {
	// findPNPM 探测 pnpm（测试注入）；nil 用默认探测链（含下载兜底）。
	findPNPM func(mf ManifestView) (string, error)
	// installer 命令执行器（测试注入 mock）；nil 用 execInstaller。
	installer Installer
	// download 下载器（测试注入）；nil 用 http.Get。
	download func(url string) (io.ReadCloser, error)
}

func newPNPMProvider() *pnpmProvider {
	p := &pnpmProvider{
		installer: execInstaller{},
		download: func(url string) (io.ReadCloser, error) {
			resp, err := http.Get(url) // nolint:gosec // 固定常量 URL
			if err != nil {
				return nil, err
			}
			if resp.StatusCode != http.StatusOK {
				resp.Body.Close()
				return nil, fmt.Errorf("下载 %s：HTTP %d", url, resp.StatusCode)
			}
			return resp.Body, nil
		},
	}
	p.findPNPM = p.defaultFindPNPM
	return p
}

func (p *pnpmProvider) Lang() string { return "node" }

func (p *pnpmProvider) Supports(mf ManifestView) bool {
	switch mf.Type {
	case "node", "js", "javascript":
		return true
	}
	return false
}

// defaultFindPNPM 探测链（§8.3）：OCTRUN_PNPM env → tools/pnpm → PATH →
// 下载单文件 pnpm.cjs 到 runtime/tools/pnpm/。
func (p *pnpmProvider) defaultFindPNPM(mf ManifestView) (string, error) {
	if v := os.Getenv("OCTRUN_PNPM"); v != "" {
		return v, nil
	}
	// 内核托管目录：runtime/tools/pnpm/pnpm.cjs。
	toolsPNPM := filepath.Join(mf.Root, "tools", "pnpm", "pnpm.cjs")
	if fileExists(toolsPNPM) {
		return toolsPNPM, nil
	}
	if exe, err := exec.LookPath("pnpm"); err == nil {
		return exe, nil
	}
	// 下载兜底（§8.3）：单文件 pnpm.cjs（node 可直接执行）。
	body, err := p.download(pnpmDownloadURL)
	if err != nil {
		return "", depsMissing("runtime: 未找到 pnpm 且下载失败（" + err.Error() + "；§8.3 请设 OCTRUN_PNPM 或手动放置 runtime/tools/pnpm/pnpm.cjs）")
	}
	defer body.Close()
	if err := os.MkdirAll(filepath.Dir(toolsPNPM), 0o755); err != nil {
		return "", err
	}
	tmp := toolsPNPM + ".tmp"
	if err := os.WriteFile(tmp, mustReadAll(body), 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, toolsPNPM); err != nil {
		return "", err
	}
	return toolsPNPM, nil
}

// mustReadAll 读全（下载场景体积可控，失败返回空）。
func mustReadAll(r io.Reader) []byte {
	b, _ := io.ReadAll(io.LimitReader(r, 32<<20))
	return b
}

// Plan 解析 node 依赖计划（§8.2/§8.3：复用 pnpm-lock.yaml，不强制生成）。
// 无 codeDeps 插件：直返空计划（Resolve 走系统 node，§7.1）。
func (p *pnpmProvider) Plan(ctx context.Context, mf ManifestView) (Plan, error) {
	if !mf.HasCodeDeps() {
		return Plan{}, nil
	}
	doc, err := parseCodeDeps(mf.CodeDeps)
	if err != nil {
		return Plan{}, fmt.Errorf("runtime: codeDeps 解析: %w", err)
	}
	norm, err := canonicalJSON(mf.CodeDeps)
	if err != nil {
		return Plan{}, fmt.Errorf("runtime: codeDeps 规范化: %w", err)
	}
	jsonHash := sha256Hex(norm)
	// §8.3：复用 pnpm-lock.yaml（manifest 可另指 lockfile）；缺失不强制生成。
	lockfile := doc.Lockfile
	if lockfile == "" {
		lockfile = "pnpm-lock.yaml"
	}
	lockPath := filepath.Join(mf.Dir, lockfile)
	lockHash := sha256Hex([]byte("no-lock"))[:16]
	if fileExists(lockPath) {
		raw, err := os.ReadFile(lockPath)
		if err != nil {
			return Plan{}, fmt.Errorf("runtime: 读锁文件: %w", err)
		}
		lockHash = sha256Hex(raw)[:16]
	}
	ver, err := nodeVersion()
	if err != nil {
		return Plan{}, err
	}
	return Plan{
		JSONHash:      jsonHash,
		LockHash:      lockHash,
		CacheDir:      fmt.Sprintf("node-%s-%s", ver, lockHash[:8]), // §8.4：解释器版本进目录名
		InterpVersion: ver,
	}, nil
}

// nodeVersion 取 node major.minor（"v20.11.0" → "20.11"）。
func nodeVersion() (string, error) {
	out, err := exec.Command("node", "--version").CombinedOutput()
	if err != nil {
		return "", depsMissing("runtime: node --version 失败（§7.1 需 node 解释器）: " + err.Error())
	}
	m := regexp.MustCompile(`v(\d+)\.(\d+)`).FindStringSubmatch(strings.TrimSpace(string(out)))
	if m == nil {
		return "", fmt.Errorf("无法解析 node 版本 %q", string(out))
	}
	return m[1] + "." + m[2], nil
}

// IsReady 幂等判据（§8.3）：node_modules 完整。
func (p *pnpmProvider) IsReady(_ context.Context, mf ManifestView, plan Plan) (bool, error) {
	nm := filepath.Join(mf.Root, plan.CacheDir, "node_modules")
	st, err := os.Stat(nm)
	return err == nil && st.IsDir(), nil
}

// Install 安装（§8.3）：事务化 tmp→rename，失败清理重试 3 次。
func (p *pnpmProvider) Install(ctx context.Context, mf ManifestView, plan Plan,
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
	pnpm, err := p.findPNPM(mf)
	if err != nil {
		return err
	}
	if progress != nil {
		progress("install", 30)
	}
	cacheDir := filepath.Join(mf.Root, plan.CacheDir)
	var lastErr error
	for attempt := 1; attempt <= 3; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := p.installOnce(ctx, pnpm, mf, cacheDir, progress); err != nil {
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
func (p *pnpmProvider) installOnce(ctx context.Context, pnpm string, mf ManifestView,
	cacheDir string, progress func(phase string, pct int)) error {
	tmp := cacheDir + ".tmp-" + randHex(6)
	defer os.RemoveAll(tmp)
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return err
	}
	// 复制插件根（package.json/pnpm-lock.yaml）到 tmp 再装，保持源目录只读。
	for _, name := range []string{"package.json", "pnpm-lock.yaml", ".npmrc"} {
		src := filepath.Join(mf.Dir, name)
		if fileExists(src) {
			b, err := os.ReadFile(src)
			if err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(tmp, name), b, 0o644); err != nil {
				return err
			}
		}
	}
	// pnpm install --prod --ignore-scripts（§8.3）。
	args := []string{pnpm, "install", "--prod", "--ignore-scripts"}
	if mf.DepsIndex != "" {
		args = append(args, "--registry", mf.DepsIndex) // §8.3：镜像源对全部安装路径生效
	}
	if _, err := p.installer.Run(ctx, tmp, pnpmEnv(mf), args...); err != nil {
		return fmt.Errorf("pnpm install: %w", err)
	}
	if progress != nil {
		progress("check", 90)
	}
	// 原子 rename（目标已存在时先移除半装残留）。
	if err := os.RemoveAll(cacheDir); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(cacheDir), 0o755); err != nil {
		return err
	}
	return os.Rename(tmp, cacheDir)
}

// pnpmEnv 注入镜像源环境（§8.3）。
func pnpmEnv(mf ManifestView) []string {
	if mf.DepsIndex == "" {
		return nil
	}
	return []string{"NPM_CONFIG_REGISTRY=" + mf.DepsIndex}
}

// Resolve 启动规格：codeDeps 插件走 node_modules PATH 前置；
// 无 codeDeps 走系统 node（§7.1）。
func (p *pnpmProvider) Resolve(_ context.Context, mf ManifestView, plan Plan) (ExecSpec, error) {
	if !mf.HasCodeDeps() {
		node, err := exec.LookPath("node")
		if err != nil {
			return ExecSpec{}, depsMissing("runtime: 系统未找到 node（§7.1）")
		}
		return ExecSpec{Command: node, Args: []string{mf.Entry}, Dir: "."}, nil
	}
	cacheDir := filepath.Join(mf.Root, plan.CacheDir)
	if st, err := os.Stat(filepath.Join(cacheDir, "node_modules")); err != nil || !st.IsDir() {
		return ExecSpec{}, depsMissing("runtime: node_modules 未就绪（" + plan.CacheDir + "），请先 Install（§8.3）")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		return ExecSpec{}, depsMissing("runtime: 系统未找到 node（§7.1）")
	}
	return ExecSpec{
		Command: node,
		Args:    []string{mf.Entry},
		Env: []string{
			"PATH=" + filepath.Join(cacheDir, "node_modules", ".bin") + string(os.PathListSeparator) + os.Getenv("PATH"),
		},
		Dir: ".",
	}, nil
}
