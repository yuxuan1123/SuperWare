package lifecycle

// plugin_versions_test.go：.octx 安装 + 版本归档 + 回滚（M5 段 A，裁决 3/4）。

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"superware/kernel/pkg/protocol"
)

// fixtureManifestVer 与 fixtureManifest 同形，版本可变（回滚用例需要）。
func fixtureManifestVer(id, name, ver string) string {
	return `{
  "schemaVersion": 2,
  "id": "` + id + `",
  "name": "` + name + `",
  "version": "` + ver + `",
  "minHostVersion": "2.0.0",
  "kind": "tool",
  "type": "go",
  "entry": "fixture.exe",
  "maintainer": { "name": "SuperWare Team" },
  "permissions": [],
  "functions": [{ "name": "` + id + `.echo", "method": "echo", "desc": "echo" }],
  "load_mode": "lazy",
  "limits": { "request_timeout_ms": 30000 }
}`
}

func writeVersionedPlugin(t *testing.T, dir, id, ver string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	mf := fixtureManifestVer(id, "Fixture Ver", ver)
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(mf), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "fixture.exe"), []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(mf))
	return hex.EncodeToString(sum[:])
}

// TestOctxImportPackage .octx 整包安装：双 hash 校验（裁决 3）。
func TestOctxImportPackage(t *testing.T) {
	mgr, root := newHostPanelsFixture(t)
	id := "oct.octx-demo"
	src := filepath.Join(t.TempDir(), id)
	sum := writeVersionedPlugin(t, src, id, "1.0.0")

	pkg := filepath.Join(t.TempDir(), id+".octx")
	info, err := PackOctx(src, pkg)
	if err != nil {
		t.Fatalf("PackOctx: %v", err)
	}

	// 整包 hash 不符 → E_INSTALL_HASH_MISMATCH。
	_, e := mgr.ImportPlugin(pkg, sum, "00"+info.PackageSHA256[2:])
	if e == nil || e.Code != protocol.CodeEInstallHashMismatch {
		t.Fatalf("整包 hash 不符应回 E_INSTALL_HASH_MISMATCH，got %+v", e)
	}

	// 正确双 hash → 安装成功，registry 记 packageHash。
	out, e := mgr.ImportPlugin(pkg, info.ManifestSHA256, info.PackageSHA256)
	if e != nil {
		t.Fatalf("ImportPlugin(.octx): %v", e)
	}
	if out["version"] != "1.0.0" {
		t.Fatalf("version: %v", out["version"])
	}
	rec := mgr.reg.Snapshot().Plugins[id]
	if rec.PackageHash != info.PackageSHA256 {
		t.Fatalf("registry.packageHash = %q，want %q", rec.PackageHash, info.PackageSHA256)
	}
	if _, err := os.Stat(filepath.Join(root, "state", "plugins-installed", id, "fixture.exe")); err != nil {
		t.Fatalf("安装目录缺 fixture.exe: %v", err)
	}
	// 临时解包目录应被清理。
	if entries, _ := os.ReadDir(filepath.Join(root, "state", "tmp")); len(entries) != 0 {
		t.Fatalf("state/tmp 未清理: %d 项", len(entries))
	}
}

// TestRollbackToPreviousVersion 覆盖安装归档 + 回滚（裁决 4：保留 2 版、数据区不动）。
func TestRollbackToPreviousVersion(t *testing.T) {
	mgr, root := newHostPanelsFixture(t)
	id := "oct.ver-demo"

	v1 := filepath.Join(t.TempDir(), "v1")
	s1 := writeVersionedPlugin(t, v1, id, "1.0.0")
	if _, e := mgr.ImportPlugin(v1, s1, ""); e != nil {
		t.Fatalf("装 v1: %v", e)
	}
	// 数据区埋点：回滚不得动它。
	dataFile := filepath.Join(root, "state", "plugins", id, "data.txt")
	if err := os.MkdirAll(filepath.Dir(dataFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dataFile, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}

	v2 := filepath.Join(t.TempDir(), "v2")
	s2 := writeVersionedPlugin(t, v2, id, "2.0.0")
	if _, e := mgr.ImportPlugin(v2, s2, ""); e != nil {
		t.Fatalf("装 v2: %v", e)
	}
	rec := mgr.reg.Snapshot().Plugins[id]
	if rec.Version != "2.0.0" {
		t.Fatalf("当前版本 = %s，want 2.0.0", rec.Version)
	}
	if len(rec.Versions) != 1 || rec.Versions[0].Version != "1.0.0" {
		t.Fatalf("历史版本 = %+v，want [1.0.0]", rec.Versions)
	}
	archived := filepath.Join(root, "state", "plugin-versions", id, "1.0.0", "manifest.json")
	if _, err := os.Stat(archived); err != nil {
		t.Fatalf("历史版本目录缺 manifest: %v", err)
	}

	out, e := mgr.RollbackPlugin(id)
	if e != nil {
		t.Fatalf("RollbackPlugin: %v", e)
	}
	if out["version"] != "1.0.0" || out["rolledBack"] != true {
		t.Fatalf("回滚结果 = %+v", out)
	}
	rec = mgr.reg.Snapshot().Plugins[id]
	if rec.Version != "1.0.0" {
		t.Fatalf("回滚后版本 = %s，want 1.0.0", rec.Version)
	}
	// 回滚后历史里是 2.0.0（可再滚回去）。
	if len(rec.Versions) != 1 || rec.Versions[0].Version != "2.0.0" {
		t.Fatalf("回滚后历史 = %+v，want [2.0.0]", rec.Versions)
	}
	if b, err := os.ReadFile(dataFile); err != nil || string(b) != "keep" {
		t.Fatalf("数据区被动过: %q %v", b, err)
	}
	// 保留上限：再装 v3 → 历史最多 2 条。
	v3 := filepath.Join(t.TempDir(), "v3")
	s3 := writeVersionedPlugin(t, v3, id, "3.0.0")
	if _, e := mgr.ImportPlugin(v3, s3, ""); e != nil {
		t.Fatalf("装 v3: %v", e)
	}
	rec = mgr.reg.Snapshot().Plugins[id]
	if len(rec.Versions) > maxKeptVersions {
		t.Fatalf("历史版本 %d 条，超上限 %d", len(rec.Versions), maxKeptVersions)
	}
}

// TestRollbackNoHistory 无历史版本 → E_INVALID_PARAMS（不伪造成功）。
func TestRollbackNoHistory(t *testing.T) {
	mgr, _ := newHostPanelsFixture(t)
	id := "oct.no-hist"
	src := filepath.Join(t.TempDir(), id)
	sum := writeVersionedPlugin(t, src, id, "1.0.0")
	if _, e := mgr.ImportPlugin(src, sum, ""); e != nil {
		t.Fatalf("装 v1: %v", e)
	}
	_, e := mgr.RollbackPlugin(id)
	if e == nil || e.Code != protocol.CodeEInvalidParams {
		t.Fatalf("无历史版本应回 E_INVALID_PARAMS，got %+v", e)
	}
	if _, e := mgr.RollbackPlugin("oct.nobody"); e == nil || e.Code != protocol.CodeEPluginMissing {
		t.Fatalf("未登记插件应回 E_PLUGIN_MISSING，got %+v", e)
	}
}
