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

// TestImportRejectsDowngrade（M6 C1）：普通 plugin.import 拒降级（E_INVALID_PARAMS，
// 当前版本不变）；plugin.rollback 走 allowDowngrade 旁路成功；同版本覆盖允许。
func TestImportRejectsDowngrade(t *testing.T) {
	mgr, _ := newHostPanelsFixture(t)
	id := "oct.downgrade-demo"
	v2 := filepath.Join(t.TempDir(), "v2")
	s2 := writeVersionedPlugin(t, v2, id, "2.0.0")
	if _, e := mgr.ImportPlugin(v2, s2, ""); e != nil {
		t.Fatalf("装 v2: %v", e)
	}
	// 普通 import v1 → 拒绝。
	v1 := filepath.Join(t.TempDir(), "v1")
	s1 := writeVersionedPlugin(t, v1, id, "1.0.0")
	if _, e := mgr.ImportPlugin(v1, s1, ""); e == nil || e.Code != protocol.CodeEInvalidParams {
		t.Fatalf("降级 import 应 E_INVALID_PARAMS，got %+v", e)
	}
	if rec := mgr.reg.Snapshot().Plugins[id]; rec.Version != "2.0.0" {
		t.Fatalf("拒降级后当前版本应仍为 2.0.0，got %q", rec.Version)
	}
	// 同版本覆盖仍允许（M5 裁决 1）。
	v2b := filepath.Join(t.TempDir(), "v2b")
	s2b := writeVersionedPlugin(t, v2b, id, "2.0.0")
	if _, e := mgr.ImportPlugin(v2b, s2b, ""); e != nil {
		t.Fatalf("同版本覆盖应允许: %v", e)
	}
	// 先升到 v3（归档 v2），再 rollback → v2 是降级但走 allowDowngrade 旁路成功。
	v3 := filepath.Join(t.TempDir(), "v3")
	s3 := writeVersionedPlugin(t, v3, id, "3.0.0")
	if _, e := mgr.ImportPlugin(v3, s3, ""); e != nil {
		t.Fatalf("升 v3: %v", e)
	}
	out, e := mgr.RollbackPlugin(id)
	if e != nil {
		t.Fatalf("rollback 应走 allowDowngrade 旁路成功: %v", e)
	}
	if out["version"] != "2.0.0" || out["rolledBack"] != true {
		t.Fatalf("rollback 结果 = %+v", out)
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
	if rec.PackageHash != "" {
		t.Fatalf("回滚（目录来源）后 packageHash 应为空，got %q", rec.PackageHash)
	}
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
	if len(rec.Versions) != maxKeptVersions {
		t.Fatalf("历史版本 %d 条，want %d", len(rec.Versions), maxKeptVersions)
	}
	// 超限目录被删：再装 v4 后 v2 从 registry 被挤出（保留 3.0.0/1.0.0），
	// 磁盘上 v2 目录也删掉（pruneVersions 按 registry 保留集清理）。
	v4 := filepath.Join(t.TempDir(), "v4")
	s4 := writeVersionedPlugin(t, v4, id, "4.0.0")
	if _, e := mgr.ImportPlugin(v4, s4, ""); e != nil {
		t.Fatalf("装 v4: %v", e)
	}
	rec = mgr.reg.Snapshot().Plugins[id]
	if len(rec.Versions) != maxKeptVersions {
		t.Fatalf("历史版本 %d 条，want %d", len(rec.Versions), maxKeptVersions)
	}
	for _, v := range rec.Versions {
		if v.Version == "2.0.0" {
			t.Fatalf("超限历史仍保留 2.0.0: %+v", rec.Versions)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "state", "plugin-versions", id, "2.0.0")); err == nil {
		t.Fatal("超限历史目录 2.0.0 未删除")
	}
}

// TestSameVersionReinstallNoDuplicateArchive 同版本重复覆盖安装不重复归档/不入链。
func TestSameVersionReinstallNoDuplicateArchive(t *testing.T) {
	mgr, _ := newHostPanelsFixture(t)
	id := "oct.same-ver"
	v1 := filepath.Join(t.TempDir(), "v1")
	s1 := writeVersionedPlugin(t, v1, id, "1.0.0")
	if _, e := mgr.ImportPlugin(v1, s1, ""); e != nil {
		t.Fatalf("装 v1: %v", e)
	}
	// 同版本再装两次：versions 不应出现 1.0.0 历史条目。
	for i := 0; i < 2; i++ {
		if _, e := mgr.ImportPlugin(v1, s1, ""); e != nil {
			t.Fatalf("重装同版本 #%d: %v", i, e)
		}
	}
	rec := mgr.reg.Snapshot().Plugins[id]
	if rec.Version != "1.0.0" {
		t.Fatalf("版本 = %s", rec.Version)
	}
	if len(rec.Versions) != 0 {
		t.Fatalf("同版本重装不应产生历史: %+v", rec.Versions)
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

// TestArchiveFailureAbortsImport 归档 IO 失败中止安装（不得吞掉丢历史）。
// 造法：把历史版本目录的父级 state/plugin-versions/<id> 做成同名文件 →
// mkdir 失败 → archiveCurrentVersion 回 E_IO → 安装中止，旧版本仍在、registry 不变。
func TestArchiveFailureAbortsImport(t *testing.T) {
	mgr, root := newHostPanelsFixture(t)
	id := "oct.archive-fail"
	v1 := filepath.Join(t.TempDir(), "v1")
	s1 := writeVersionedPlugin(t, v1, id, "1.0.0")
	if _, e := mgr.ImportPlugin(v1, s1, ""); e != nil {
		t.Fatalf("装 v1: %v", e)
	}
	// 阻断 history 目录创建：state/plugin-versions/<id> 占成文件。
	blocker := filepath.Join(root, "state", "plugin-versions", id)
	if err := os.MkdirAll(filepath.Dir(blocker), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(blocker, []byte("block"), 0o644); err != nil {
		t.Fatal(err)
	}
	v2 := filepath.Join(t.TempDir(), "v2")
	s2 := writeVersionedPlugin(t, v2, id, "2.0.0")
	_, e := mgr.ImportPlugin(v2, s2, "")
	if e == nil || e.Code != -32010 {
		t.Fatalf("归档失败应回 E_IO(-32010) 并中止安装，got %+v", e)
	}
	// 旧版本未被动过：registry 仍 1.0.0，depsState 仍 ready。
	rec := mgr.reg.Snapshot().Plugins[id]
	if rec.Version != "1.0.0" {
		t.Fatalf("安装中止后版本应仍 1.0.0，got %s", rec.Version)
	}
}
