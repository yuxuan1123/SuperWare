// octctl：开发者 CLI（设计文档 §14；§18 M5 全量命令：
// init/validate/dev/pack/graph/migrate）。
//
// M0 步骤 3 交付 validate 子命令（§7.4 加载期 + 发布期规则，引入
// qri-io/jsonschema draft 2020-12 校验）。当前为 --version/--help 骨架。
package main

import (
	"flag"
	"fmt"
	"os"
)

const (
	product = "superware"
	version = "2.0.0"
	commit  = "dev"
)

func main() {
	showVersion := flag.Bool("version", false, "输出版本")
	flag.Parse()

	if *showVersion {
		fmt.Printf("%s/octctl %s+%s\n", product, version, commit)
		return
	}
	fmt.Fprintln(os.Stderr, "octctl: M0 步骤 1 骨架；validate 子命令随 M0 步骤 3 落地（§7.4）")
}
