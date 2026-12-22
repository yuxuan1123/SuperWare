// cmd_packall.go：octctl pack-all —— 批量把 plugins-root 下全部插件目录打成
// .octx（just pack-all 的跨平台实现，替代 cmd.exe 的 for /d 循环）。
//
// 用法：
//
//	octctl pack-all <plugins-root> [--out-dir build/dist] [--json]
//
// 产物命名 `<id>-<version>.octx`（version 从各目录 manifest.json 读取），
// 落 --out-dir（缺省 build/dist）。任一插件打包失败即 exit 1（已成功产物保留）。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"superware/kernel/internal/lifecycle"
)

func runPackAll(args []string) int {
	args = reorderKnown(args, map[string]bool{"--out-dir": true, "-out-dir": true})
	fs := flag.NewFlagSet("octctl pack-all", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	outDir := fs.String("out-dir", "build/dist", "输出目录（缺省 build/dist）")
	asJSON := fs.Bool("json", false, "机器可读输出")
	fs.Usage = func() {
		w := fs.Output()
		fmt.Fprintln(w, "用法: octctl pack-all <plugins-root> [--out-dir build/dist] [--json]")
		fmt.Fprintln(w)
		fs.PrintDefaults()
	}
	if code, ok := parseFlagSet(fs, args); !ok {
		return code
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return 2
	}
	root := fs.Arg(0)
	entries, err := os.ReadDir(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "octctl pack-all: 读取目录失败: %v\n", err)
		return 1
	}
	var dirs []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		d := filepath.Join(root, e.Name())
		if _, err := os.Stat(filepath.Join(d, "manifest.json")); err == nil {
			dirs = append(dirs, d)
		}
	}
	sort.Strings(dirs)
	if len(dirs) == 0 {
		fmt.Fprintf(os.Stderr, "octctl pack-all: %s 下未发现含 manifest.json 的插件目录（先执行 just dev-build）\n", root)
		return 1
	}
	if !filepath.IsAbs(*outDir) {
		if abs, err := filepath.Abs(*outDir); err == nil {
			*outDir = abs
		}
	}
	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "octctl pack-all: 创建输出目录失败: %v\n", err)
		return 1
	}
	type packed struct {
		Path           string `json:"path"`
		PluginID       string `json:"pluginId"`
		Version        string `json:"version"`
		Files          int    `json:"files"`
		ManifestSHA256 string `json:"manifestSha256"`
		PackageSHA256  string `json:"packageSha256"`
	}
	var out []packed
	exit := 0
	for _, d := range dirs {
		mf, err := lifecycle.LoadManifest(d)
		if err != nil {
			fmt.Fprintf(os.Stderr, "octctl pack-all: %s manifest 解析失败: %v\n", d, err)
			exit = 1
			continue
		}
		target := filepath.Join(*outDir, fmt.Sprintf("%s-%s%s", mf.ID, mf.Version, lifecycle.OctxExt))
		info, err := lifecycle.PackOctx(d, target)
		if err != nil {
			fmt.Fprintf(os.Stderr, "octctl pack-all: %s 打包失败: %v\n", d, err)
			exit = 1
			continue
		}
		out = append(out, packed{
			Path:           target,
			PluginID:       info.PluginID,
			Version:        info.Version,
			Files:          info.Files,
			ManifestSHA256: info.ManifestSHA256,
			PackageSHA256:  info.PackageSHA256,
		})
	}
	if *asJSON {
		b, _ := json.MarshalIndent(map[string]any{"packages": out}, "", "  ")
		fmt.Println(string(b))
	} else {
		for _, p := range out {
			fmt.Printf("PASS %s  (%s %s, files=%d)\n", p.Path, p.PluginID, p.Version, p.Files)
		}
		fmt.Printf("汇总: %d 个插件已打包\n", len(out))
	}
	return exit
}
