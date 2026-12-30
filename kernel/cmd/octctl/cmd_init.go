// cmd_init.go：octctl init —— 生成 SuperWare 2.0 插件脚手架（§18 M5 行
// 「octctl（init/validate/dev/pack/graph/migrate）」的 init 子命令）。
//
// 用法：
//
//	octctl init <id> [--dir <目录>] [--kind app|tool] [--type node|python]
//	                [--name <展示名>] [--force] [--json]
//
// 产出：manifest.json + 入口（main.js/main.py）+ 官方 SDK 副本 + ui/index.html
// （kind=app）+ README.md + test/harness/<id>_cases_test.go.tmpl（最小 harness
// 用例模板）。骨架生成即可通过 `octctl validate --release` 并能在 harness 中
// 经 octd 握手与 plugin.call 调用（自举用例见 test/harness/init_cases_test.go）。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"superware/sdk"
)

var initIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

func runInit(args []string) int {
	ifs := flag.NewFlagSet("octctl init", flag.ContinueOnError)
	ifs.SetOutput(os.Stderr)
	outDir := ifs.String("dir", "", "输出目录（缺省 ./<id>）")
	kind := ifs.String("kind", "app", "插件形态：app | tool")
	typ := ifs.String("type", "node", "入口语言：node | python")
	displayName := ifs.String("name", "", "展示名（缺省同 id）")
	force := ifs.Bool("force", false, "覆盖已存在的非空目录")
	asJSON := ifs.Bool("json", false, "机器可读输出")
	ifs.Usage = func() {
		w := ifs.Output()
		fmt.Fprintln(w, "用法: octctl init <id> [--dir <目录>] [--kind app|tool] [--type node|python] [--name <展示名>] [--force] [--json]")
		fmt.Fprintln(w)
		ifs.PrintDefaults()
	}
	valueFlags := map[string]bool{"--dir": true, "-dir": true, "--kind": true, "-kind": true, "--type": true, "-type": true, "--name": true, "-name": true}
	args = reorderKnown(args, valueFlags)
	if code, ok := parseFlagSet(ifs, args); !ok {
		return code
	}
	if ifs.NArg() != 1 {
		ifs.Usage()
		return 2
	}
	id := ifs.Arg(0)
	if !initIDRe.MatchString(id) {
		fmt.Fprintf(os.Stderr, "octctl init: 非法插件 id %q（§7.2 需匹配 ^[a-z0-9][a-z0-9._-]*$）\n", id)
		return 2
	}
	if *kind != "app" && *kind != "tool" {
		fmt.Fprintf(os.Stderr, "octctl init: --kind 仅支持 app | tool（got %q）\n", *kind)
		return 2
	}
	if *typ != "node" && *typ != "python" {
		fmt.Fprintf(os.Stderr, "octctl init: --type 仅支持 node | python（got %q；go 形态需预编译入口，参考 examples/hello-go，§7.1）\n", *typ)
		return 2
	}
	name := *displayName
	if name == "" {
		name = id
	}
	dir := *outDir
	if dir == "" {
		dir = id
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "octctl init: 解析输出目录失败: %v\n", err)
		return 1
	}
	if entries, err := os.ReadDir(absDir); err == nil && len(entries) > 0 {
		if !*force {
			fmt.Fprintf(os.Stderr, "octctl init: 目录已存在且非空: %s（--force 覆盖）\n", absDir)
			return 1
		}
		if err := removeAllRetry(absDir, 2*time.Second); err != nil {
			fmt.Fprintf(os.Stderr, "octctl init: 清理旧目录失败: %v\n", err)
			return 1
		}
	}
	sdkSrc, err := locateSDK(*typ)
	if err != nil {
		fmt.Fprintln(os.Stderr, "octctl init:", err)
		return 1
	}
	if err := os.MkdirAll(absDir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "octctl init: 创建目录失败: %v\n", err)
		return 1
	}

	// 1) manifest.json（§7.2 manifest v2 最小合法集）。
	entry := "main.js"
	if *typ == "python" {
		entry = "main.py"
	}
	mf := map[string]any{
		"schemaVersion":  2,
		"id":             id,
		"name":           name,
		"version":        "0.1.0",
		"minHostVersion": "2.0.0",
		"kind":           *kind,
		"type":           *typ,
		"entry":          entry,
		"maintainer":     map[string]any{"name": "SuperWare"},
		"tags":           []string{"scaffold"},
		"permissions":    []string{},
		"functions": []map[string]any{
			{"name": id + ".hello", "method": "hello", "desc": "脚手架示例方法（返回 {ok:true, id}）"},
		},
		"load_mode": "lazy",
		"limits":    map[string]any{"request_timeout_ms": 5000},
		"recycle":   map[string]any{"idle_recycle": false},
	}
	if *kind == "app" {
		mf["ui"] = map[string]any{"type": "web", "entry": "ui/index.html"}
	}
	mfRaw, err := json.MarshalIndent(mf, "", "  ")
	if err != nil {
		fmt.Fprintf(os.Stderr, "octctl init: 序列化 manifest 失败: %v\n", err)
		return 1
	}
	mfRaw = append(mfRaw, '\n')
	if err := writeFileMkdir(filepath.Join(absDir, "manifest.json"), mfRaw, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "octctl init:", err)
		return 1
	}
	files := []string{"manifest.json", entry}

	// 2) 入口源码（官方 SDK，§11；零协议帧）。
	var entrySrc string
	if *typ == "node" {
		entrySrc = strings.NewReplacer("{{ID}}", id).Replace(initNodeMain)
	} else {
		entrySrc = strings.NewReplacer("{{ID}}", id).Replace(initPyMain)
	}
	if err := writeFileMkdir(filepath.Join(absDir, entry), []byte(entrySrc), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "octctl init:", err)
		return 1
	}

	// 3) 官方 SDK 副本（随插件装配：node → oct-sdk/，python → oct_sdk/）。
	// 仓库内读磁盘；仓库外回退 go:embed 内嵌 SDK（M6 C5 / PROBLEMS 227）。
	sdkDst := filepath.Join(absDir, sdkSrc.base)
	if err := writeSDK(sdkSrc, sdkDst); err != nil {
		fmt.Fprintf(os.Stderr, "octctl init: 复制 SDK 失败: %v\n", err)
		return 1
	}
	files = append(files, sdkSrc.base+"/")

	// 4) UI 骨架（kind=app）。
	if *kind == "app" {
		uiSrc := strings.NewReplacer("{{ID}}", id, "{{NAME}}", name).Replace(initUIHTML)
		if err := writeFileMkdir(filepath.Join(absDir, "ui", "index.html"), []byte(uiSrc), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "octctl init:", err)
			return 1
		}
		files = append(files, "ui/index.html")
	}

	// 5) 最小 harness 用例模板（.go.tmpl 避免被 go test ./... 编译；复制到
	// 仓库 test/harness/ 后改名 .go 即可运行）。
	fn := goIdent(id)
	tmpl := strings.NewReplacer("{{ID}}", id, "{{FUNC}}", fn).Replace(initHarnessCase)
	tmplPath := filepath.Join("test", "harness", id+"_cases_test.go.tmpl")
	if err := writeFileMkdir(filepath.Join(absDir, tmplPath), []byte(tmpl), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "octctl init:", err)
		return 1
	}
	files = append(files, filepath.ToSlash(tmplPath))

	// 6) README。
	readme := strings.NewReplacer("{{ID}}", id, "{{NAME}}", name, "{{KIND}}", *kind, "{{TYPE}}", *typ, "{{TMPL}}", filepath.ToSlash(tmplPath)).Replace(initReadme)
	if err := writeFileMkdir(filepath.Join(absDir, "README.md"), []byte(readme), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "octctl init:", err)
		return 1
	}
	files = append(files, "README.md")

	if *asJSON {
		b, _ := json.MarshalIndent(map[string]any{
			"dir": absDir, "id": id, "kind": *kind, "type": *typ, "files": files,
		}, "", "  ")
		fmt.Println(string(b))
		return 0
	}
	fmt.Printf("PASS 已生成插件脚手架 %s\n", absDir)
	fmt.Printf("  id=%s kind=%s type=%s entry=%s\n", id, *kind, *typ, entry)
	for _, f := range files {
		fmt.Printf("  + %s\n", f)
	}
	fmt.Printf("下一步:\n  octctl validate %s --release\n  octctl dev %s\n  octctl pack %s -o %s-0.1.0.octx\n", absDir, absDir, absDir, id)
	return 0
}

// sdkSource：SDK 来源（dir 非空 = 磁盘目录；否则用嵌入 FS 的 sub 子路径）。
type sdkSource struct {
	dir  string
	sub  string // 嵌入路径（slash：node/oct-sdk | python/oct_sdk）
	base string // 目标目录名（oct-sdk | oct_sdk）
}

// locateSDK 定位官方 SDK（node: sdk/node/oct-sdk；python: sdk/python/oct_sdk）。
// 优先 OCT_SDK_DIR，其次仓库根磁盘目录；仓库外（或磁盘缺 SDK）回退 go:embed
// 内嵌 SDK（M6 C5：仓库外可 init）。OCT_SDK_DIR 显式设置但无效时仍报错。
func locateSDK(lang string) (sdkSource, error) {
	var rel string // slash 形式
	switch lang {
	case "node":
		rel = "node/oct-sdk"
	case "python":
		rel = "python/oct_sdk"
	default:
		return sdkSource{}, fmt.Errorf("不支持的脚手架类型 %q", lang)
	}
	base := path.Base(rel)
	if envBase := os.Getenv("OCT_SDK_DIR"); envBase != "" {
		abs, _ := filepath.Abs(envBase)
		for _, cand := range []string{abs, filepath.Join(abs, "sdk", filepath.FromSlash(rel)), filepath.Join(abs, base)} {
			if st, err := os.Stat(cand); err == nil && st.IsDir() {
				return sdkSource{dir: cand, base: filepath.Base(cand)}, nil
			}
		}
		return sdkSource{}, fmt.Errorf("OCT_SDK_DIR=%s 下未找到 %s", envBase, rel)
	}
	if root := findRepoRoot(); root != "" {
		p := filepath.Join(root, "sdk", filepath.FromSlash(rel))
		if st, err := os.Stat(p); err == nil && st.IsDir() {
			return sdkSource{dir: p, base: base}, nil
		}
	}
	if _, err := fs.Stat(sdk.Embedded, rel); err == nil {
		return sdkSource{sub: rel, base: base}, nil
	}
	return sdkSource{}, fmt.Errorf("未找到 SDK（磁盘与 go:embed 均不可用: %s）", rel)
}

// writeSDK：磁盘来源复制目录；嵌入来源逐文件写出（跳过 __pycache__/.pyc）。
func writeSDK(src sdkSource, dst string) error {
	if src.dir != "" {
		return copyDirTree(src.dir, dst, map[string]bool{"__pycache__": true}, map[string]bool{".pyc": true})
	}
	return fs.WalkDir(sdk.Embedded, src.sub, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(p, src.sub), "/")
		if rel == "" || rel == "." {
			return os.MkdirAll(dst, 0o755)
		}
		target := filepath.Join(dst, filepath.FromSlash(rel))
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if strings.HasSuffix(rel, ".pyc") || strings.Contains(rel, "__pycache__") {
			return nil
		}
		raw, err := sdk.Embedded.ReadFile(p)
		if err != nil {
			return err
		}
		return writeFileMkdir(target, raw, 0o644)
	})
}

// goIdent 把插件 id 转成合法 Go 标识符片段（Test<Ident>Smoke 用）。
func goIdent(id string) string {
	var b strings.Builder
	upper := true
	for _, r := range id {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if upper {
				b.WriteRune(unicode.ToUpper(r))
				upper = false
			} else {
				b.WriteRune(r)
			}
			continue
		}
		upper = true
	}
	if b.Len() == 0 {
		return "Plugin"
	}
	return b.String()
}

const initNodeMain = `"use strict";
// {{ID}}：由 ` + "`octctl init`" + ` 生成的 SuperWare 插件骨架（§7.1 node 形态）。
// 协议帧由官方 SDK 承担（§11.3），业务侧只注册 handler。
const oct = require("./oct-sdk");

oct.register("hello", () => ({ ok: true, id: "{{ID}}" }));

oct.run({}, () => {});
`

const initPyMain = `"""{{ID}}：由 octctl init 生成的 SuperWare 插件骨架（§7.1 python 形态）。

协议帧由官方 SDK 承担（§11.2），业务侧只注册 handler。
"""
from oct_sdk import register, run


@register("hello")
def hello(params, channel):
    return {"ok": True, "id": "{{ID}}"}


run()
`

const initUIHTML = `<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8">
  <title>{{NAME}}</title>
</head>
<body>
  <h1>{{NAME}}</h1>
  <p>插件 id：{{ID}}（由 octctl init 生成的界面骨架，§12.3 iframe）。</p>
</body>
</html>
`

const initHarnessCase = `// {{ID}}_cases_test.go.tmpl：由 ` + "`octctl init`" + ` 生成的最小 harness 用例模板。
//
// 用法：把插件目录复制到仓库 plugins/{{ID}}/，本文件复制为
// test/harness/{{ID}}_cases_test.go 后执行：
//
//	go test ./test/harness -run Test{{FUNC}}Smoke -count=1
package harness

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

func Test{{FUNC}}Smoke(t *testing.T) {
	root := t.TempDir()
	copyDir(filepath.Join(repoRoot, "plugins", "{{ID}}"), filepath.Join(root, "plugins", "{{ID}}"))
	inst := startOctd(t, root, "normal")
	hc := inst.client

	resp, err := hc.call(1, "plugin.list", map[string]any{}, 10*time.Second)
	if err != nil {
		t.Fatalf("plugin.list: %v", err)
	}
	var list []map[string]any
	_ = json.Unmarshal(resp.Result, &list)
	found := false
	for _, p := range list {
		if p["id"] == "{{ID}}" {
			found = true
		}
	}
	if !found {
		t.Fatalf("plugin.list 未见 {{ID}}: %s", resp.Result)
	}

	cr, err := hc.call(2, "plugin.call", map[string]any{
		"pluginId": "{{ID}}", "method": "hello", "params": map[string]any{},
	}, 20*time.Second)
	if err != nil {
		t.Fatalf("plugin.call hello: %v", err)
	}
	if cr.Error != nil {
		t.Fatalf("plugin.call hello 返回错误: %+v", cr.Error)
	}
	var out struct {
		OK bool   ` + "`json:\"ok\"`" + `
		ID string ` + "`json:\"id\"`" + `
	}
	_ = json.Unmarshal(cr.Result, &out)
	if !out.OK || out.ID != "{{ID}}" {
		t.Fatalf("hello 返回 = %s", cr.Result)
	}
}
`

const initReadme = `# {{NAME}}

由 ` + "`octctl init`" + ` 生成的 SuperWare 2.0 插件骨架（kind={{KIND}}, type={{TYPE}}）。

## 文件

- manifest.json：manifest v2（§7.2），可直接通过 octctl validate --release
- 入口：node → main.js（官方 SDK 随插件 oct-sdk/）；python → main.py（oct_sdk/）
- ui/index.html：界面骨架（kind=app，§12.3）
- {{TMPL}}：最小 harness 用例模板（复制到仓库 test/harness/ 并改名 .go）

## 常用命令

- octctl validate . --release
- octctl dev .
- octctl pack . -o {{ID}}-0.1.0.octx
`
