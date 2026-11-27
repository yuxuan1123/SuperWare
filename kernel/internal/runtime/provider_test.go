package runtime

// D 段（P2）Provider 单测：§8.2/§8.3 变化矩阵 4 格、事务化安装、缓存复用、
// 解释器版本进目录名、锁复用、镜像源注入。安装器 mock 覆盖参数传递与
// 重试路径（Python 为 e2e 主路径，Node Provider 逻辑以本文件单测覆盖）。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// instCall 是一次安装器调用记录。
type instCall struct {
	exe  string
	cwd  string
	env  []string
	args []string
}

// mockInstaller 记录并模拟安装器命令（§8.3 参数传递断言）。
type mockInstaller struct {
	mu       sync.Mutex
	calls    []instCall
	failN    map[string]int // "pip check" → 前 N 次失败
	failSeen map[string]int
	fakePy   string // "python find" 返回的假解释器路径
	onVenv   bool   // venv 调用时创建 venv 骨架
}

func (m *mockInstaller) Run(_ context.Context, cwd string, env []string, args ...string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := instCall{exe: args[0], cwd: cwd, env: env, args: args}
	m.calls = append(m.calls, c)
	sub := ""
	if len(args) >= 3 {
		sub = args[1] + " " + args[2]
	} else if len(args) >= 2 {
		sub = args[1]
	}
	// 模拟 venv 创建（args: [uv, venv, tmp]）。
	if len(args) >= 3 && args[1] == "venv" && m.onVenv {
		venvDir := args[2]
		_ = os.MkdirAll(filepath.Join(venvDir, "Scripts"), 0o755)
		_ = os.WriteFile(filepath.Join(venvDir, "Scripts", "python.exe"), []byte("fake"), 0o755)
		return nil, nil
	}
	// 模拟 uv pip compile（args: [uv, pip, compile, requirements.txt, -o, lockfile]）：
	// 在 cwd 写锁文件。
	if sub == "pip compile" && len(args) >= 6 {
		_ = os.WriteFile(filepath.Join(cwd, args[5]), []byte("# generated lock\n"), 0o644)
		return nil, nil
	}
	// 模拟 pnpm install：在 cwd 建 node_modules（幂等判据）。
	if len(args) >= 2 && args[1] == "install" {
		_ = os.MkdirAll(filepath.Join(cwd, "node_modules"), 0o755)
		return nil, nil
	}
	// 模拟 uv python find：返回假解释器路径（pythonVersion 真实执行）。
	if sub == "python find" && m.fakePy != "" {
		return []byte(m.fakePy + "\n"), nil
	}
	// 按 fail 表注入失败。
	if n := m.failN[sub]; n > 0 && m.failSeen[sub] < n {
		m.failSeen[sub]++
		return nil, fmt.Errorf("mock %s 注入失败（第 %d 次）", sub, m.failSeen[sub])
	}
	return nil, nil
}

func (m *mockInstaller) snapshot() []instCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]instCall(nil), m.calls...)
}

// newPyFixture 构造 python provider 测试环境：插件根（requirements.txt +
// codeDeps）、runtime 根、mock installer、假 python。
func newPyFixture(t *testing.T, reqContent string) (*uvProvider, *mockInstaller, ManifestView) {
	t.Helper()
	plugDir := t.TempDir()
	if reqContent != "" {
		if err := os.WriteFile(filepath.Join(plugDir, "requirements.txt"), []byte(reqContent), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	codeDeps, _ := json.Marshal(map[string]any{
		"runtime":  map[string]any{"language": "python", "version": ">=3.11"},
		"deps":     map[string]any{"python": []string{"charset-normalizer>=2.0"}},
		"lockfile": "start.lock",
	})
	// 假解释器：pythonVersion 真实执行（Windows .cmd 经 cmd.exe 包装）。
	fakePy := filepath.Join(t.TempDir(), "fake-python.cmd")
	if err := os.WriteFile(fakePy, []byte("@echo off\r\necho Python 3.12.3\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	inst := &mockInstaller{failN: map[string]int{}, failSeen: map[string]int{}, fakePy: fakePy, onVenv: true}
	p := &uvProvider{findUV: func() (string, error) { return "uv", nil }, installer: inst}
	mf := ManifestView{
		Type: "python", Entry: "main.py", Dir: plugDir,
		CodeDeps: codeDeps, Root: filepath.Join(plugDir, "runtime"),
	}
	return p, inst, mf
}

func (m *mockInstaller) countCompile() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, c := range m.calls {
		if len(c.args) >= 3 && c.args[1] == "pip" && c.args[2] == "compile" {
			n++
		}
	}
	return n
}

// countSub 统计指定子命令调用次数。
func (m *mockInstaller) countSub(sub string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, c := range m.calls {
		joined := strings.Join(c.args[1:], " ")
		if strings.HasPrefix(joined, sub) {
			n++
		}
	}
	return n
}

// TestPythonInterpVersionMultiCandidate：uv python find 多行输出时逐候选
// 试跑（首行不可执行/坏候选跳过，命中可解析版本的行；文档外扩展）。
func TestPythonInterpVersionMultiCandidate(t *testing.T) {
	ctx := context.Background()
	p, inst, mf := newPyFixture(t, "charset-normalizer>=2.0\n")
	// 首行：不存在的路径（fileExists 拒绝）；次行：好解释器。
	good := filepath.Join(t.TempDir(), "good-python.cmd")
	if err := os.WriteFile(good, []byte("@echo off\r\necho Python 3.12.3\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	inst.fakePy = "Z:\\no\\such\\python.exe\n" + good + "\n"
	plan, err := p.Plan(ctx, mf)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if plan.InterpVersion != "3.12" {
		t.Fatalf("InterpVersion 应为 3.12（多行候选取第二行），实际 %s", plan.InterpVersion)
	}
}

// TestPythonPlanLockRegenerate jsonHash 变化或 lock 缺失 → 重新 compile；
// 未变且 lock 存在 → 复用（变化矩阵第 1/2 行）。
func TestPythonPlanLockRegenerate(t *testing.T) {
	ctx := context.Background()
	p, inst, mf := newPyFixture(t, "charset-normalizer>=2.0\n")

	plan1, err := p.Plan(ctx, mf)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if inst.countCompile() != 1 {
		t.Fatalf("lock 缺失应触发 1 次 uv pip compile，实际 %d", inst.countCompile())
	}
	// 第二次：jsonHash 未变 + lock 存在 → 不重新 compile。
	mf.PrevJSONHash = plan1.JSONHash
	if _, err := p.Plan(ctx, mf); err != nil {
		t.Fatalf("Plan(复用): %v", err)
	}
	if inst.countCompile() != 1 {
		t.Fatalf("jsonHash 未变且 lock 存在时不得重新 compile（增量 %d）", inst.countCompile()-1)
	}
	// jsonHash 变化 → 重新 compile。
	mf.PrevJSONHash = "stale"
	if _, err := p.Plan(ctx, mf); err != nil {
		t.Fatalf("Plan(变化): %v", err)
	}
	if inst.countCompile() != 2 {
		t.Fatalf("jsonHash 变化应重新 compile，实际 %d 次", inst.countCompile())
	}
}

// TestPythonCacheDirVersioned 解释器版本进缓存目录名（§8.3 MUST）。
func TestPythonCacheDirVersioned(t *testing.T) {
	ctx := context.Background()
	p, _, mf := newPyFixture(t, "charset-normalizer>=2.0\n")
	plan, err := p.Plan(ctx, mf)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if plan.InterpVersion != "3.12" {
		t.Fatalf("InterpVersion 应为 3.12，实际 %s", plan.InterpVersion)
	}
	if !strings.HasPrefix(plan.CacheDir, "py-3.12-") || len(plan.CacheDir) != len("py-3.12-")+8 {
		t.Fatalf("CacheDir 应为 py-3.12-<lockHash8>，实际 %s", plan.CacheDir)
	}
	if len(plan.LockHash) != 16 {
		t.Fatalf("LockHash 应为 16 位 hex，实际 %q", plan.LockHash)
	}
	if len(plan.JSONHash) != 64 {
		t.Fatalf("JSONHash 应为 64 位 hex，实际 %q", plan.JSONHash)
	}
}

// TestPythonInstallTransactionalAndCacheReuse 事务化安装 + 缓存复用
// （变化矩阵第 3/4 行）：tmp 清理、调用序 venv→install→check、二次
// Install 幂等直返。
func TestPythonInstallTransactionalAndCacheReuse(t *testing.T) {
	ctx := context.Background()
	p, inst, mf := newPyFixture(t, "charset-normalizer>=2.0\n")
	plan, err := p.Plan(ctx, mf)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	var phases []string
	if err := p.Install(ctx, mf, plan, func(phase string, pct int) { phases = append(phases, phase) }); err != nil {
		t.Fatalf("Install: %v", err)
	}
	cacheDir := filepath.Join(mf.Root, plan.CacheDir)
	if st, err := os.Stat(filepath.Join(cacheDir, "Scripts", "python.exe")); err != nil || st.IsDir() {
		t.Fatalf("venv 骨架缺失: %v", err)
	}
	// tmp 清理：无 .tmp- 残留。
	entries, _ := os.ReadDir(mf.Root)
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp-") {
			t.Fatalf("事务化 tmp 残留: %s", e.Name())
		}
	}
	// 调用序：venv → pip install → pip check。
	var order []string
	for _, c := range inst.snapshot() {
		if len(c.args) >= 2 {
			order = append(order, c.args[1]+" "+firstOf(c.args[2:], ""))
		}
	}
	seq := strings.Join(order, " → ")
	if !strings.Contains(seq, "venv") || !strings.Contains(seq, "pip install") || !strings.Contains(seq, "pip check") {
		t.Fatalf("安装调用序异常: %s", seq)
	}
	if phases[len(phases)-1] != "done" {
		t.Fatalf("progress 末相位应为 done，实际 %v", phases)
	}
	// 缓存复用：二次 Install 不触发 installOnce（venv/install 调用数不变；
	// IsReady 的 pip check 幂等判据允许执行）。
	venvInstallBefore := inst.countSub("venv") + inst.countSub("pip install")
	if err := p.Install(ctx, mf, plan, nil); err != nil {
		t.Fatalf("Install(复用): %v", err)
	}
	if got := inst.countSub("venv") + inst.countSub("pip install"); got != venvInstallBefore {
		t.Fatalf("缓存复用不得新增 venv/install 调用（%d → %d）", venvInstallBefore, got)
	}
	// Resolve：venv python + 隔离环境。
	spec, err := p.Resolve(ctx, mf, plan)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if spec.Command != filepath.Join(cacheDir, "Scripts", "python.exe") {
		t.Fatalf("Resolve 应指向 venv python，实际 %s", spec.Command)
	}
	found := false
	for _, kv := range spec.Env {
		if strings.HasPrefix(kv, "VIRTUAL_ENV=") {
			found = true
		}
	}
	if !found {
		t.Fatalf("Resolve 环境缺 VIRTUAL_ENV: %v", spec.Env)
	}
}

// TestPythonInstallRetry3 失败清理重试 3 次后成功（§8.3）。
func TestPythonInstallRetry3(t *testing.T) {
	ctx := context.Background()
	p, inst, mf := newPyFixture(t, "charset-normalizer>=2.0\n")
	plan, err := p.Plan(ctx, mf)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	inst.failN["pip check"] = 2 // 前两次 check 失败 → 重试
	if err := p.Install(ctx, mf, plan, nil); err != nil {
		t.Fatalf("Install(重试): %v", err)
	}
	checks := 0
	for _, c := range inst.snapshot() {
		if len(c.args) >= 3 && c.args[1] == "pip" && c.args[2] == "check" {
			checks++
		}
	}
	if checks != 3 {
		t.Fatalf("应重试 3 次（3 次 check），实际 %d", checks)
	}
}

// TestPythonInstallExhausted 3 次全失败 → 返回错误（§8.3 重试后 error）。
func TestPythonInstallExhausted(t *testing.T) {
	ctx := context.Background()
	p, inst, mf := newPyFixture(t, "charset-normalizer>=2.0\n")
	plan, err := p.Plan(ctx, mf)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	inst.failN["pip check"] = 99
	if err := p.Install(ctx, mf, plan, nil); err == nil {
		t.Fatalf("3 次重试仍失败必须返回错误")
	}
	// 事务化失败清理：cacheDir 不得以半装形态存在。
	if _, err := os.Stat(filepath.Join(mf.Root, plan.CacheDir)); err == nil {
		t.Fatalf("失败后不得残留半装 cacheDir")
	}
}

// TestPythonHalfInstalledRepair 半装 venv 判未就绪并补装（§17-6/§8.3）。
func TestPythonHalfInstalledRepair(t *testing.T) {
	ctx := context.Background()
	p, _, mf := newPyFixture(t, "charset-normalizer>=2.0\n")
	plan, err := p.Plan(ctx, mf)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	// 预置半装 cacheDir（无 python.exe）。
	cacheDir := filepath.Join(mf.Root, plan.CacheDir)
	if err := os.MkdirAll(filepath.Join(cacheDir, "Lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	ready, err := p.IsReady(ctx, mf, plan)
	if err != nil || ready {
		t.Fatalf("半装 venv 必须判未就绪: ready=%v err=%v", ready, err)
	}
	if err := p.Install(ctx, mf, plan, nil); err != nil {
		t.Fatalf("补装: %v", err)
	}
	ready, err = p.IsReady(ctx, mf, plan)
	if err != nil || !ready {
		t.Fatalf("补装后就绪: ready=%v err=%v", ready, err)
	}
}

// TestPythonDepsIndexEnv 镜像源对全部安装路径生效（§8.3：uv/pip 注入）。
func TestPythonDepsIndexEnv(t *testing.T) {
	ctx := context.Background()
	p, inst, mf := newPyFixture(t, "charset-normalizer>=2.0\n")
	mf.DepsIndex = "https://mirror.example.org/pypi"
	plan, err := p.Plan(ctx, mf)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if err := p.Install(ctx, mf, plan, nil); err != nil {
		t.Fatalf("Install: %v", err)
	}
	// venv/pip install 调用应携带 UV_DEFAULT_INDEX/PIP_INDEX_URL。
	seen := 0
	for _, c := range inst.snapshot() {
		joined := strings.Join(c.env, " ")
		if strings.Contains(joined, "UV_DEFAULT_INDEX=https://mirror.example.org/pypi") &&
			strings.Contains(joined, "PIP_INDEX_URL=https://mirror.example.org/pypi") {
			seen++
		}
	}
	if seen == 0 {
		t.Fatalf("uv/pip 安装调用未注入镜像源 env: %v", inst.snapshot())
	}
}

// ---- node Provider ----

// newNodeFixture 构造 node provider 测试环境。
func newNodeFixture(t *testing.T) (*pnpmProvider, *mockInstaller, ManifestView, string) {
	t.Helper()
	plugDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(plugDir, "package.json"), []byte(`{"name":"h","dependencies":{"x":"^1"}}`), 0o644)
	lock := "lockfileVersion: '9.0'\n"
	_ = os.WriteFile(filepath.Join(plugDir, "pnpm-lock.yaml"), []byte(lock), 0o644)
	codeDeps, _ := json.Marshal(map[string]any{
		"runtime": map[string]any{"language": "node", "version": ">=20"},
		"deps":    map[string]any{},
	})
	inst := &mockInstaller{failN: map[string]int{}, failSeen: map[string]int{}}
	p := &pnpmProvider{
		findPNPM:  func(ManifestView) (string, error) { return "pnpm", nil },
		installer: inst,
	}
	mf := ManifestView{
		Type: "node", Entry: "index.js", Dir: plugDir,
		CodeDeps: codeDeps, Root: filepath.Join(plugDir, "runtime"),
	}
	return p, inst, mf, lock
}

// TestNodePlanLockReuse 复用 pnpm-lock.yaml（§8.3 不强制生成）。
func TestNodePlanLockReuse(t *testing.T) {
	ctx := context.Background()
	p, _, mf, _ := newNodeFixture(t)
	if _, err := nodeVersion(); err != nil {
		t.Skipf("node 不可用: %v", err)
	}
	plan, err := p.Plan(ctx, mf)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	want := sha256Hex([]byte("lockfileVersion: '9.0'\n"))[:16]
	if plan.LockHash != want {
		t.Fatalf("LockHash 应为锁文件内容哈希，实际 %s", plan.LockHash)
	}
	if !strings.HasPrefix(plan.CacheDir, "node-") {
		t.Fatalf("CacheDir 应为 node-<ver>-<lockHash8>，实际 %s", plan.CacheDir)
	}
	// 无锁文件 → no-lock 哈希（不生成锁）。
	_ = os.Remove(filepath.Join(mf.Dir, "pnpm-lock.yaml"))
	plan2, err := p.Plan(ctx, mf)
	if err != nil {
		t.Fatalf("Plan(no-lock): %v", err)
	}
	if plan2.LockHash != sha256Hex([]byte("no-lock"))[:16] {
		t.Fatalf("无锁文件应使用 no-lock 哈希，实际 %s", plan2.LockHash)
	}
}

// TestNodeInstallParams 参数传递 + 镜像源注入（§8.3）。
func TestNodeInstallParams(t *testing.T) {
	ctx := context.Background()
	p, inst, mf, _ := newNodeFixture(t)
	plan, err := p.Plan(ctx, mf)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	mf.DepsIndex = "https://mirror.example.org/npm"
	if err := p.Install(ctx, mf, plan, nil); err != nil {
		t.Fatalf("Install: %v", err)
	}
	var install *instCall
	for i := range inst.calls {
		c := &inst.calls[i]
		if len(c.args) >= 2 && c.args[1] == "install" {
			install = c
		}
	}
	if install == nil {
		t.Fatalf("无 pnpm install 调用: %v", inst.calls)
	}
	// pnpm install --prod --ignore-scripts --registry <index>。
	if strings.Join(install.args, " ") != "pnpm install --prod --ignore-scripts --registry https://mirror.example.org/npm" {
		t.Fatalf("pnpm 参数错误: %v", install.args)
	}
	// cwd 应为事务 tmp 目录（rename 后文件随目录进 cacheDir）。
	if !strings.Contains(install.cwd, ".tmp-") {
		t.Fatalf("install cwd 应为事务 tmp: %s", install.cwd)
	}
	cacheDir := filepath.Join(mf.Root, plan.CacheDir)
	if _, err := os.Stat(filepath.Join(cacheDir, "package.json")); err != nil {
		t.Fatalf("cacheDir 缺 package.json（复制+rename）: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cacheDir, "pnpm-lock.yaml")); err != nil {
		t.Fatalf("cacheDir 缺 pnpm-lock.yaml（复制+rename）: %v", err)
	}
	// 安装完成后 cacheDir/node_modules 就绪。
	if ready, err := p.IsReady(ctx, mf, plan); err != nil || !ready {
		t.Fatalf("装后应就绪: ready=%v err=%v", ready, err)
	}
}

// stringReadCloser 内存 io.ReadCloser（下载 mock）。
type stringReadCloser struct {
	s string
	n int
}

func (r *stringReadCloser) Read(p []byte) (int, error) {
	if r.n >= len(r.s) {
		return 0, io.EOF
	}
	n := copy(p, r.s[r.n:])
	r.n += n
	return n, nil
}

func (r *stringReadCloser) Close() error { return nil }

// TestNodeFindPNPMDownload 下载兜底：pnpm 缺失 → 下载单文件到 tools/pnpm（§8.3）。
func TestNodeFindPNPMDownload(t *testing.T) {
	// 隔离 PATH：本机可能装有 pnpm（fnm 等），探测链不得命中。
	t.Setenv("PATH", t.TempDir())
	mf := ManifestView{Root: t.TempDir()}
	p := newPNPMProvider()

	// ① 下载成功 → 落到 runtime/tools/pnpm/pnpm.cjs。
	p.download = func(url string) (io.ReadCloser, error) {
		return &stringReadCloser{s: "fake pnpm cjs"}, nil
	}
	got, err := p.findPNPM(mf)
	if err != nil || got == "" {
		t.Fatalf("下载兜底失败: got=%q err=%v", got, err)
	}
	want := filepath.Join(mf.Root, "tools", "pnpm", "pnpm.cjs")
	if got != want {
		t.Fatalf("下载产物路径应为 %s，实际 %s", want, got)
	}
	if b, err := os.ReadFile(want); err != nil || string(b) != "fake pnpm cjs" {
		t.Fatalf("下载产物内容错误: %q err=%v", b, err)
	}

	// ② 下载失败 → E_DEPS_MISSING。
	p2 := newPNPMProvider()
	p2.download = func(url string) (io.ReadCloser, error) {
		return nil, fmt.Errorf("注入下载失败")
	}
	if _, err := p2.findPNPM(ManifestView{Root: t.TempDir()}); err == nil {
		t.Fatalf("下载失败必须返回错误")
	}

	// ③ OCTRUN_PNPM 优先（不下载）。
	t.Setenv("OCTRUN_PNPM", "C:\\fake\\pnpm.cjs")
	p3 := newPNPMProvider()
	p3.download = func(url string) (io.ReadCloser, error) {
		return nil, fmt.Errorf("不应触发下载")
	}
	got3, err := p3.findPNPM(mf)
	if err != nil || got3 != "C:\\fake\\pnpm.cjs" {
		t.Fatalf("OCTRUN_PNPM 应优先: got=%q err=%v", got3, err)
	}
}

// firstOf 取切片首元素或默认值。
func firstOf(s []string, def string) string {
	if len(s) > 0 {
		return s[0]
	}
	return def
}
