// octctl：开发者 CLI（设计文档 §14；§18 M5 全量命令：
// init/validate/dev/pack/graph/migrate）。
//
// M0 步骤 3 交付 validate 子命令（§7.4 加载期 + 发布期规则，同一实现
// 内核/octctl 共享 kernel/internal/validate）；M3 B 段交付 graph 子命令
// （§10.1 收益行：输出 mermaid 可达性地图）。
// 用法：
//
//	octctl validate <manifest.json|插件目录>... [--json] [--release]
//	octctl validate --batch <plugins-root> [--json] [--release]
//	octctl graph <plugins-root> [--mermaid] [--path from,to]
//
// exit code：0 = 全部通过；1 = 存在 error 级发现（graph：路径不可达）；
// 2 = 用法错误。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"superware/kernel/internal/conversions"
	"superware/kernel/internal/lifecycle"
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
		fmt.Fprintln(fs.Output(), "      octctl graph <plugins-root> [--mermaid] [--path from,to]")
		fmt.Fprintln(fs.Output(), "      octctl pack <插件目录> [-o 输出.octx] [--json]")
		fmt.Fprintln(fs.Output(), "      octctl pack-all <plugins-root> [--out-dir build/dist] [--json]")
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
	switch fs.Arg(0) {
	case "validate":
		return runValidate(fs.Args()[1:])
	case "graph":
		return runGraph(fs.Args()[1:])
	case "pack":
		return runPack(fs.Args()[1:])
	case "pack-all":
		return runPackAll(fs.Args()[1:])
	default:
		fmt.Fprintf(os.Stderr, "octctl: 未知子命令 %q（validate/graph/pack/pack-all，§14）\n", fs.Arg(0))
		return 2
	}
}

func runValidate(args []string) int {
	rest := args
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

// runGraph：转化域图视图（§10.1 收益行「octctl graph 输出 mermaid」）。
// 静态聚合 plugins-root 下全部 manifest.conversions（与内核登记聚合同源
// conversions.BuildEdges），不经运行时 RPC。
func runGraph(args []string) int {
	fs := flag.NewFlagSet("octctl graph", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	mermaid := fs.Bool("mermaid", false, "输出 mermaid 文本（§10.1）")
	path := fs.String("path", "", "查询最短路径（from,to）")
	// Go flag 在首个位置参数后停止解析：把 <plugins-root> 统一挪到尾部，
	// 使「graph <root> --mermaid」与「graph --mermaid <root>」两种写法都可用。
	args = reorderFlagsLast(args)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(fs.Output(), "用法: octctl graph <plugins-root> [--mermaid] [--path from,to]")
		return 2
	}
	root := fs.Arg(0)
	decls, err := loadGraphDecls(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "octctl:", err)
		return 2
	}
	g := conversions.NewGraph()
	g.Replace(conversions.BuildEdges(decls, func(f string, a ...any) {
		fmt.Fprintf(os.Stderr, "octctl: "+f+"\n", a...)
	}))
	if *path != "" {
		parts := strings.SplitN(*path, ",", 2)
		if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
			fmt.Fprintln(os.Stderr, "octctl: --path 需要 from,to 两段")
			return 2
		}
		p := g.Path(strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]))
		if !p.Found {
			fmt.Fprintf(os.Stderr, "octctl: %s→%s 不可达\n", parts[0], parts[1])
			return 1
		}
		if p.InPlace {
			fmt.Printf("%s→%s: 原地（无需转换）\n", parts[0], parts[1])
			return 0
		}
		fmt.Printf("%s→%s totalEstMs=%d\n", parts[0], parts[1], p.TotalMs)
		for i, h := range p.Hops {
			fmt.Printf("  %d. %s→%s  %s/%s  estMs=%d\n",
				i+1, h.From, h.To, h.PluginID, h.Method, h.EstMs)
		}
		return 0
	}
	if *mermaid {
		printMermaid(g)
		return 0
	}
	printGraphText(g)
	return 0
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

// loadGraphDecls 读 plugins-root 下全部 manifest.conversions（宽松解析）。
func loadGraphDecls(root string) ([]conversions.PluginDecl, error) {
	dirs := pluginDirs(root)
	if len(dirs) == 0 {
		return nil, fmt.Errorf("%s 下未发现 plugins/*/manifest.json", root)
	}
	var decls []conversions.PluginDecl
	for _, d := range dirs {
		mf, err := lifecycle.LoadManifest(d)
		if err != nil {
			fmt.Fprintf(os.Stderr, "octctl: %s manifest 解析失败（跳过）: %v\n", d, err)
			continue
		}
		convs := make([]conversions.ConvDecl, 0, len(mf.Conversions))
		for _, c := range mf.Conversions {
			convs = append(convs, conversions.ConvDecl{
				From:               c.From,
				To:                 c.To,
				Method:             c.Method,
				RequiresCapability: c.RequiresCapability,
				CostMs:             c.CostMs,
				Cacheable:          c.Cacheable,
			})
		}
		decls = append(decls, conversions.PluginDecl{ID: mf.ID, Conversions: convs})
	}
	return decls, nil
}

// printMermaid 输出 mermaid 文本（§10.1 可达性地图）。
func printMermaid(g *conversions.Graph) {
	fmt.Println("```mermaid")
	fmt.Println("graph LR")
	for _, n := range g.Nodes() {
		fmt.Printf("    %s[\"%s (%s)\"]\n", mermaidID(n.Format), n.Format, n.Family)
	}
	for _, e := range g.Edges() {
		label := fmt.Sprintf("%s/%s %dms", e.PluginID, e.Method, e.CostMs)
		if e.Type == conversions.EdgeCapability {
			label = fmt.Sprintf("%s（能力边 %s）", label, e.RequiresCapability)
		} else if e.Type == conversions.EdgeComposite {
			label = fmt.Sprintf("%s（复合 %s）", label, e.RequiresCapability)
		}
		if e.Cacheable {
			label += " [cache]"
		}
		fmt.Printf("    %s -->|\"%s\"| %s\n", mermaidID(e.From), label, mermaidID(e.To))
	}
	fmt.Println("```")
}

// mermaidID 把格式名转 mermaid 节点 id（去点等特殊字符）。
func mermaidID(f string) string {
	return "f_" + strings.NewReplacer(".", "_", "-", "_").Replace(f)
}

// printGraphText 人读节点/边列表。
func printGraphText(g *conversions.Graph) {
	fmt.Println("节点:")
	for _, n := range g.Nodes() {
		fmt.Printf("  %-12s %s\n", n.Format, n.Family)
	}
	fmt.Println("边:")
	for _, e := range g.Edges() {
		fmt.Printf("  %-8s → %-8s %-20s %-8s %5dms",
			e.From, e.To, e.PluginID, e.Method, e.CostMs)
		switch e.Type {
		case conversions.EdgeCapability:
			fmt.Printf("  能力边(%s)", e.RequiresCapability)
		case conversions.EdgeComposite:
			fmt.Printf("  复合(%s)", e.RequiresCapability)
		}
		if e.Cacheable {
			fmt.Print("  [cache]")
		}
		fmt.Println()
	}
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
