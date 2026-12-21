package lifecycle

// M4 G 段（PLAN-M4 §7）内核七方法单测：
// ① import/remove 落 registry.json（含审计行）+ 安装目录拷贝/删除 +
//    deleteData 默认保留语义（§4.3）；
// ② plugin settings 持久化回读；
// ③ hotkeys 冲突检测（E_HOTKEY_CONFLICT）+ 写盘回读；
// ④ registry.list / command.list 快照语义。

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"superware/kernel/internal/conversions"
	"superware/kernel/internal/logx"
	"superware/kernel/internal/models"
	"superware/kernel/internal/perms"
	"superware/kernel/internal/registry"
	"superware/kernel/internal/resources"
	rtx "superware/kernel/internal/runtime"
	"superware/kernel/pkg/protocol"
)

// fixtureManifest 生成合法最小 manifest（对齐 captureplug 样板，
// 附加 commands/hotkeys/settingsSchema 供 G 段断言）。
func fixtureManifest(id, name string) string {
	return `{
  "schemaVersion": 2,
  "id": "` + id + `",
  "name": "` + name + `",
  "version": "0.1.0",
  "minHostVersion": "2.0.0",
  "kind": "tool",
  "type": "go",
  "entry": "fixture.exe",
  "maintainer": { "name": "SuperWare Team" },
  "tags": ["m4", "fixture"],
  "permissions": [],
  "functions": [
    { "name": "` + id + `.echo", "method": "echo", "desc": "echo fixture" }
  ],
  "commands": [
    { "name": "/echo", "desc": "echo 命令", "method": "echo", "params": [
      { "name": "text", "type": "string" }
    ] }
  ],
  "hotkeys": [
    { "id": "one", "combo": "Alt+X", "method": "echo" }
  ],
  "settingsSchema": {
    "threshold": { "type": "number", "default": 0.5, "description": "阈值" }
  },
  "load_mode": "lazy",
  "limits": { "request_timeout_ms": 30000 }
}`
}

// newHostPanelsFixture 构造 G 段测试 Manager（root 为临时目录）。
func newHostPanelsFixture(t *testing.T) (*Manager, string) {
	t.Helper()
	root := t.TempDir()
	return newHostPanelsManager(t, root), root
}

// newHostPanelsManager 在同一 root 上构造 Manager（removed 压制/重装复位
// 用例需要「重启」语义，M4 G 段裁决 #2）。
func newHostPanelsManager(t *testing.T, root string) *Manager {
	t.Helper()
	log, err := logx.New("")
	if err != nil {
		t.Fatalf("logx.New: %v", err)
	}
	t.Cleanup(func() { log.Close() })
	gate, err := perms.New(filepath.Join(root, "state", "perms.json"))
	if err != nil {
		t.Fatalf("perms.New: %v", err)
	}
	reg, err := registry.Open(filepath.Join(root, "state", "registry.json"))
	if err != nil {
		t.Fatalf("registry.Open: %v", err)
	}
	return &Manager{
		root:    root,
		log:     log,
		gate:    gate,
		reg:     reg,
		rt:      rtx.New("", ""),
		res:     resources.NewManager(log, nil, nil),
		graph:   conversions.NewGraph(),
		cache:   conversions.NewCache(filepath.Join(root, "cache")),
		models:  models.NewStore(nil),
		caps:    models.NewSem(),
		plugins: map[string]*Plugin{},
		funcs:   map[string]fnEntry{},
		emit:    func(protocol.EventParams) {},
	}
}

// writeFixturePlugin 落一个 fixture 插件目录并返回 {dir, sha256}。
func writeFixturePlugin(t *testing.T, dir, id, name string) (string, string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	mf := fixtureManifest(id, name)
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(mf), 0o644); err != nil {
		t.Fatalf("写 manifest: %v", err)
	}
	// entry 存在性校验（§7.4 加载期）：占位可执行文件（不进 git 的测试产物）。
	if err := os.WriteFile(filepath.Join(dir, "fixture.exe"), []byte("stub"), 0o755); err != nil {
		t.Fatalf("写 entry: %v", err)
	}
	sum := sha256.Sum256([]byte(mf))
	return dir, hex.EncodeToString(sum[:])
}

func TestImportRemoveRegistry(t *testing.T) {
	mgr, root := newHostPanelsFixture(t)
	srcDir := filepath.Join(t.TempDir(), "src-oct.fixture-g")
	_, sum := writeFixturePlugin(t, srcDir, "oct.fixture-g", "Fixture G")

	// import：登记 + 拷贝 + 审计。
	out, e := mgr.ImportPlugin(srcDir, sum, "")
	if e != nil {
		t.Fatalf("ImportPlugin: %v", e)
	}
	if out["pluginId"] != "oct.fixture-g" {
		t.Fatalf("pluginId: %v", out)
	}
	dest := filepath.Join(root, "state", "plugins-installed", "oct.fixture-g")
	if _, err := os.Stat(filepath.Join(dest, "manifest.json")); err != nil {
		t.Fatalf("安装目录 manifest 缺失: %v", err)
	}
	snap := mgr.reg.Snapshot()
	rec, ok := snap.Plugins["oct.fixture-g"]
	if !ok || rec.State != "installed" {
		t.Fatalf("registry 登记缺失或 state 非 installed: %+v", snap.Plugins)
	}
	if len(rec.Audit) == 0 || rec.Audit[len(rec.Audit)-1].Evt != "imported" {
		t.Fatalf("import 审计行缺失: %+v", rec.Audit)
	}
	if _, ok := mgr.plugins["oct.fixture-g"]; !ok {
		t.Fatal("m.plugins 未登记")
	}

	// 数据区预写：remove 默认保留（§4.3 deleteData=false）。
	dataDir := filepath.Join(root, "state", "plugins", "oct.fixture-g")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	out2, e := mgr.RemovePlugin("oct.fixture-g", false)
	if e != nil || out2["removed"] != true {
		t.Fatalf("RemovePlugin: %v %v", out2, e)
	}
	if _, ok := mgr.plugins["oct.fixture-g"]; ok {
		t.Fatal("m.plugins 未注销")
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("安装目录未删除")
	}
	if _, err := os.Stat(filepath.Join(dataDir, "keep.txt")); err != nil {
		t.Fatalf("deleteData=false 应保留数据区: %v", err)
	}
	snap = mgr.reg.Snapshot()
	rec = snap.Plugins["oct.fixture-g"]
	if rec.State != "removed" || rec.Audit[len(rec.Audit)-1].Evt != "removed" {
		t.Fatalf("remove 审计行缺失: %+v", rec)
	}

	// 再装 + deleteData=true 删除数据区。
	if _, e := mgr.ImportPlugin(srcDir, sum, ""); e != nil {
		t.Fatalf("重装: %v", e)
	}
	if _, e := mgr.RemovePlugin("oct.fixture-g", true); e != nil {
		t.Fatalf("remove deleteData: %v", e)
	}
	if _, err := os.Stat(dataDir); !os.IsNotExist(err) {
		t.Fatal("deleteData=true 应删除数据区")
	}

	// 负例：不存在插件。
	if _, e := mgr.RemovePlugin("oct.nope", false); e == nil || e.Code != protocol.CodeEPluginMissing {
		t.Fatalf("应 E_PLUGIN_MISSING: %v", e)
	}
}

func TestImportShaMismatchAndValidation(t *testing.T) {
	mgr, _ := newHostPanelsFixture(t)
	srcDir, _ := writeFixturePlugin(t, filepath.Join(t.TempDir(), "src-bad"), "oct.fixture-bad", "Bad")

	// 哈希不符 → E_INSTALL_HASH_MISMATCH（M4 G 段裁决 #6：-32022）。
	_, e := mgr.ImportPlugin(srcDir, "0000000000000000000000000000000000000000000000000000000000000000", "")
	if e == nil || e.Code != protocol.CodeEInstallHashMismatch {
		t.Fatalf("应 E_INSTALL_HASH_MISMATCH: %v", e)
	}
	// 校验失败（manifest 非法）→ E_INVALID_PARAMS。
	bad := filepath.Join(t.TempDir(), "src-invalid")
	_ = os.MkdirAll(bad, 0o755)
	mf := `{"schemaVersion": 2, "id": "oct.bad"}` // 缺必填字段
	_ = os.WriteFile(filepath.Join(bad, "manifest.json"), []byte(mf), 0o644)
	sum := sha256.Sum256([]byte(mf))
	_, e = mgr.ImportPlugin(bad, hex.EncodeToString(sum[:]), "")
	if e == nil || e.Code != protocol.CodeEInvalidParams {
		t.Fatalf("应 E_INVALID_PARAMS: %v", e)
	}
}

func TestPluginSettingsPersist(t *testing.T) {
	mgr, root := newHostPanelsFixture(t)
	srcDir, sum := writeFixturePlugin(t, filepath.Join(t.TempDir(), "src-set"), "oct.fixture-set", "Set")
	if _, e := mgr.ImportPlugin(srcDir, sum, ""); e != nil {
		t.Fatalf("import: %v", e)
	}
	if e := mgr.SetPluginSettings("oct.fixture-set", map[string]any{"threshold": 0.8, "mode": "fast"}); e != nil {
		t.Fatalf("SetPluginSettings: %v", e)
	}
	if _, err := os.Stat(filepath.Join(root, "state", "settings", "oct.fixture-set.json")); err != nil {
		t.Fatalf("settings 文件未落盘: %v", err)
	}
	got, e := mgr.GetPluginSettings("oct.fixture-set")
	if e != nil {
		t.Fatalf("GetPluginSettings: %v", e)
	}
	if got["threshold"] != 0.8 || got["mode"] != "fast" {
		t.Fatalf("回读不一致: %+v", got)
	}
	// 不存在插件 → E_PLUGIN_MISSING。
	if _, e := mgr.GetPluginSettings("oct.nope"); e == nil || e.Code != protocol.CodeEPluginMissing {
		t.Fatalf("应 E_PLUGIN_MISSING: %v", e)
	}
}

func TestHotkeysConflictAndPersist(t *testing.T) {
	mgr, root := newHostPanelsFixture(t)
	srcDir, sum := writeFixturePlugin(t, filepath.Join(t.TempDir(), "src-hk"), "oct.fixture-hk", "HK")
	if _, e := mgr.ImportPlugin(srcDir, sum, ""); e != nil {
		t.Fatalf("import: %v", e)
	}
	// 覆盖 own hotkey 同 combo → 不冲突（同条目）。
	if _, e := mgr.HotkeysSet("oct.fixture-hk", "one", "Ctrl+Shift+K"); e != nil {
		t.Fatalf("同条目重设应成功: %v", e)
	}
	// 另一 hotkeyId 占用已声明 combo Alt+X → 与 manifest 声明冲突。
	_, e := mgr.HotkeysSet("oct.fixture-hk", "two", "Alt+X")
	if e == nil || e.Code != protocol.CodeEHotkeyConflict {
		t.Fatalf("应 E_HOTKEY_CONFLICT: %v", e)
	}
	// 落盘回读。
	if _, err := os.Stat(filepath.Join(root, "state", "hotkeys.json")); err != nil {
		t.Fatalf("hotkeys.json 未落盘: %v", err)
	}
	over, e := mgr.HotkeysGet()
	if e != nil {
		t.Fatalf("HotkeysGet: %v", e)
	}
	if over["oct.fixture-hk::one"] != "Ctrl+Shift+K" {
		t.Fatalf("覆盖表回读: %+v", over)
	}
	// combo 空 → 清除覆盖。
	if _, e := mgr.HotkeysSet("oct.fixture-hk", "one", ""); e != nil {
		t.Fatalf("清除: %v", e)
	}
	over, _ = mgr.HotkeysGet()
	if _, ok := over["oct.fixture-hk::one"]; ok {
		t.Fatal("清除覆盖失败")
	}
}

func TestRegistryListAndCommandList(t *testing.T) {
	mgr, _ := newHostPanelsFixture(t)
	srcDir, sum := writeFixturePlugin(t, filepath.Join(t.TempDir(), "src-cl"), "oct.fixture-cl", "CL")
	if _, e := mgr.ImportPlugin(srcDir, sum, ""); e != nil {
		t.Fatalf("import: %v", e)
	}
	rows := mgr.RegistryList()
	if len(rows) != 1 || rows[0]["id"] != "oct.fixture-cl" || rows[0]["name"] != "CL" {
		t.Fatalf("RegistryList: %+v", rows)
	}
	cmds := mgr.CommandList()
	if len(cmds) != 1 || cmds[0]["pluginId"] != "oct.fixture-cl" || cmds[0]["name"] != "/echo" {
		t.Fatalf("CommandList: %+v", cmds)
	}
	// contracts 聚合。
	co, e := mgr.PluginContracts("oct.fixture-cl")
	if e != nil {
		t.Fatalf("PluginContracts: %v", e)
	}
	sch, ok := co["settingsSchema"].(map[string]json.RawMessage)
	if !ok || sch["threshold"] == nil {
		t.Fatalf("settingsSchema 聚合失败: %+v", co)
	}
	hk, _ := co["hotkeys"].([]HotkeyDecl)
	if len(hk) != 1 || hk[0].Combo != "Alt+X" {
		t.Fatalf("hotkeys 聚合失败: %+v", hk)
	}
	// details。
	dt, e := mgr.PluginDetails("oct.fixture-cl")
	if e != nil || dt["id"] != "oct.fixture-cl" {
		t.Fatalf("PluginDetails: %v %v", dt, e)
	}
}

func TestUISettingsPersist(t *testing.T) {
	mgr, root := newHostPanelsFixture(t)
	got, e := mgr.UIGetSettings()
	if e != nil {
		t.Fatalf("UIGetSettings: %v", e)
	}
	if _, ok := got["sidebarOrder"]; !ok {
		t.Fatalf("缺省形态: %+v", got)
	}
	if e := mgr.UISetSettings([]string{"oct.a", "oct.b"}, "oct.a"); e != nil {
		t.Fatalf("UISetSettings: %v", e)
	}
	if _, err := os.Stat(filepath.Join(root, "config", "user-settings.json")); err != nil {
		t.Fatalf("user-settings.json 未落盘: %v", err)
	}
	got, e = mgr.UIGetSettings()
	if e != nil {
		t.Fatalf("回读: %v", e)
	}
	order, _ := got["sidebarOrder"].([]any)
	if len(order) != 2 || got["defaultPlugin"] != "oct.a" {
		t.Fatalf("回读不一致: %+v", got)
	}
}

// TestRemovedSuppressesSourceRescan：卸载后「重启」RegisterAll 不复活
// （removed 压制源码态），重装后复活且 state=installed（M4 G 段裁决 #2）。
func TestRemovedSuppressesSourceRescan(t *testing.T) {
	mgr, root := newHostPanelsFixture(t)
	// 源码态插件（仓库目录 plugins/<id>/）+ 覆盖安装。
	srcDir := filepath.Join(root, "plugins", "oct.fixture-r")
	_, sum := writeFixturePlugin(t, srcDir, "oct.fixture-r", "R")
	if err := mgr.RegisterAll(); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}
	if _, ok := mgr.plugins["oct.fixture-r"]; !ok {
		t.Fatal("源码态未登记")
	}
	// 覆盖安装（installed 态）。
	if _, e := mgr.ImportPlugin(srcDir, sum, ""); e != nil {
		t.Fatalf("ImportPlugin: %v", e)
	}
	if rec := mgr.reg.Snapshot().Plugins["oct.fixture-r"]; rec.State != "installed" {
		t.Fatalf("重装后 state 应 installed: %+v", rec)
	}
	// 卸载（删除安装目录 + registry 置 removed；源码目录仍在）。
	if _, e := mgr.RemovePlugin("oct.fixture-r", false); e != nil {
		t.Fatalf("RemovePlugin: %v", e)
	}
	// 「重启」：同 root 新 Manager RegisterAll——removed 压制，源码态不复活。
	mgr2 := newHostPanelsManager(t, root)
	if err := mgr2.RegisterAll(); err != nil {
		t.Fatalf("重启 RegisterAll: %v", err)
	}
	if _, ok := mgr2.plugins["oct.fixture-r"]; ok {
		t.Fatal("removed 插件不应复活（源码态压制）")
	}
	// 重装复位：import 后再重启，复活且 state=installed。
	if _, e := mgr2.ImportPlugin(srcDir, sum, ""); e != nil {
		t.Fatalf("重装: %v", e)
	}
	t.Logf("DEBUG installedDir=%s", filepath.Join(root, "state", "plugins-installed"))
	mgr3 := newHostPanelsManager(t, root)
	if err := mgr3.RegisterAll(); err != nil {
		t.Fatalf("重装后重启 RegisterAll: %v", err)
	}
	if _, ok := mgr3.plugins["oct.fixture-r"]; !ok {
		t.Fatal("重装后应复活（installed 态）")
	}
	if rec := mgr3.reg.Snapshot().Plugins["oct.fixture-r"]; rec.State != "installed" {
		t.Fatalf("重启后 state 应 installed: %+v", rec)
	}
}

// TestImportRejectsInvalidID：非法 id 形态拒绝（§7.2 pattern，M4 G 段裁决 #1）。
func TestImportRejectsInvalidID(t *testing.T) {
	mgr, _ := newHostPanelsFixture(t)
	bad := filepath.Join(t.TempDir(), "src-badid")
	_ = os.MkdirAll(bad, 0o755)
	mf := strings.Replace(fixtureManifest("oct.fixture-x", "X"), `"id": "oct.fixture-x"`, `"id": "../escape"`, 1)
	_ = os.WriteFile(filepath.Join(bad, "manifest.json"), []byte(mf), 0o644)
	_ = os.WriteFile(filepath.Join(bad, "fixture.exe"), []byte("stub"), 0o755)
	sum := sha256.Sum256([]byte(mf))
	_, e := mgr.ImportPlugin(bad, hex.EncodeToString(sum[:]), "")
	if e == nil || e.Code != protocol.CodeEInvalidParams {
		t.Fatalf("非法 id 应 E_INVALID_PARAMS: %v", e)
	}
}
