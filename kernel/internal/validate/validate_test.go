package validate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// baseManifest 是合法 manifest 基线（§7.2 必填字段子集）。
func baseManifest() map[string]any {
	return map[string]any{
		"schemaVersion":  2,
		"id":             "oct.test-hello",
		"name":           "Hello",
		"version":        "0.1.0",
		"minHostVersion": "2.0.0",
		"kind":           "app",
		"type":           "go",
		"entry":          "main.go",
	}
}

// writeManifest 在临时目录写 manifest 并返回目录（entry 文件一并创建）。
func writeManifest(t *testing.T, m map[string]any) string {
	t.Helper()
	dir := t.TempDir()
	if entry, ok := m["entry"].(string); ok {
		if err := os.WriteFile(filepath.Join(dir, entry), []byte("// entry"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestValidManifestLoad(t *testing.T) {
	dir := writeManifest(t, baseManifest())
	res := ValidateDir(dir, ModeLoad)
	if res.HasError() {
		t.Fatalf("合法 manifest 被拒: %+v", res.Errors())
	}
}

func TestValidManifestRelease(t *testing.T) {
	m := baseManifest()
	// 附加 nativeLibs 带 sha256（发布期规则⑨）。
	m["nativeLibs"] = []map[string]any{{
		"path": "env:ORT_PATH", "sha256": "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789", "optional": true, "note": "",
	}}
	dir := writeManifest(t, m)
	res := ValidateDir(dir, ModeRelease)
	if res.HasError() {
		t.Fatalf("合法 manifest（发布期）被拒: %+v", res.Errors())
	}
}

func TestInvalidPermission(t *testing.T) {
	m := baseManifest()
	m["permissions"] = []string{"state"} // 非法权限位（§7.4/§13.2 八位白名单）
	dir := writeManifest(t, m)
	res := ValidateDir(dir, ModeLoad)
	if !res.HasError() {
		t.Fatal("非法权限位应被 schema enum 拒绝")
	}
}

func TestUnknownFieldRejected(t *testing.T) {
	m := baseManifest()
	m["unknownExtraField"] = "x" // DisallowUnknownFields 等价（additionalProperties:false）
	dir := writeManifest(t, m)
	res := ValidateDir(dir, ModeLoad)
	if !res.HasError() {
		t.Fatal("未知字段应被拒绝（§7.4 DisallowUnknownFields）")
	}
}

func TestEntryMissing(t *testing.T) {
	m := baseManifest()
	m["entry"] = "src/main.exe" // 文件不存在
	dir := t.TempDir()
	raw, _ := json.Marshal(m)
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	res := ValidateDir(dir, ModeLoad)
	if !res.HasError() {
		t.Fatal("entry 不存在应报错")
	}
}

func TestProfileEntryMissing(t *testing.T) {
	m := baseManifest()
	m["profiles"] = map[string]any{
		"default": map[string]any{"entry": "missing.py", "args": map[string]any{}},
	}
	dir := writeManifest(t, m)
	res := ValidateDir(dir, ModeLoad)
	if !res.HasError() {
		t.Fatal("profiles.entry 不存在应报错")
	}
}

func TestHeartbeatConstraint(t *testing.T) {
	m := baseManifest()
	m["heartbeat"] = map[string]any{"interval_ms": 15000, "timeout_ms": 5000} // timeout < interval
	dir := writeManifest(t, m)
	res := ValidateDir(dir, ModeLoad)
	if !res.HasError() {
		t.Fatal("heartbeat timeout < interval 应报错（§7.3）")
	}
}

func TestFunctionsDuplicate(t *testing.T) {
	m := baseManifest()
	m["functions"] = []map[string]any{
		{"name": "oct.test-hello.echo", "method": "echo", "desc": "a"},
		{"name": "oct.test-hello.echo", "method": "echo2", "desc": "b"},
	}
	dir := writeManifest(t, m)
	res := ValidateDir(dir, ModeLoad)
	if !res.HasError() {
		t.Fatal("functions name 重名应报错")
	}
}

func TestHotkeyComboDuplicateInManifest(t *testing.T) {
	m := baseManifest()
	m["hotkeys"] = []map[string]any{
		{"id": "hk1", "combo": "Alt+M"},
		{"id": "hk2", "combo": "Alt+M"},
	}
	dir := writeManifest(t, m)
	res := ValidateDir(dir, ModeLoad)
	if !res.HasError() {
		t.Fatal("manifest 内 hotkey combo 重复应报错")
	}
}

func TestSpawnMustDeclareExternalDependency(t *testing.T) {
	m := baseManifest()
	m["spawn"] = []string{"pandoc"}
	dir := writeManifest(t, m)
	res := ValidateDir(dir, ModeLoad)
	if !res.HasError() {
		t.Fatal("spawn 未在 externalDependencies 声明应报错")
	}
	// 一致时通过。
	m["externalDependencies"] = []map[string]any{
		{"id": "pandoc", "kind": "tool", "optional": false, "locate": "env"},
	}
	dir2 := writeManifest(t, m)
	if res2 := ValidateDir(dir2, ModeLoad); res2.HasError() {
		t.Fatalf("spawn 与 externalDependencies 一致应通过: %+v", res2.Errors())
	}
}

func TestReleaseAbsolutePath(t *testing.T) {
	m := baseManifest()
	m["providesModels"] = []map[string]any{{
		"id": "qwen", "capability": "translate", "backend": "ollama",
		"path": "C:\\models\\qwen", // 绝对路径（§7.4 发布期拒绝）
	}}
	dir := writeManifest(t, m)
	res := ValidateDir(dir, ModeRelease)
	if !res.HasError() {
		t.Fatal("providesModels.path 绝对路径应被拒绝")
	}
	// ModeLoad 不检查绝对路径（发布期规则）。
	if resLoad := ValidateDir(dir, ModeLoad); resLoad.HasError() {
		// 注意：schema 对 path 无格式限制，加载期应通过。
		t.Fatalf("加载期不应执行发布期规则: %+v", resLoad.Errors())
	}
}

// TestModelPathClassifyRelease 归属语义（§9.7 + 裁决方案 B）正反例：
// 默认相对 / ./ 插件内相对合法；越界拒绝；判定单一来源 = models.ClassifyModelPath。
func TestModelPathClassifyRelease(t *testing.T) {
	model := func(path string) map[string]any {
		return map[string]any{"id": "qwen", "capability": "translate", "backend": "ollama", "path": path}
	}
	ok := []string{
		"qwen2.5-7b/q4_K_M/", // 默认相对 models-root
		"./models/det.onnx",  // ./ 插件内相对（拍板补充 ① 正例）
		`.\models\det.onnx`,  // .\ 等价
		"a/../b",             // 段内往返归一化仍在根内
		"env:ORT_PATH",       // env: 放行（语义挂后续里程碑待议）
	}
	for _, p := range ok {
		m := baseManifest()
		m["providesModels"] = []map[string]any{model(p)}
		if res := ValidateDir(writeManifest(t, m), ModeRelease); res.HasError() {
			t.Fatalf("合法归属 %q 被拒: %+v", p, res.Errors())
		}
	}
	bad := []string{
		"../models/x",  // 越出 models-root
		"./../models/x", // 越出插件目录
		"a/../../x",    // 深层越界
		"C:/w/x",       // 盘符
		"/w/x",         // 根
		`\\srv\share`,  // UNC
	}
	for _, p := range bad {
		m := baseManifest()
		m["providesModels"] = []map[string]any{model(p)}
		if res := ValidateDir(writeManifest(t, m), ModeRelease); !res.HasError() {
			t.Fatalf("非法归属 %q 未被拒绝", p)
		}
	}
}

func TestNativeLibsSha256Required(t *testing.T) {
	m := baseManifest()
	m["nativeLibs"] = []map[string]any{{"path": "env:ORT_PATH"}}
	dir := writeManifest(t, m)
	if res := ValidateDir(dir, ModeRelease); !res.HasError() {
		t.Fatal("nativeLibs 缺 sha256 应报错")
	}
	// skip 例外：optional + skip + note。
	m["nativeLibs"] = []map[string]any{
		{"path": "env:ORT_PATH", "sha256": "skip", "optional": true, "note": "运行时探测"},
	}
	dir2 := writeManifest(t, m)
	if res := ValidateDir(dir2, ModeRelease); res.HasError() {
		t.Fatalf("skip 例外应通过: %+v", res.Errors())
	}
}

func TestCredentialHeuristicWarning(t *testing.T) {
	m := baseManifest()
	// 在 desc 类文本字段塞长 base64 串（凭据启发式，§7.4 告警级）。
	m["name"] = "Hello " + strings.Repeat("A", 60)
	dir := writeManifest(t, m)
	res := ValidateDir(dir, ModeRelease)
	if res.HasError() {
		t.Fatalf("凭据启发式不应阻断: %+v", res.Errors())
	}
	if len(res.Warnings()) == 0 {
		t.Fatal("长 base64 串应产生告警")
	}
}

func TestBusyStaticHintWarning(t *testing.T) {
	m := baseManifest()
	m["limits"] = map[string]any{"request_timeout_ms": 30000}
	m["hotkeys"] = []map[string]any{
		{"id": "hk1", "combo": "Alt+M", "timeoutMs": 20000}, // > 15000 阈值
	}
	dir := writeManifest(t, m)
	res := ValidateDir(dir, ModeRelease)
	if len(res.Warnings()) == 0 {
		t.Fatal("长任务特征应产生 busy 静态提示（§7.4）")
	}
	if res.HasError() {
		t.Fatalf("busy 提示不应阻断: %+v", res.Errors())
	}
}

func TestBatchCrossPluginDuplicates(t *testing.T) {
	m1 := baseManifest()
	m1["id"] = "oct.dup"
	m1["hotkeys"] = []map[string]any{{"id": "hk1", "combo": "Alt+D"}}
	dir1 := writeManifest(t, m1)
	m2 := baseManifest()
	m2["id"] = "oct.dup"                                              // id 冲突
	m2["hotkeys"] = []map[string]any{{"id": "hk2", "combo": "Alt+D"}} // combo 冲突
	dir2 := writeManifest(t, m2)
	res := ValidateBatch([]string{dir1, dir2}, ModeLoad)
	if !res[dir2].HasError() {
		t.Fatalf("跨插件 id/combo 冲突应计入后者: %+v", res[dir2].Issues)
	}
	if res[dir1].HasError() {
		t.Fatalf("冲突不应计入先注册方: %+v", res[dir1].Errors())
	}
}
