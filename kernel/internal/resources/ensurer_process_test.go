package resources

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"superware/kernel/internal/errs"
	"superware/kernel/internal/logx"
	"superware/kernel/pkg/protocol"
)

// stubBackendPy 是测试用 backend 假体（就绪协议 peer）。行为经
// HY_MT_TEST_BEHAVIOR 环境变量切换：silent（不发 ready）/
// no-acquire（不回 acquire）/ crash-after-acquire（acquire 后崩溃）。
// 与 plugins/hy-mt-server/hy_mt_server.py 同协议、纯标准库。
const stubBackendPy = `import json, os, sys
behavior = os.environ.get("HY_MT_TEST_BEHAVIOR", "")
stub = os.environ.get("OCT_ENSURER_STUB", "1") != "0"
def send(o):
    sys.stdout.write(json.dumps(o) + "\n"); sys.stdout.flush()
if behavior != "silent":
    frame = {"v": 1, "type": "ready", "backend": "stub", "stub": stub}
    ms = [x for x in os.environ.get("HY_MT_TEST_MODELS", "").split(",") if x]
    if ms:
        frame["models"] = ms
    send(frame)
for line in sys.stdin:
    req = json.loads(line)
    if req.get("method") == "shutdown":
        break
    mid = req.get("id"); method = req.get("method")
    if behavior == "no-acquire":
        continue
    if behavior == "crash-after-acquire" and method == "acquire":
        sys.exit(9)
    if method == "acquire":
        m = req["params"]["model"]
        if not stub and not os.path.exists(req["params"].get("path", "")):
            send({"id": mid, "ok": False, "error": {"code": -32019, "message": "weight missing"}})
            continue
        send({"id": mid, "ok": True, "result": {"warmMs": 1}})
    elif method == "release":
        send({"id": mid, "ok": True, "result": {}})
`

// testPython 探测本机 python 解释器（OCTRUN_PYTHON → PATH → uv run）。
func testPython(t *testing.T) string {
	t.Helper()
	if p := os.Getenv("OCTRUN_PYTHON"); p != "" {
		return p
	}
	if p, err := exec.LookPath("python"); err == nil {
		return p
	}
	uv, err := exec.LookPath("uv")
	if err != nil {
		t.Skip("本机无 python/uv，跳过进程型 ensurer 测试")
	}
	out, err := exec.Command(uv, "run", "--no-project", "python", "-c", "import sys;print(sys.executable)").Output()
	if err != nil {
		t.Skipf("uv python 探测失败: %v", err)
	}
	return strings.TrimSpace(string(out))
}

// newTestEnsurer 建测试 ensurer：pluginsDir = 临时目录（含 stub backend
// 脚本与行为开关）。
func newTestEnsurer(t *testing.T, behavior string) (*ProcessEnsurer, string) {
	t.Helper()
	log, err := logx.New("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { log.Close() })
	dir := filepath.Join(t.TempDir(), "stub")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "hy_mt_server.py"), []byte(stubBackendPy), 0o644); err != nil {
		t.Fatal(err)
	}
	// M5 段 G：backend 入口由 manifest entry 声明驱动（不再硬编码脚本名）。
	mf := `{"id":"stub","type":"python","entry":"hy_mt_server.py"}`
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(mf), 0o644); err != nil {
		t.Fatal(err)
	}
	if behavior != "" {
		t.Setenv("HY_MT_TEST_BEHAVIOR", behavior)
	}
	t.Setenv("OCTRUN_PYTHON", testPython(t))
	t.Setenv("OCT_ENSURER_LOAD_TIMEOUT_MS", "5000")
	return NewProcessEnsurer(log, filepath.Dir(dir), nil), dir
}

// resolverBackend 指定 backend 名的固定映射 resolver（段 G 新测试用）。
func resolverBackend(backend string) ModelResolver {
	return func(id string) (ModelRef, *errs.Error) {
		return ModelRef{Backend: backend, Path: "unused-in-stub", Quant: "q4_K_M"}, nil
	}
}

// testResolver 固定映射 resolver（backend=stub；path 可控）。
func testResolver(path string) ModelResolver {
	return func(id string) (ModelRef, *errs.Error) {
		return ModelRef{Backend: "stub", Path: path, Quant: "q4_K_M"}, nil
	}
}

func TestProcessEnsurerEnsureOK(t *testing.T) {
	e, _ := newTestEnsurer(t, "")
	e.resolver = testResolver("unused-in-stub")
	t.Cleanup(e.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := e.Ensure(ctx, "hy-mt2-zh-en"); err != nil {
		t.Fatalf("Ensure stub 应成功: %v", err)
	}
	if !e.Stub() {
		t.Fatalf("默认应 stub 模式")
	}
	// 二次 Ensure 复用进程（RefCount 由资源层管，这里验进程复用不报错）。
	if err := e.Ensure(ctx, "hy-mt2-en-zh"); err != nil {
		t.Fatalf("二次 Ensure 应复用进程成功: %v", err)
	}
	e.Unload("hy-mt2-zh-en")
	e.Unload("hy-mt2-en-zh")
}

// TestReadyModelsConsistent（M6 B2/167）：ready.models 与 manifest
// providesModels 一致 → 记录 ready 模型且无诊断告警。
func TestReadyModelsConsistent(t *testing.T) {
	e, dir := newTestEnsurer(t, "")
	mf := `{"id":"stub","type":"python","entry":"hy_mt_server.py","providesModels":[{"id":"m1"},{"id":"m2"}]}`
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(mf), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HY_MT_TEST_MODELS", "m2,m1") // 顺序无关
	e.resolver = testResolver("unused")
	t.Cleanup(e.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := e.Ensure(ctx, "m1"); err != nil {
		t.Fatalf("Ensure 应成功: %v", err)
	}
	ready, diag := e.BackendModels("stub")
	if len(ready) != 2 || diag != "" {
		t.Fatalf("一致场景不应有诊断，got ready=%v diag=%q", ready, diag)
	}
}

// TestReadyModelsMismatch（M6 B2/167）：ready.models 与能力视图不一致 →
// 记录可读诊断（缺失/多余列表），Ensure 仍成功不崩。
func TestReadyModelsMismatch(t *testing.T) {
	e, dir := newTestEnsurer(t, "")
	mf := `{"id":"stub","type":"python","entry":"hy_mt_server.py","providesModels":[{"id":"m1"},{"id":"m2"}]}`
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(mf), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HY_MT_TEST_MODELS", "m1,m3")
	e.resolver = testResolver("unused")
	t.Cleanup(e.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := e.Ensure(ctx, "m1"); err != nil {
		t.Fatalf("不一致不应阻断 Ensure: %v", err)
	}
	ready, diag := e.BackendModels("stub")
	if len(ready) != 2 || !strings.Contains(diag, "缺失=[m2]") || !strings.Contains(diag, "多余=[m3]") {
		t.Fatalf("诊断应列出缺失 m2/多余 m3，got ready=%v diag=%q", ready, diag)
	}
}

// TestReadyModelsMissing（M6 B2/167）：backend 未发 models 但 manifest 有声明 →
// 可读诊断（缺少 models 字段），不静默。
func TestReadyModelsMissing(t *testing.T) {
	e, dir := newTestEnsurer(t, "")
	mf := `{"id":"stub","type":"python","entry":"hy_mt_server.py","providesModels":[{"id":"m1"}]}`
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(mf), 0o644); err != nil {
		t.Fatal(err)
	}
	e.resolver = testResolver("unused")
	t.Cleanup(e.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := e.Ensure(ctx, "m1"); err != nil {
		t.Fatalf("Ensure 应成功: %v", err)
	}
	ready, diag := e.BackendModels("stub")
	if len(ready) != 0 || !strings.Contains(diag, "缺少 models 字段") {
		t.Fatalf("应告警缺少 models，got ready=%v diag=%q", ready, diag)
	}
}

// TestProcessEnsurerMissingWeight：真实模式（stub=0）下权重缺失 →
// E_MODEL_NOT_READY 透传（本机不加载权重，仅文件系统存在性校验）。
func TestProcessEnsurerMissingWeight(t *testing.T) {
	t.Setenv("OCT_ENSURER_STUB", "0")
	e, _ := newTestEnsurer(t, "")
	e.resolver = testResolver(filepath.Join(t.TempDir(), "not-exist.gguf"))
	t.Cleanup(e.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := e.Ensure(ctx, "hy-mt2-zh-en")
	var ee *errs.Error
	if !errors.As(err, &ee) || ee.Code != protocol.CodeEModelNotReady {
		t.Fatalf("权重缺失应 E_MODEL_NOT_READY(-32019)，got %v", err)
	}
}

// TestProcessEnsurerReadyTimeout：backend 不发 ready → 独立预算超时 →
// E_MODEL_LOAD_TIMEOUT（拍板：各自计时各自杀进程）。
func TestProcessEnsurerReadyTimeout(t *testing.T) {
	e, _ := newTestEnsurer(t, "silent")
	e.resolver = testResolver("x")
	t.Setenv("OCT_ENSURER_LOAD_TIMEOUT_MS", "1000")
	e.loadTimeout = time.Second
	t.Cleanup(e.Close)
	ctx := context.Background()
	start := time.Now()
	err := e.Ensure(ctx, "hy-mt2-zh-en")
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("ready 超时应约 1s，实际 %v", d)
	}
	var ee *errs.Error
	if !errors.As(err, &ee) || ee.Code != protocol.CodeEModelLoadTimeout {
		t.Fatalf("ready 超时应 E_MODEL_LOAD_TIMEOUT(-32017)，got %v", err)
	}
}

// TestProcessEnsurerAcquireTimeout：ready 后不回 acquire → 独立预算超时
// （与 ready 预算分开计时——拍板）。
func TestProcessEnsurerAcquireTimeout(t *testing.T) {
	e, _ := newTestEnsurer(t, "no-acquire")
	e.resolver = testResolver("x")
	t.Setenv("OCT_ENSURER_LOAD_TIMEOUT_MS", "1000")
	e.loadTimeout = time.Second
	t.Cleanup(e.Close)
	ctx := context.Background()
	err := e.Ensure(ctx, "hy-mt2-zh-en")
	var ee *errs.Error
	if !errors.As(err, &ee) || ee.Code != protocol.CodeEModelLoadTimeout {
		t.Fatalf("acquire 超时应 E_MODEL_LOAD_TIMEOUT(-32017)，got %v", err)
	}
}

// TestProcessEnsurerCrashRecover：backend 崩溃 → 在途错误传播；下次 Ensure
// 自动重启新进程（生命周期自愈）。
func TestProcessEnsurerCrashRecover(t *testing.T) {
	e, _ := newTestEnsurer(t, "crash-after-acquire")
	e.resolver = testResolver("x")
	t.Cleanup(e.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	// 第一次 acquire 触发崩溃（脚本 exit 9）→ EOF → E_MODEL_NOT_READY。
	if err := e.Ensure(ctx, "hy-mt2-zh-en"); err == nil {
		t.Fatalf("backend 崩溃应报错")
	}
	// 恢复：关闭行为开关后重启进程（同 ProcessEnsurer 实例）。
	t.Setenv("HY_MT_TEST_BEHAVIOR", "")
	if err := e.Ensure(ctx, "hy-mt2-zh-en"); err != nil {
		t.Fatalf("崩溃后重启进程应成功: %v", err)
	}
}

// TestProcessEnsurerResolverReject：resolver 未知模型 → E_MODEL_NOT_READY。
func TestProcessEnsurerResolverReject(t *testing.T) {
	e, _ := newTestEnsurer(t, "")
	e.resolver = func(id string) (ModelRef, *errs.Error) {
		return ModelRef{}, errs.ModelNotReady(id)
	}
	t.Cleanup(e.Close)
	err := e.Ensure(context.Background(), "nope")
	var ee *errs.Error
	if !errors.As(err, &ee) || ee.Code != protocol.CodeEModelNotReady {
		t.Fatalf("未知模型应 E_MODEL_NOT_READY，got %v", err)
	}
}

// TestProcessEnsurerEntryFromManifest：M5 段 G——backend 入口由 manifest
// entry 声明驱动（自定义脚本名可启动；缺 manifest/非 python 类型 → 明确
// E_MODEL_NOT_READY，不再硬编码 hy_mt_server.py）。
func TestProcessEnsurerEntryFromManifest(t *testing.T) {
	log, err := logx.New("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { log.Close() })
	t.Setenv("OCTRUN_PYTHON", testPython(t))
	t.Setenv("OCT_ENSURER_LOAD_TIMEOUT_MS", "5000")
	pluginsDir := t.TempDir()

	// ① 自定义 entry 名 + python 类型：按 manifest 定位并握手成功。
	dir := filepath.Join(pluginsDir, "custom-backend")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "entry_custom.py"), []byte(stubBackendPy), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"),
		[]byte(`{"id":"custom-backend","type":"python","entry":"entry_custom.py"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	e := NewProcessEnsurer(log, pluginsDir, resolverBackend("custom-backend"))
	t.Cleanup(e.Close)
	if err := e.Ensure(context.Background(), "m1"); err != nil {
		t.Fatalf("manifest entry 启动应成功: %v", err)
	}

	// ② 缺 manifest → E_MODEL_NOT_READY。
	noMf := filepath.Join(pluginsDir, "no-manifest")
	if err := os.MkdirAll(noMf, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(noMf, "hy_mt_server.py"), []byte(stubBackendPy), 0o644); err != nil {
		t.Fatal(err)
	}
	e2 := NewProcessEnsurer(log, pluginsDir, resolverBackend("no-manifest"))
	t.Cleanup(e2.Close)
	err = e2.Ensure(context.Background(), "m2")
	var ee2 *errs.Error
	if !errors.As(err, &ee2) || ee2.Code != protocol.CodeEModelNotReady {
		t.Fatalf("缺 manifest 应 E_MODEL_NOT_READY(-32019)，got %v", err)
	}

	// ③ entry 越界（../）→ 拒绝。
	esc := filepath.Join(pluginsDir, "escape")
	if err := os.MkdirAll(esc, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(esc, "manifest.json"),
		[]byte(`{"id":"escape","type":"python","entry":"../custom-backend/entry_custom.py"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	e3 := NewProcessEnsurer(log, pluginsDir, resolverBackend("escape"))
	t.Cleanup(e3.Close)
	err = e3.Ensure(context.Background(), "m3")
	var ee3 *errs.Error
	if !errors.As(err, &ee3) || ee3.Code != protocol.CodeEModelNotReady {
		t.Fatalf("entry 越界应 E_MODEL_NOT_READY，got %v", err)
	}
}
