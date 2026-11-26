// protogen：协议生成器（设计文档 §4.1 tools/protogen；§5.6.1 元模型）。
//
// 从 schema/ 单源生成产物：kernel/pkg/protocol/generated.go、
// kernel/pkg/protocol/embed.go + schema 副本、docs/REFERENCE.md。
// 幂等（§4.1 工程基线）：输出无时间戳、排序稳定。
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"superware/tools/protogen/internal/emit"
	"superware/tools/protogen/internal/gen"
	"superware/tools/protogen/internal/load"
)

func main() {
	root := flag.String("root", "", "仓库根（默认当前目录；须含 go.mod 与 schema/）")
	flag.Parse()
	cmd := "all"
	if flag.NArg() > 0 {
		cmd = flag.Arg(0)
	}

	repoRoot := *root
	if repoRoot == "" {
		wd, err := os.Getwd()
		check(err)
		repoRoot = wd
	}
	if _, err := os.Stat(filepath.Join(repoRoot, "go.mod")); err != nil {
		check(fmt.Errorf("仓库根无效（缺 go.mod）：%s", repoRoot))
	}

	switch cmd {
	case "all":
		check(emit.All(repoRoot))
		fmt.Println("protogen all: OK（generated.go / embed.go + schema 副本 / docs/REFERENCE.md）")
	case "errors":
		_, err := load.ErrorsFile(filepath.Join(repoRoot, "schema", "errors.json"))
		check(err)
		fmt.Println("errors.json: OK")
	case "rpc":
		errs := mustErrors(repoRoot)
		rpc := mustRPC(repoRoot)
		check(gen.CrossValidate(rpc, errs))
		fmt.Println("rpc.schema.json: OK（含交叉校验 methods[].errors）")
	case "manifest":
		check(load.ManifestCheck(filepath.Join(repoRoot, "schema", "manifest.schema.json")))
		fmt.Println("manifest.schema.json: OK")
	case "docs":
		errs := mustErrors(repoRoot)
		rpc := mustRPC(repoRoot)
		check(gen.CrossValidate(rpc, errs))
		check(emit.ReferenceFile(filepath.Join(repoRoot, "docs", "REFERENCE.md"), errs, rpc))
		fmt.Println("docs/REFERENCE.md: OK")
	default:
		check(fmt.Errorf("未知子命令 %q（all/errors/rpc/manifest/docs）", cmd))
	}
}

func mustErrors(root string) *load.Errors {
	e, err := load.ErrorsFile(filepath.Join(root, "schema", "errors.json"))
	check(err)
	return e
}

func mustRPC(root string) *load.RPC {
	r, err := load.RPCFile(filepath.Join(root, "schema", "rpc.schema.json"))
	check(err)
	return r
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "protogen:", err)
		os.Exit(1)
	}
}
