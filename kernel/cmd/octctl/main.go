// octctl：开发者 CLI（设计文档 §14；§18 M5 全量命令：
// init/validate/dev/pack/graph/migrate）。
//
// M0 步骤 3 交付 validate 子命令（§7.4 加载期 + 发布期规则，同一实现
// 内核/octctl 共享 kernel/internal/validate）。
// 用法：
//
//	octctl validate <manifest.json|插件目录>... [--json] [--release]
//	octctl validate --batch <plugins-root> [--json] [--release]
//
// exit code：0 = 全部通过；1 = 存在 error 级发现；2 = 用法错误。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"superware/kernel/internal/validate"
)

const (
	product = "superware"
	version = "2.0.0"
	commit  = "dev"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	fs := flag.NewFlagSet("octctl", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	showVersion := fs.Bool("version", false, "输出版本")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "用法: octctl validate <manifest.json|插件目录>... [--json] [--release]")
		fmt.Fprintln(fs.Output(), "      octctl validate --batch <plugins-root> [--json] [--release]")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *showVersion {
		fmt.Printf("%s/octctl %s+%s\n", product, version, commit)
		return 0
	}
	if fs.NArg() == 0 {
		fs.Usage()
		return 2
	}
	if fs.Arg(0) != "validate" {
		fmt.Fprintf(os.Stderr, "octctl: 未知子命令 %q（M0 仅 validate，§14）\n", fs.Arg(0))
		return 2
	}
	rest := fs.Args()[1:]
	// Go flag 包遇首个位置参数即停（非 GNU 风格）；把选项提前再解析，
	// 允许 `octctl validate a.json --json` 与 `octctl validate --json a.json` 两种写法。
	rest = reorderFlags(rest)
	vfs := flag.NewFlagSet("octctl validate", flag.ContinueOnError)
	vfs.SetOutput(os.Stderr)
	asJSON := vfs.Bool("json", false, "机器可读输出（§14）")
	release := vfs.Bool("release", false, "发布期附加规则（§7.4）")
	batch := vfs.String("batch", "", "批量校验 plugins-root（跨插件 id/combo 查重）")
	if err := vfs.Parse(rest); err != nil {
		return 2
	}
	mode := validate.ModeLoad
	if *release {
		mode = validate.ModeRelease
	}
	if *batch != "" && vfs.NArg() > 0 {
		fmt.Fprintln(os.Stderr, "octctl: --batch 与位置参数互斥")
		return 2
	}
	var resMap map[string]*validate.Result
	if *batch != "" {
		dirs := pluginDirs(*batch)
		if len(dirs) == 0 {
			fmt.Fprintf(os.Stderr, "octctl: %s 下未发现 plugins/*/manifest.json\n", *batch)
			return 2
		}
		resMap = validate.ValidateBatch(dirs, mode)
	} else {
		resMap = map[string]*validate.Result{}
		for _, p := range vfs.Args() {
			res, key, err := validatePath(p, mode)
			if err != nil {
				fmt.Fprintln(os.Stderr, "octctl:", err)
				return 2
			}
			resMap[key] = res
		}
	}
	if *asJSON {
		printJSON(resMap)
	} else {
		printText(resMap)
	}
	for _, r := range resMap {
		if r.HasError() {
			return 1
		}
	}
	return 0
}

// validatePath 校验一个路径（文件 → 纯结构；目录 → 带存在性规则）。
func validatePath(p string, mode validate.Mode) (*validate.Result, string, error) {
	st, err := os.Stat(p)
	if err != nil {
		return nil, p, fmt.Errorf("无法访问 %s: %w", p, err)
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return nil, p, err
	}
	if st.IsDir() {
		return validate.ValidateDir(abs, mode), abs, nil
	}
	raw, err := os.ReadFile(abs)
	if err != nil {
		return nil, p, fmt.Errorf("读取 %s: %w", p, err)
	}
	return validate.ValidateBytes("", raw, mode), abs, nil
}

// reorderFlags 把无值布尔选项提前（flag 包限制的本地化解法）。
// --batch 带值，保持原位（flag 包按序消费其值）。
func reorderFlags(args []string) []string {
	var bools, rest []string
	for _, a := range args {
		switch a {
		case "--json", "--release":
			bools = append(bools, a)
		default:
			rest = append(rest, a)
		}
	}
	return append(bools, rest...)
}

// pluginDirs 收集 plugins-root 下的 plugins/*/（含 manifest.json）。
func pluginDirs(root string) []string {
	var dirs []string
	base := filepath.Join(root, "plugins")
	entries, err := os.ReadDir(base)
	if err != nil {
		return nil
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		d := filepath.Join(base, e.Name())
		if _, err := os.Stat(filepath.Join(d, "manifest.json")); err == nil {
			dirs = append(dirs, d)
		}
	}
	sort.Strings(dirs)
	return dirs
}

// printText 人读输出（§14：路径 + 每条发现 + 汇总）。
func printText(resMap map[string]*validate.Result) {
	keys := make([]string, 0, len(resMap))
	for k := range resMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	totalErr, totalWarn := 0, 0
	for _, k := range keys {
		r := resMap[k]
		fmt.Println(k)
		if len(r.Issues) == 0 {
			fmt.Println("  PASS")
			continue
		}
		for _, i := range r.Issues {
			if i.Level == "error" {
				totalErr++
				fmt.Printf("  ERROR %s: %s\n", i.Path, i.Msg)
			} else {
				totalWarn++
				fmt.Printf("  WARN  %s: %s\n", i.Path, i.Msg)
			}
		}
	}
	fmt.Printf("汇总: %d 文件, %d error, %d warning\n", len(keys), totalErr, totalWarn)
}

// printJSON 机器可读输出（§14：{path:{issues:[...]}}，exit code 表达结论）。
func printJSON(resMap map[string]*validate.Result) {
	keys := make([]string, 0, len(resMap))
	for k := range resMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := map[string]any{}
	for _, k := range keys {
		issues := resMap[k].Issues
		if issues == nil {
			issues = []validate.Issue{} // JSON 输出保持数组形态（机器可读，§14）
		}
		out[k] = map[string]any{"issues": issues}
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(out); err != nil {
		fmt.Fprintf(os.Stderr, "octctl: 输出失败: %v\n", err)
	}
}
