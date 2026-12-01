// hy_mt_cases.go：M4 B 段 hy-mt 进程型 backend 用例（PLAN-M4 B 段判据）——
//   - TestHyMtEndToEnd：宿主面 acquire → 进程型 ensurer 全链（spawn→ready
//     握手→acquire 帧→占位响应）→ ready → release → unregistered（§9.1）
//   - TestHyMtMissingModel：真实模式（OCT_ENSURER_STUB=0）+ 权重缺失 →
//     E_MODEL_NOT_READY 透传（本机不加载权重，仅文件系统存在性校验）
package harness

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// assembleHyMtPlugins 装配 modelplug（hy-mt fixture manifest）+ hy-mt-server
// 插件（backend 脚本）进临时 root（§4.2 布局）。
func assembleHyMtPlugins(t *testing.T, root, exe string) {
	t.Helper()
	cp := func(src, dst string) {
		b, err := os.ReadFile(src)
		if err != nil {
			t.Fatalf("读 %s: %v", src, err)
		}
		if err := os.WriteFile(dst, b, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	modelDir := filepath.Join(root, "plugins", "oct.hymt-fixture")
	if err := os.MkdirAll(modelDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cp(filepath.Join(repoRoot, "examples", "modelplug", "manifest-hymt.json"),
		filepath.Join(modelDir, "manifest.json"))
	cp(exe, filepath.Join(modelDir, "modelplug.exe"))
	hsDir := filepath.Join(root, "plugins", "hy-mt-server")
	if err := os.MkdirAll(hsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cp(filepath.Join(repoRoot, "plugins", "hy-mt-server", "manifest.json"),
		filepath.Join(hsDir, "manifest.json"))
	cp(filepath.Join(repoRoot, "plugins", "hy-mt-server", "hy_mt_server.py"),
		filepath.Join(hsDir, "hy_mt_server.py"))
}

// startHyMtOctd 起带 hy-mt fixture + backend 插件的 octd。
func startHyMtOctd(t *testing.T, envPatch map[string]string) *octdInstance {
	t.Helper()
	root := t.TempDir()
	assembleHyMtPlugins(t, root, modelExe)
	return startOctd(t, root, "normal", envPatch)
}

// acquireModel 宿主面 registry.models.acquire（§5.6）。
func acquireModel(t *testing.T, hc *hostClient, modelID string, timeout time.Duration) (*envelope, error) {
	t.Helper()
	e, err := hc.call(41, "registry.models.acquire", map[string]any{"modelId": modelID}, timeout)
	return &e, err
}

// releaseModel 宿主面 registry.models.release（§5.6）。
func releaseModel(t *testing.T, hc *hostClient, modelID string, timeout time.Duration) (*envelope, error) {
	t.Helper()
	e, err := hc.call(41, "registry.models.release", map[string]any{"modelId": modelID}, timeout)
	return &e, err
}

// modelState 回读 registry.models.list 中指定模型 state。
func modelState(t *testing.T, hc *hostClient, modelID string) string {
	t.Helper()
	list := modelsList(t, hc)
	for _, e := range list {
		if e.ID == modelID {
			return e.State
		}
	}
	return ""
}

// TestHyMtEndToEnd：进程型后端全链路可验 + 占位响应通过（M4 翻译链判据）。
// 默认 OCT_ENSURER_STUB 占位：spawn → ready 首帧 → acquire → ok（warmMs=1）
// → state=ready → release → unregistered；backend 进程常驻（Cleanup 兜底回收）。
func TestHyMtEndToEnd(t *testing.T) {
	inst := startHyMtOctd(t, nil)
	if _, err := acquireModel(t, inst.client, "hy-mt2-zh-en", 30*time.Second); err != nil {
		t.Fatalf("acquire 失败: %v", err)
	}
	if st := modelState(t, inst.client, "hy-mt2-zh-en"); st != "ready" {
		t.Fatalf("acquire 后 state 应 ready，got %q", st)
	}
	// release → refCount 归零；模型资源默认 resident（§9.3 真值表：
	// 归零不卸载）→ state 保持 ready。Unload→release 帧链路由
	// resources 单测（TestProcessEnsurerEnsureOK）覆盖。
	if _, err := releaseModel(t, inst.client, "hy-mt2-zh-en", 15*time.Second); err != nil {
		t.Fatalf("release 失败: %v", err)
	}
	if st := modelState(t, inst.client, "hy-mt2-zh-en"); st != "ready" {
		t.Fatalf("resident 模型 release 后 state 应保持 ready，got %q", st)
	}
}

// TestHyMtMissingModel：真实模式（stub=0）权重缺失 → E_MODEL_NOT_READY
// （backend 只做文件系统存在性校验，不加载权重——本机 CPU 指令集不完整）。
func TestHyMtMissingModel(t *testing.T) {
	inst := startHyMtOctd(t, map[string]string{"OCT_ENSURER_STUB": "0"})
	resp, err := acquireModel(t, inst.client, "hy-mt2-zh-en", 30*time.Second)
	if err != nil {
		t.Fatalf("acquire 调用失败: %v", err)
	}
	if resp.Error == nil {
		t.Fatalf("权重缺失应返回错误，got 成功: %s", resp.Result)
	}
	if resp.Error.Code != -32019 {
		t.Fatalf("权重缺失应 E_MODEL_NOT_READY(-32019)，got %+v", resp.Error)
	}
	// 失败后模型状态回 failed（§9.1 loading→failed 路径）。
	if st := modelState(t, inst.client, "hy-mt2-zh-en"); st != "failed" {
		t.Fatalf("加载失败后 state 应 failed，got %q", st)
	}
	// 失败负例后 octd 仍存活可继续服务（backend 进程未被错误拖死）。
	modelsList(t, inst.client)
}
