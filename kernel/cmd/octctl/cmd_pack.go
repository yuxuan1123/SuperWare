// cmd_pack.go：octctl pack —— 把插件目录打成 .octx 分发包（M5 段 A，§18 M5 行
// 「octctl（init/validate/dev/pack/graph/migrate）」的 pack 子命令）。
//
// 用法：
//
//	octctl pack <插件目录> [-o 输出路径] [--json]
//
// 默认输出 <cwd>/<id>-<version>.octx；打包规则见 kernel/internal/lifecycle/octx.go
// 与 docs/SPEC-OCTX.md（字节稳定、排除构建产物、双 hash 输出）。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"superware/kernel/internal/lifecycle"
)

func runPack(args []string) int {
	// Go flag 包遇首个位置参数即停；`octctl pack <dir> -o out` 需把带值 flag
	// 一并前置（reorderKnown 仅绑定带值 flag，布尔 flag 不吞位置参数）。
	args = reorderKnown(args, map[string]bool{"-o": true, "--out": true})
	pfs := flag.NewFlagSet("octctl pack", flag.ContinueOnError)
	pfs.SetOutput(os.Stderr)
	out := pfs.String("o", "", "输出路径（缺省 <id>-<version>.octx）")
	outLong := pfs.String("out", "", "输出路径（同 -o）")
	asJSON := pfs.Bool("json", false, "机器可读输出")
	pfs.Usage = func() {
		w := pfs.Output()
		fmt.Fprintln(w, "用法: octctl pack <插件目录> [-o 输出路径] [--json]")
		fmt.Fprintln(w)
		pfs.PrintDefaults()
	}
	if code, ok := parseFlagSet(pfs, args); !ok {
		return code
	}
	if pfs.NArg() < 1 {
		pfs.Usage()
		return 2
	}
	src := pfs.Arg(0)
	if st, err := os.Stat(src); err != nil || !st.IsDir() {
		fmt.Fprintf(os.Stderr, "octctl pack: 不是目录: %s\n", src)
		return 1
	}
	target := *out
	if target == "" {
		target = *outLong
	}
	// `-o` 允许含 `<version>` 占位符（justfile 用它拼 build/dist/<id>-<version>.octx，
	// 免去在 cmd.exe / sh 里读 manifest 取版本号）；取 manifest 成功后替换。
	if target == "" || strings.Contains(target, "<version>") {
		mf, err := lifecycle.LoadManifest(src)
		if err != nil {
			fmt.Fprintf(os.Stderr, "octctl pack: manifest 解析失败: %v\n", err)
			return 1
		}
		if target == "" {
			target = fmt.Sprintf("%s-%s%s", mf.ID, mf.Version, lifecycle.OctxExt)
		} else {
			target = strings.ReplaceAll(target, "<version>", mf.Version)
		}
	}
	if !filepath.IsAbs(target) {
		abs, err := filepath.Abs(target)
		if err != nil {
			fmt.Fprintf(os.Stderr, "octctl pack: 解析输出路径失败: %v\n", err)
			return 1
		}
		target = abs
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "octctl pack: 创建输出目录失败: %v\n", err)
		return 1
	}
	info, err := lifecycle.PackOctx(src, target)
	if err != nil {
		fmt.Fprintf(os.Stderr, "octctl pack: %v\n", err)
		return 1
	}
	if *asJSON {
		b, _ := json.MarshalIndent(map[string]any{
			"path":           target,
			"pluginId":       info.PluginID,
			"version":        info.Version,
			"files":          info.Files,
			"manifestSha256": info.ManifestSHA256,
			"packageSha256":  info.PackageSHA256,
		}, "", "  ")
		fmt.Println(string(b))
		return 0
	}
	fmt.Printf("PASS %s\n", target)
	fmt.Printf("  pluginId       %s\n", info.PluginID)
	fmt.Printf("  version        %s\n", info.Version)
	fmt.Printf("  files          %d\n", info.Files)
	fmt.Printf("  manifestSha256 %s\n", info.ManifestSHA256)
	fmt.Printf("  packageSha256  %s\n", info.PackageSHA256)
	return 0
}
