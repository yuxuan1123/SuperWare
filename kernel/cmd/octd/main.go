// octd：SuperWare 内核入口（设计文档 §6）。
//
// 装配时序见 internal/app（§6.1 ①–⑪）；本文件保持 <300 行（§4.1）。
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"superware/kernel/internal/app"
	"superware/kernel/internal/config"
)

func main() {
	cfg, err := config.Parse(os.Args[1:])
	if err != nil {
		fmt.Fprintf(os.Stderr, "octd: %v\n", err)
		os.Exit(2)
	}
	if cfg.ShowVersion {
		// §4.5：superware/2.0.0+<commit>
		fmt.Println(config.Version())
		return
	}
	a, err := app.New(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "octd: 装配失败: %v\n", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := a.Run(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "octd: %v\n", err)
		os.Exit(1)
	}
}
