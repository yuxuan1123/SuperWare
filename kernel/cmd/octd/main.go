// octd：SuperWare 内核（设计文档 §6）。
//
// M0 步骤 2 将按 §6.1 装配时序填充本文件（parse flags → 日志 → perms →
// registry → runtime → resources → token/Listen → RegisterAll → auth 行 →
// StartAll → 信号阻塞）。当前为 M0 步骤 1 的 flag 骨架与版本输出。
package main

import (
	"flag"
	"fmt"
	"os"
)

// product/version/commit：VERSION 文件 + CI 注入（§4.5：
// octd --version 输出 superware/2.0.0+<commit>）。开发态 commit 占位 dev。
const (
	product = "superware"
	version = "2.0.0"
	commit  = "dev"
)

func main() {
	root := flag.String("root", "", "覆盖项目根（默认 exe 上一级 = resources/，§6.1）")
	portable := flag.Bool("portable", false, "便携模式：全部状态落程序目录（§15.3）")
	showVersion := flag.Bool("version", false, "输出版本（§4.5）")
	flag.Parse()

	if *showVersion {
		fmt.Printf("%s/%s+%s\n", product, version, commit)
		return
	}

	// 骨架占位：装配时序随 M0 步骤 2 落地。
	_ = root
	_ = portable
	fmt.Fprintln(os.Stderr, "octd: M0 步骤 1 骨架；§6.1 装配时序随 M0 步骤 2 落地")
}
