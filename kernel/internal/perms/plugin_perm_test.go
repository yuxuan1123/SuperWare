package perms

// 插件权限面「如实声明」静态检查（PLAN-M5 段 D 判据 3）：
// 扫描 plugins/*/manifest.json 的 permissions 声明，与插件源码里的 gate.*
// 实际调用比对，禁止两类偏差：
//   - 用了没声明：源码调用了 gate.<方法>，manifest 未声明对应权限位；
//   - 声明了不用：manifest 声明了权限位，源码无对应 gate 调用（legacy 白名单除外）。
//
// 检测范围：插件目录下 .go/.js/.py 源码（跳过 _test.go、ui/、SDK 副本目录）。
// Go 源码经 go/parser AST 识别 `x := ch.Gate()` 变量与 `ch.Gate().Xxx()` 直调；
// JS/Python 源码按 gate.<方法>( 文本形态识别；`gate.*` 字面量在 Go 字符串里同样计入。
//
// legacyAllow：M4 已验收插件的既有声明债（本轮不扩面修改，登记于 docs/PROBLEMS.md）；
// 段 D 六个新插件不得出现在此表。

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// legacyAllow 既有插件「声明了不用」白名单（插件 → 权限位 → 说明）。
var legacyAllow = map[string]map[string]string{
	"translate":     {"file_read": "M4 F 段遗留（设置读写走插件自管目录 os.ReadFile）", "file_write": "同左", "mic": "STT 预留声明，M5 段 E 接线"},
	"rapidocr-onnx": {"file_write": "M4 D 段遗留（产物经返回值回传，未落盘）"},
	"hy-mt-server":  {"local_model": "M4 B 段声明（模型由内核 ensurer 交付，未走 gate.model_*）"},
}

var gateLitRe = regexp.MustCompile(`gate\.([A-Za-z_]+)`)
var jsPyGateRe = regexp.MustCompile(`gate\.([A-Za-z_]+)\s*\(`)

// gateMethodPerm 把 gate 方法名（Go 包装 / JS / Python / 协议字面量）映射到权限位。
func gateMethodPerm(name string) (string, bool) {
	n := strings.ToLower(name)
	switch n {
	case "readfile", "readfilebytes", "fileexists", "read_file", "read_file_bytes", "file_exists",
		"file_read", "file_read_bytes":
		return PermFileRead, true
	case "writefile", "writefilebytes", "write_file", "write_file_bytes", "file_write":
		return PermFileWrite, true
	case "exec", "execute_command":
		return PermExecuteCommand, true
	case "spawn", "spawn_process":
		return PermSpawnProcess, true
	case "netrequest", "net_request":
		return PermNetwork, true
	case "modelensure", "modelacquire", "modelrelease", "modellist",
		"model_ensure", "model_acquire", "model_release", "model_list":
		return PermLocalModel, true
	case "capturescreen", "capture_screen":
		return PermScreen, true
	case "captureaudio", "capture_audio":
		return PermMic, true
	}
	if strings.HasPrefix(n, "model_") || strings.HasPrefix(n, "model") {
		return PermLocalModel, true
	}
	return "", false
}

// TestPluginPermsHonest 插件声明-使用一致性静态检查。
func TestPluginPermsHonest(t *testing.T) {
	pluginsRoot := filepath.Clean(filepath.Join("..", "..", "..", "plugins"))
	entries, err := os.ReadDir(pluginsRoot)
	if err != nil {
		t.Fatalf("读 plugins/ 失败: %v", err)
	}
	for _, e := range entries {
		if !e.IsDir() || e.Name() == "oct.hello-go" { // oct.hello-go 为本地白名单目录（不入库）
			continue
		}
		id := e.Name()
		dir := filepath.Join(pluginsRoot, id)
		mfPath := filepath.Join(dir, "manifest.json")
		raw, err := os.ReadFile(mfPath)
		if err != nil {
			continue
		}
		var mf struct {
			Permissions []string `json:"permissions"`
		}
		if err := json.Unmarshal(raw, &mf); err != nil {
			t.Errorf("%s: manifest 解析失败: %v", id, err)
			continue
		}
		decl := map[string]bool{}
		for _, p := range mf.Permissions {
			decl[p] = true
		}
		used := scanPluginUsedPerms(t, dir)
		var missing, unused []string
		for p := range used {
			if !decl[p] {
				missing = append(missing, p)
			}
		}
		for p := range decl {
			if !used[p] {
				if _, ok := legacyAllow[id][p]; ok {
					continue
				}
				unused = append(unused, p)
			}
		}
		sort.Strings(missing)
		sort.Strings(unused)
		if len(missing) > 0 {
			t.Errorf("%s: 用了没声明: %v（manifest permissions 缺）", id, missing)
		}
		if len(unused) > 0 {
			t.Errorf("%s: 声明了不用: %v（删声明或补 gate 调用；legacy 才可入白名单）", id, unused)
		}
	}
}

// scanPluginUsedPerms 扫描插件源码收集 gate 调用对应的权限位集合。
func scanPluginUsedPerms(t *testing.T, dir string) map[string]bool {
	t.Helper()
	used := map[string]bool{}
	skipDirs := map[string]bool{"ui": true, "node_modules": true, "oct-sdk": true, "oct_sdk": true, "testdata": true, "data": true}
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			if path != dir && skipDirs[info.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		name := info.Name()
		ext := strings.ToLower(filepath.Ext(name))
		switch ext {
		case ".go":
			if strings.HasSuffix(name, "_test.go") {
				return nil
			}
			scanGoGateUsage(t, path, used)
		case ".js", ".py", ".ts":
			scanTextGateUsage(path, used)
		}
		return nil
	})
	if err != nil {
		t.Errorf("扫描 %s 失败: %v", dir, err)
	}
	return used
}

// scanGoGateUsage 用 AST 识别 Go 源码的 gate 调用（直调 ch.Gate().Xxx 与
// g := ch.Gate() 变量调用），以及字符串字面量里的 gate.* 方法名。
func scanGoGateUsage(t *testing.T, path string, used map[string]bool) {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		t.Errorf("%s 解析失败: %v", path, err)
		return
	}
	gateVars := map[string]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		if as, ok := n.(*ast.AssignStmt); ok {
			for i, rhs := range as.Rhs {
				if isGateCall(rhs) && i < len(as.Lhs) {
					if id, ok := as.Lhs[i].(*ast.Ident); ok {
						gateVars[id.Name] = true
					}
				}
			}
			return true
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
			recv := sel.X
			direct := isGateCall(recv)
			isVar := false
			if id, ok := recv.(*ast.Ident); ok && gateVars[id.Name] {
				isVar = true
			}
			if direct || isVar {
				if p, ok := gateMethodPerm(sel.Sel.Name); ok {
					used[p] = true
				}
			}
		}
		return true
	})
	// 字符串字面量：CallKernel("gate.xxx") 等协议方法名直接调用。
	ast.Inspect(f, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		s, err := strconv.Unquote(lit.Value)
		if err != nil {
			return true
		}
		for _, m := range gateLitRe.FindAllStringSubmatch(s, -1) {
			if p, ok := gateMethodPerm(m[1]); ok {
				used[p] = true
			}
		}
		return true
	})
}

func isGateCall(e ast.Expr) bool {
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "Gate"
}

// scanTextGateUsage 识别 JS/Python 源码里的 gate.<method>( 调用（忽略整行注释）。
func scanTextGateUsage(path string, used map[string]bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	for _, ln := range strings.Split(string(b), "\n") {
		tr := strings.TrimSpace(ln)
		if strings.HasPrefix(tr, "//") || strings.HasPrefix(tr, "#") || strings.HasPrefix(tr, "*") {
			continue
		}
		for _, m := range jsPyGateRe.FindAllStringSubmatch(ln, -1) {
			if p, ok := gateMethodPerm(m[1]); ok {
				used[p] = true
			}
		}
	}
}
