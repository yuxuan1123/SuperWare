// tools/buildinfo：octd 构建包装（M6 C1）——统一注入 -trimpath -s -w 与
// version/commit ldflags（§4.5：octd --version 输出 superware/<VERSION>+<git短sha>）。
// 用法：go run ./tools/buildinfo -o build/kernel/octd.exe ./kernel/cmd/octd
package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

func resolveVersion() string {
	b, err := os.ReadFile("VERSION")
	if err != nil {
		return "2.0.0"
	}
	v := strings.TrimSpace(string(b))
	if v == "" {
		return "2.0.0"
	}
	return v
}

func resolveCommit() string {
	out, err := exec.Command("git", "rev-parse", "--short", "HEAD").Output()
	if err != nil {
		return "dev"
	}
	c := strings.TrimSpace(string(out))
	if c == "" {
		return "dev"
	}
	return c
}

func buildArgs(out, pkg, ver, commit string) []string {
	ld := fmt.Sprintf("-s -w -X superware/kernel/internal/config.version=%s -X superware/kernel/internal/config.commit=%s", ver, commit)
	return []string{"build", "-trimpath", "-ldflags", ld, "-o", out, pkg}
}

func main() {
	out := flag.String("o", "build/kernel/octd.exe", "输出文件")
	flag.Parse()
	pkg := flag.Arg(0)
	if pkg == "" {
		pkg = "./kernel/cmd/octd"
	}
	ver, commit := resolveVersion(), resolveCommit()
	cmd := exec.Command("go", buildArgs(*out, pkg, ver, commit)...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "buildinfo: go build 失败: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("buildinfo: octd version=%s commit=%s → %s\n", ver, commit, *out)
}
