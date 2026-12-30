// Package config 提供 octd 的启动配置解析（§6.1 ①）与版本输出（§4.5）。
package config

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// 版本信息（§4.5：octd --version 输出 superware/2.0.0+<commit>）。
// version/commit 由 CI 用 ldflags 注入（justfile build 目标）；
// 开发态默认 version 与仓库根 VERSION 文件同步，commit 占位 dev。
var (
	version = "2.0.0" // -X superware/kernel/internal/config.version=<semver>
	commit  = "dev"   // -X superware/kernel/internal/config.commit=<git rev-parse --short HEAD>
)

const product = "superware"

// Config 是 octd 启动配置（§6.1 ①：--root 覆盖项目根，默认 exe 上一级 = resources/；--portable）。
type Config struct {
	Root        string // 项目根（plugins/、state/、resources/ 均位于其下）
	Portable    bool   // 便携模式（§15.3；--portable 或 env OCT_PORTABLE=1）
	StateRoot   string // 状态根（M6 C2；默认 <root>/state；便携/--state-root 可覆盖）
	ShowVersion bool
	DepsIndex   string // §8.3 deps.index 镜像源；M1 经环境变量 OCT_DEPS_INDEX 注入（文档外扩展，宿主设置项随 M2）
	ModelsRoot  string // §9.7 四级序第一档：config/user-settings.json 的 modelsRoot（空 = 未设；运行时经 config.set 覆盖）
}

// portableStateRoot 便携模式状态根（M6 C2）：落程序目录 state/。
// 打包/装配布局 root = .../<program>/resources → 程序目录为 root 的父目录；
// 否则 root 即程序目录。
func portableStateRoot(root string) string {
	clean := filepath.Clean(root)
	if strings.EqualFold(filepath.Base(clean), "resources") {
		return filepath.Join(filepath.Dir(clean), "state")
	}
	return filepath.Join(clean, "state")
}

// StateDir 返回项目状态目录（M6 C2 单一路径解析；替代散落的
// filepath.Join(root, "state")）：
//  1. env OCT_STATE_ROOT 非空（--state-root 亦写入该变量）→ 直接使用；
//  2. env OCT_PORTABLE=1（或 --portable）→ 程序目录 state/；
//  3. 否则 <root>/state（现状）。
func StateDir(root string) string {
	if v := strings.TrimSpace(os.Getenv("OCT_STATE_ROOT")); v != "" {
		return filepath.Clean(v)
	}
	if os.Getenv("OCT_PORTABLE") == "1" {
		return portableStateRoot(root)
	}
	return filepath.Join(root, "state")
}

// Parse 解析命令行参数并规范化 Root 为绝对路径。
func Parse(args []string) (*Config, error) {
	fs := flag.NewFlagSet("octd", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cfg := &Config{}
	stateRootFlag := ""
	fs.StringVar(&cfg.Root, "root", "", "覆盖项目根（默认 exe 上一级 = resources/，§6.1）")
	fs.BoolVar(&cfg.Portable, "portable", false, "便携模式：全部状态落程序目录（§15.3）")
	fs.StringVar(&stateRootFlag, "state-root", "", "显式指定状态根目录（M6 C2；等价 env OCT_STATE_ROOT）")
	fs.BoolVar(&cfg.ShowVersion, "version", false, "输出版本（§4.5）")
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	if cfg.ShowVersion {
		return cfg, nil
	}
	// 便携/状态根：env 由宿主统一注入优先；flag 显式值写回 env 供后续纯函数
	// config.StateDir 使用（单进程 octd 无并发 Parse）。
	if os.Getenv("OCT_PORTABLE") == "1" {
		cfg.Portable = true
	}
	if cfg.Portable {
		_ = os.Setenv("OCT_PORTABLE", "1")
	}
	if v := strings.TrimSpace(stateRootFlag); v != "" {
		abs, err := filepath.Abs(v)
		if err != nil {
			return nil, fmt.Errorf("config: state-root 绝对化: %w", err)
		}
		_ = os.Setenv("OCT_STATE_ROOT", abs)
	}
	cfg.DepsIndex = os.Getenv("OCT_DEPS_INDEX") // §8.3 镜像源（M1 经环境变量）
	// root 默认：exe 的上一级（打包布局 install/bin/octd.exe → install/ 为 root，
	// resources/ 位于 root 下）。开发态 go run 的 exe 在临时目录，必须显式 --root。
	if cfg.Root == "" {
		exe, err := os.Executable()
		if err != nil {
			return nil, fmt.Errorf("config: 定位可执行文件: %w", err)
		}
		cfg.Root = filepath.Dir(filepath.Dir(exe))
	}
	abs, err := filepath.Abs(cfg.Root)
	if err != nil {
		return nil, fmt.Errorf("config: root 绝对化: %w", err)
	}
	cfg.Root = abs
	// §9.7 第一档：用户设置 modelsRoot（config/user-settings.json）。
	cfg.StateRoot = StateDir(cfg.Root)
	if us, err := LoadUserSettings(cfg.Root); err == nil {
		if s, ok := us["modelsRoot"].(string); ok {
			cfg.ModelsRoot = s
		}
	}
	return cfg, nil
}

// Version 返回 §4.5 规定的版本串。
func Version() string {
	return fmt.Sprintf("%s/%s+%s", product, version, commit)
}

// SemVer 返回纯语义版本（kernel.version 响应用）。
func SemVer() string {
	return version
}
