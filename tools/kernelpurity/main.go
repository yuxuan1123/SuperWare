// Command kernelpurity：内核纯净度静态检查（PROBLEMS 211 / PLAN-M5 段 0）。
//
// 背景：M4 D 方案前，进程型 backend 的身份由内核源码硬编码决定
// （`b == "hy-mt-server"` 白名单），新增同类 backend 必须改内核。D 方案把身份
// 迁到 manifest 声明（`backend.kind` + `providesModels[].backend`）后，本工具
// 用来防止这类特化回流。
//
// 两条规则（任一命中 exit 1；全过 exit 0）：
//
//	KP001 插件 id 字面量：kernel/**/*.go（非 _test.go）中的字符串字面量不得
//	      精确等于 plugins/*/manifest.json 的 id。插件身份只能来自 manifest。
//	KP002 绝对路径字面量：禁 "C:\\…" / "D:/…" / "/home/…" / "/Users/…" / UNC，
//	      权重与工具路径必须经 models-root / provider 解析（§9.7 归属语义）。
//
// 白名单：行级注释 `// purity:allow <理由>`（同行或上一行）——用于确有必要
// 的引用（例如错误信息里点名某插件的既有行为）；文件级白名单见 allowFiles，
// 逐条注明理由。**白名单必须随代码改动同步维护**，否则检查形同虚设。
//
// 用法（仓库根执行）：go run ./tools/kernelpurity [-v]
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// allowFiles 是文件级白名单（相对仓库根），逐条注明理由。
var allowFiles = map[string]string{
	// 目前为空：D 方案已把 procBackend 硬编码删除，内核无插件 id 字面量。
}

// absPathRe 命中绝对路径字面量（KP002）。
var absPathRe = regexp.MustCompile(`^([A-Za-z]:[\\/]|/home/|/Users/|\\\\[^\\])`)

type violation struct {
	File string
	Line int
	Rule string
	Msg  string
}

func (v violation) String() string {
	return fmt.Sprintf("%s:%d: %s %s", v.File, v.Line, v.Rule, v.Msg)
}

func main() {
	verbose := flag.Bool("v", false, "打印扫描统计")
	flag.Parse()

	root, err := repoRoot()
	if err != nil {
		fail("定位仓库根失败: %v", err)
	}
	ids, err := pluginIDs(root)
	if err != nil {
		fail("读取插件 id 失败: %v", err)
	}
	if *verbose {
		fmt.Printf("插件 id（%d）: %s\n", len(ids), strings.Join(sortedKeys(ids), ", "))
	}

	files, err := goFiles(filepath.Join(root, "kernel"))
	if err != nil {
		fail("遍历 kernel 源码失败: %v", err)
	}

	var vs []violation
	for _, abs := range files {
		rel, _ := filepath.Rel(root, abs)
		rel = filepath.ToSlash(rel)
		if reason, ok := allowFiles[rel]; ok {
			if *verbose {
				fmt.Printf("跳过（文件白名单: %s）: %s\n", reason, rel)
			}
			continue
		}
		got, err := checkFile(rel, abs, ids)
		if err != nil {
			fail("%s: %v", rel, err)
		}
		vs = append(vs, got...)
	}

	sort.Slice(vs, func(i, j int) bool {
		if vs[i].File != vs[j].File {
			return vs[i].File < vs[j].File
		}
		return vs[i].Line < vs[j].Line
	})
	if *verbose {
		fmt.Printf("扫描 %d 个内核源文件（不含 _test.go）\n", len(files))
	}
	if len(vs) == 0 {
		fmt.Printf("kernelpurity: PASS（%d 文件，0 违规）\n", len(files))
		return
	}
	for _, v := range vs {
		fmt.Println(v)
	}
	fmt.Printf("kernelpurity: FAIL（%d 文件，%d 违规）\n", len(files), len(vs))
	os.Exit(1)
}

// checkFile 用 AST 扫字符串字面量（跳过注释，避免把文档/注释里的插件名误判）。
func checkFile(rel, abs string, ids map[string]bool) ([]violation, error) {
	src, err := os.ReadFile(abs)
	if err != nil {
		return nil, err
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, abs, src, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(string(src), "\n")
	allowed := func(line int) bool {
		for _, l := range []int{line, line - 1} {
			if l >= 1 && l <= len(lines) && strings.Contains(lines[l-1], "purity:allow") {
				return true
			}
		}
		return false
	}

	var out []violation
	ast.Inspect(f, func(n ast.Node) bool {
		// import 路径不是插件身份字面量：跳过整个 ImportSpec（否则插件 id "sync"
	// 会与 Go 标准库 import "sync" 冲突，产生 KP001 误报）。
	if _, ok := n.(*ast.ImportSpec); ok {
		return false
	}
	lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		val, err := strconv.Unquote(lit.Value)
		if err != nil {
			return true
		}
		line := fset.Position(lit.Pos()).Line
		if ids[val] {
			if !allowed(line) {
				out = append(out, violation{rel, line, "KP001",
					fmt.Sprintf("插件 id 字面量 %q：身份须由 manifest 声明驱动（backend.kind / providesModels）", val)})
			}
			return true
		}
		if absPathRe.MatchString(val) && !strings.HasPrefix(val, `\\.\pipe\`) {
			// 例外：Windows 命名管道（\\.\pipe\…）不是文件系统绝对路径。
			if !allowed(line) {
				out = append(out, violation{rel, line, "KP002",
					fmt.Sprintf("绝对路径字面量 %q：须经 models-root / provider 解析（§9.7）", val)})
			}
		}
		return true
	})
	return out, nil
}

// pluginIDs 收集 plugins/*/manifest.json 的 id（分发单元即插件身份全集）。
func pluginIDs(root string) (map[string]bool, error) {
	paths, err := filepath.Glob(filepath.Join(root, "plugins", "*", "manifest.json"))
	if err != nil {
		return nil, err
	}
	ids := map[string]bool{}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		var mf struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(b, &mf); err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		if mf.ID != "" {
			ids[mf.ID] = true
		}
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("未找到任何 plugins/*/manifest.json（工作目录应为仓库根）")
	}
	return ids, nil
}

// goFiles 收集 dir 下非测试 .go 文件（内核产物，测试豁免——用例里点名插件是正常的）。
func goFiles(dir string) ([]string, error) {
	var out []string
	err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		out = append(out, p)
		return nil
	})
	sort.Strings(out)
	return out, err
}

func repoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("未找到 go.mod（请在仓库内运行）")
		}
		dir = parent
	}
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func fail(format string, args ...any) {
	fmt.Printf("kernelpurity: "+format+"\n", args...)
	os.Exit(1)
}
