// cmd_secret.go：octctl secret —— §13.3 本地密钥库管理（M5 段 E）。
//
// 用法：
//
//	octctl secret set <pluginId> <key> [--value <值>] [--root <根目录>]
//	octctl secret list [<pluginId>] [--root <根目录>] [--json]
//	octctl secret rm <pluginId> <key> [--root <根目录>]
//
// 密钥库文件 = <root>/state/secrets.json（与 octd --root 同根；默认仓库根，
// 未在仓库内时退化为当前目录）。值经 Windows DPAPI 加密（§13.3）。
// 未给 --value 时从 stdin 读一行（避免把凭据留在命令行历史里）。
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"superware/kernel/internal/config"
	"superware/kernel/internal/secrets"
)

// secretRoot 解析 --root：显式值优先 → 仓库根 → 当前目录。
func secretRoot(flagVal string) string {
	if flagVal != "" {
		return flagVal
	}
	if r := findRepoRoot(); r != "" {
		return r
	}
	wd, _ := os.Getwd()
	return wd
}

func openSecretStore(root string) (*secrets.Store, error) {
	return secrets.Open(filepath.Join(config.StateDir(root), "secrets.json"))
}

func runSecret(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "用法: octctl secret set|list|rm ...（--help 查看）")
		return 2
	}
	switch args[0] {
	case "set":
		return runSecretSet(args[1:])
	case "list", "ls":
		return runSecretList(args[1:])
	case "rm", "del", "delete":
		return runSecretRemove(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "octctl secret: 未知动作 %q（set/list/rm）\n", args[0])
		return 2
	}
}

func runSecretSet(args []string) int {
	fs := flag.NewFlagSet("secret set", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	value := fs.String("value", "", "凭据值（缺省从 stdin 读一行）")
	root := fs.String("root", "", "状态根目录（默认仓库根/当前目录）")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "用法: octctl secret set <pluginId> <key> [--value <值>] [--root <根目录>]")
	}
	if code, ok := parseFlagSet(fs, reorderFlagsLast(args)); !ok {
		return code
	}
	pos := fs.Args()
	if len(pos) != 2 {
		fs.Usage()
		return 2
	}
	val := *value
	if val == "" {
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && err != io.EOF {
			fmt.Fprintf(os.Stderr, "octctl secret set: 读 stdin 失败: %v\n", err)
			return 1
		}
		val = strings.TrimRight(line, "\r\n")
	}
	if strings.TrimSpace(val) == "" {
		fmt.Fprintln(os.Stderr, "octctl secret set: 凭据值不能为空（删除请用 secret rm）")
		return 2
	}
	st, err := openSecretStore(secretRoot(*root))
	if err != nil {
		fmt.Fprintf(os.Stderr, "octctl secret set: %v\n", err)
		return 1
	}
	if err := st.Set(pos[0], pos[1], val); err != nil {
		fmt.Fprintf(os.Stderr, "octctl secret set: %v\n", err)
		return 1
	}
	fmt.Printf("已写入密钥库: %s/%s（%s）\n", pos[0], pos[1], st.Path())
	return 0
}

func runSecretList(args []string) int {
	fs := flag.NewFlagSet("secret list", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	root := fs.String("root", "", "状态根目录（默认仓库根/当前目录）")
	asJSON := fs.Bool("json", false, "输出 JSON")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "用法: octctl secret list [<pluginId>] [--root <根目录>] [--json]")
	}
	if code, ok := parseFlagSet(fs, reorderFlagsLast(args)); !ok {
		return code
	}
	st, err := openSecretStore(secretRoot(*root))
	if err != nil {
		fmt.Fprintf(os.Stderr, "octctl secret list: %v\n", err)
		return 1
	}
	var out map[string][]string
	if len(fs.Args()) > 0 {
		out = map[string][]string{fs.Args()[0]: st.Names(fs.Args()[0])}
	} else {
		out = map[string][]string{}
		// 扫描密钥库文件里的插件分桶（只列键名，不读明文）
		b, rerr := os.ReadFile(st.Path())
		if rerr == nil && len(b) > 0 {
			var f struct {
				Entries map[string]map[string]json.RawMessage `json:"entries"`
			}
			if json.Unmarshal(b, &f) == nil {
				for pid := range f.Entries {
					out[pid] = st.Names(pid)
				}
			}
		}
	}
	if *asJSON {
		b, _ := json.MarshalIndent(out, "", "  ")
		fmt.Println(string(b))
		return 0
	}
	if len(out) == 0 {
		fmt.Println("（密钥库为空）")
		return 0
	}
	for pid, keys := range out {
		if len(keys) == 0 {
			fmt.Printf("%s: （无凭据）\n", pid)
			continue
		}
		fmt.Printf("%s: %s\n", pid, strings.Join(keys, ", "))
	}
	return 0
}

func runSecretRemove(args []string) int {
	fs := flag.NewFlagSet("secret rm", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	root := fs.String("root", "", "状态根目录（默认仓库根/当前目录）")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "用法: octctl secret rm <pluginId> <key> [--root <根目录>]")
	}
	if code, ok := parseFlagSet(fs, reorderFlagsLast(args)); !ok {
		return code
	}
	pos := fs.Args()
	if len(pos) != 2 {
		fs.Usage()
		return 2
	}
	st, err := openSecretStore(secretRoot(*root))
	if err != nil {
		fmt.Fprintf(os.Stderr, "octctl secret rm: %v\n", err)
		return 1
	}
	if err := st.Delete(pos[0], pos[1]); err != nil {
		fmt.Fprintf(os.Stderr, "octctl secret rm: %v\n", err)
		return 1
	}
	fmt.Printf("已删除: %s/%s\n", pos[0], pos[1])
	return 0
}
