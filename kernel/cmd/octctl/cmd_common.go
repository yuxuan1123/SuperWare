// cmd_common.go：octctl 子命令共享辅助（仓库根定位、目录拷贝、删除重试）。
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// findRepoRoot 自当前工作目录（其次可执行文件目录）向上查找仓库根：
// 同时存在 go.mod 与 sdk/ 目录即认定。环境变量 OCT_REPO_ROOT 可显式覆盖。
// 未找到返回空串（调用方给出明确错误）。
func findRepoRoot() string {
	if v := os.Getenv("OCT_REPO_ROOT"); v != "" {
		if abs, err := filepath.Abs(v); err == nil && isRepoRoot(abs) {
			return abs
		}
	}
	if wd, err := os.Getwd(); err == nil {
		if r := walkUpForRepoRoot(wd); r != "" {
			return r
		}
	}
	if exe, err := os.Executable(); err == nil {
		if r := walkUpForRepoRoot(filepath.Dir(exe)); r != "" {
			return r
		}
	}
	return ""
}

func walkUpForRepoRoot(start string) string {
	dir := start
	for {
		if isRepoRoot(dir) {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

func isRepoRoot(dir string) bool {
	if _, err := os.Stat(filepath.Join(dir, "go.mod")); err != nil {
		return false
	}
	st, err := os.Stat(filepath.Join(dir, "sdk"))
	return err == nil && st.IsDir()
}

// reorderKnown 按「带值 flag 集合」重排参数：flag（及其绑定值）前置，
// 位置参数后置，使 `octctl init demo --dir x` 与 `octctl init --dir x demo`
// 两种写法都可用（布尔 flag 不会被误吞后续位置参数）。
func reorderKnown(args []string, valueFlags map[string]bool) []string {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			flags = append(flags, a)
			if !strings.Contains(a, "=") && valueFlags[a] && i+1 < len(args) {
				flags = append(flags, args[i+1])
				i++
			}
			continue
		}
		pos = append(pos, a)
	}
	return append(flags, pos...)
}

// copyDirTree 递归拷贝 src → dst（保留文件权限位）。skipDirs 按目录名跳过，
// skipExts 按小写扩展名跳过（迁移/开发态拷贝用）。
func copyDirTree(src, dst string, skipDirs map[string]bool, skipExts map[string]bool) error {
	src = filepath.Clean(src)
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return os.MkdirAll(dst, 0o755)
		}
		if d.IsDir() {
			if skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		if skipExts[strings.ToLower(filepath.Ext(d.Name()))] {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		return copyFile(p, filepath.Join(dst, rel), info.Mode().Perm())
	})
}

func copyFile(src, dst string, perm fs.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if perm == 0 {
		perm = 0o644
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// removeAllRetry 删除目录并在短窗口内重试（Windows 句柄释放存在延迟）。
func removeAllRetry(dir string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		err := os.RemoveAll(dir)
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return err
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// writeFileMkdir 写文件并确保父目录存在。
func writeFileMkdir(path string, data []byte, perm fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, data, perm); err != nil {
		return fmt.Errorf("写 %s 失败: %w", path, err)
	}
	return nil
}

// locateOctd 定位 octd 可执行文件：--octd → OCT_OCTD → 仓库 build/kernel/octd.exe。
func locateOctd(flagPath string) (string, error) {
	candidates := []string{flagPath, os.Getenv("OCT_OCTD")}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		abs, err := filepath.Abs(c)
		if err != nil {
			return "", fmt.Errorf("解析 octd 路径失败: %w", err)
		}
		if st, err := os.Stat(abs); err != nil || st.IsDir() {
			return "", fmt.Errorf("octd 可执行文件不存在: %s", abs)
		}
		return abs, nil
	}
	if root := findRepoRoot(); root != "" {
		for _, rel := range []string{
			filepath.Join("build", "kernel", "octd.exe"),
			filepath.Join("build", "octd.exe"),
			"octd.exe",
		} {
			p := filepath.Join(root, rel)
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p, nil
			}
		}
	}
	return "", fmt.Errorf("未找到 octd 可执行文件（先执行 just octd，或用 --octd 指定；也可设 OCT_OCTD）")
}

// dirFingerprint 计算目录内容指纹（相对路径 + 大小 + mtime）。
func dirFingerprint(dir string) (string, error) {
	h := sha256.New()
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		info, err := d.Info()
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%s|%d|%d\n", filepath.ToSlash(rel), info.Size(), info.ModTime().UnixNano())
		return nil
	})
	return hex.EncodeToString(h.Sum(nil)), err
}
