// cmd_graph.go：octctl graph —— 转化域图视图（§10.1 收益行「octctl graph
// 输出 mermaid」）。静态聚合 plugins-root 下全部 manifest.conversions（与内核
// 登记聚合同源 conversions.BuildEdges），不经运行时 RPC。
//
// 用法：
//
//	octctl graph <plugins-root> [--mermaid] [--path from,to]
//
// exit code：0 = 成功（--path 可达或普通视图）；1 = --path 不可达；2 = 用法错误。
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"superware/kernel/internal/conversions"
	"superware/kernel/internal/lifecycle"
)

func runGraph(args []string) int {
	gfs := flag.NewFlagSet("octctl graph", flag.ContinueOnError)
	gfs.SetOutput(os.Stderr)
	mermaid := gfs.Bool("mermaid", false, "输出 mermaid 文本（§10.1）")
	path := gfs.String("path", "", "查询最短路径（from,to）")
	gfs.Usage = func() {
		w := gfs.Output()
		fmt.Fprintln(w, "用法: octctl graph <plugins-root> [--mermaid] [--path from,to]")
		fmt.Fprintln(w)
		gfs.PrintDefaults()
	}
	// Go flag 在首个位置参数后停止解析：把 <plugins-root> 统一挪到尾部，
	// 使「graph <root> --mermaid」与「graph --mermaid <root>」两种写法都可用。
	args = reorderFlagsLast(args)
	if code, ok := parseFlagSet(gfs, args); !ok {
		return code
	}
	if gfs.NArg() != 1 {
		gfs.Usage()
		return 2
	}
	root := gfs.Arg(0)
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
