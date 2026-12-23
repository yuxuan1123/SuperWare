// octctl：开发者 CLI（设计文档 §14；§18 M5 全量命令：
// init/validate/dev/pack/graph/migrate，另含 pack-all 批量打包）。
//
// 子命令实现按 §12.1（每文件 <500 行）拆分到 cmd_*.go：
//
//	cmd_init.go    init     脚手架（manifest + 入口 + ui/index.html + harness 模板）
//	cmd_validate.go validate 加载期/发布期静态校验（§7.4，内核共享 validate 包）
//	cmd_dev.go     dev      开发态装载到临时 OCT_ROOT + 起 octd 握手（--watch 改动重载）
//	cmd_pack.go    pack     插件目录 → .octx 分发包（M5 段 A）
//	cmd_packall.go pack-all 批量打包 plugins-root 下全部插件
//	cmd_graph.go   graph    转化域图视图（mermaid / 最短路径，§10.1）
//	cmd_migrate.go migrate  1.0 manifest/目录 → 2.0 结构（只做结构迁移）
//
// exit code：0 = 成功 / 全部通过；1 = 存在 error 级发现或执行失败；
// 2 = 用法错误。
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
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
		w := fs.Output()
		fmt.Fprintln(w, "用法:")
		fmt.Fprintln(w, "      octctl init <id> [--dir <目录>] [--kind app|tool] [--type node|python] [--name <展示名>] [--force] [--json]")
		fmt.Fprintln(w, "      octctl validate <manifest.json|插件目录>... [--json] [--release]")
		fmt.Fprintln(w, "      octctl validate --batch <plugins-root> [--json] [--release]")
		fmt.Fprintln(w, "      octctl dev <插件目录> [--octd <路径>] [--root <目录>] [--call <method>] [--params <json>] [--watch] [--timeout 30s] [--keep] [--json]")
		fmt.Fprintln(w, "      octctl pack <插件目录> [-o 输出.octx] [--json]")
		fmt.Fprintln(w, "      octctl pack-all <plugins-root> [--out-dir build/dist] [--json]")
		fmt.Fprintln(w, "      octctl graph <plugins-root> [--mermaid] [--path from,to]")
		fmt.Fprintln(w, "      octctl migrate <1.0-plugin-dir> [-o <输出目录>] [--kind app|tool|overlay] [--force] [--json]")
		fmt.Fprintln(w, "      octctl secret set|list|rm ...   §13.3 本地密钥库管理")
		fmt.Fprintln(w, "      octctl <子命令> --help  查看子命令用法")
		fmt.Fprintln(w)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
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
	switch fs.Arg(0) {
	case "init":
		return runInit(fs.Args()[1:])
	case "validate":
		return runValidate(fs.Args()[1:])
	case "dev":
		return runDev(fs.Args()[1:])
	case "pack":
		return runPack(fs.Args()[1:])
	case "pack-all":
		return runPackAll(fs.Args()[1:])
	case "graph":
		return runGraph(fs.Args()[1:])
	case "migrate":
		return runMigrate(fs.Args()[1:])
	case "secret":
		return runSecret(fs.Args()[1:])
	case "help":
		fs.Usage()
		return 0
	default:
		fmt.Fprintf(os.Stderr, "octctl: 未知子命令 %q（init/validate/dev/pack/graph/migrate，§14）\n", fs.Arg(0))
		return 2
	}
}

// parseFlagSet 统一子命令 flag 解析：--help/-h 返回 (0, false)（正常退出），
// 用法错误返回 (2, false)，成功返回 (0, true)。
func parseFlagSet(fs *flag.FlagSet, args []string) (int, bool) {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0, false
		}
		return 2, false
	}
	return 0, true
}

// reorderFlagsLast 把「flag 及其绑定值」保持相邻地排到位置参数之前
// （Go flag 解析在首个位置参数处停止，重排后两种参数顺序都可用）。
func reorderFlagsLast(args []string) []string {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") && !strings.Contains(a, "=") &&
			i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
			// --path md,pdf：值与 flag 绑定，一并前置。
			flags = append(flags, a, args[i+1])
			i++
			continue
		}
		if strings.HasPrefix(a, "-") {
			flags = append(flags, a)
			continue
		}
		pos = append(pos, a)
	}
	return append(flags, pos...)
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
