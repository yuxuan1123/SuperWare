// faketool：契约 harness 的进程替身（M5 段 F）。
//
// 同一份源码编译成不同 exe 名扮演不同外部工具（仿 graphplug 多角色模式）：
//   - reg.exe    → 模拟 Windows reg.exe 的 add/query（状态落 FAKEREG_STATE
//     指向的 JSON 文件，测试不触碰真实注册表）；
//   - mihomo.exe → 模拟 mihomo 二进制：`-v` 打印版本号（用于 proxy 的
//     mihomo.ensure 下载校验 + mihomo.version 执行链路）。
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	name := strings.ToLower(strings.TrimSuffix(filepath.Base(os.Args[0]), filepath.Ext(os.Args[0])))
	switch {
	case strings.Contains(name, "reg"):
		os.Exit(runReg(os.Args[1:]))
	case strings.Contains(name, "mihomo"):
		os.Exit(runMihomo(os.Args[1:]))
	default:
		fmt.Fprintf(os.Stderr, "faketool: 未知角色 %q\n", name)
		os.Exit(2)
	}
}

func statePath() string {
	p := os.Getenv("FAKEREG_STATE")
	if p == "" {
		p = filepath.Join(os.TempDir(), "fakereg-state.json")
	}
	return p
}

func loadState() map[string]string {
	m := map[string]string{}
	if b, err := os.ReadFile(statePath()); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

func saveState(m map[string]string) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return os.WriteFile(statePath(), b, 0o600)
}

// runReg 支持 `reg add <key> /v <name> /t <type> /d <value> /f` 与
// `reg query <key> /v <name>`（只关心值名，不校验键路径）。
func runReg(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "reg: missing action")
		return 1
	}
	action := strings.ToLower(args[0])
	var name, value string
	for i := 1; i < len(args); i++ {
		switch strings.ToLower(args[i]) {
		case "/v":
			if i+1 < len(args) {
				name = args[i+1]
				i++
			}
		case "/d":
			if i+1 < len(args) {
				value = args[i+1]
				i++
			}
		case "/t", "/s":
			i++
		}
	}
	st := loadState()
	switch action {
	case "add":
		if name == "" {
			fmt.Fprintln(os.Stderr, "reg: missing /v name")
			return 1
		}
		st[name] = value
		if err := saveState(st); err != nil {
			fmt.Fprintln(os.Stderr, "reg:", err)
			return 1
		}
		fmt.Println("The operation completed successfully.")
		return 0
	case "query":
		v, ok := st[name]
		if !ok {
			fmt.Fprintf(os.Stderr, "ERROR: The system was unable to find the specified registry key or value.\n")
			return 1
		}
		typ := "REG_SZ"
		disp := v
		if v == "0" || v == "1" {
			typ = "REG_DWORD"
			disp = "0x" + v
		}
		fmt.Println(`HKEY_CURRENT_USER\Software\Microsoft\Windows\CurrentVersion\Internet Settings`)
		fmt.Printf("    %s    %s    %s\n", name, typ, disp)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "reg: unsupported action %q\n", action)
		return 1
	}
}

func runMihomo(args []string) int {
	for _, a := range args {
		if a == "-v" || a == "--version" {
			fmt.Println("Mihomo Meta v1.19.0-mock")
			return 0
		}
	}
	fmt.Fprintln(os.Stderr, "mihomo: mock 仅支持 -v")
	return 1
}
