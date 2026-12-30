// tools/releasegen：生成 publish/manifest.json（M6 C3 / E2 更新检查静态 feed）。
// 从 dist 目录实测 Setup/Portable 安装器大小与 SHA-256；schema superware-update/1。
// 无第三方依赖（stdlib）；重复运行同输入 + 同 -generated-at 字节一致。
// 用法：go run ./tools/releasegen -dist build/dist/host -version 2.0.0 -out publish/manifest.json
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type FileEntry struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type Manifest struct {
	Schema      string      `json:"schema"`
	Version     string      `json:"version"`
	Channel     string      `json:"channel"`
	GeneratedAt string      `json:"generatedAt"`
	Notes       string      `json:"notes"`
	Files       []FileEntry `json:"files"`
}

func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Generate 从 dist 目录生成 manifest；只收 SuperWare-Setup-*.exe 与
// SuperWare-Portable-*.exe（按名排序，确定性）。
func Generate(distDir, version, channel, generatedAt, notes string) (*Manifest, error) {
	ents, err := os.ReadDir(distDir)
	if err != nil {
		return nil, fmt.Errorf("读取 dist 目录: %w", err)
	}
	var names []string
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		n := e.Name()
		if strings.HasPrefix(n, "SuperWare-Setup-") && strings.HasSuffix(n, ".exe") ||
			strings.HasPrefix(n, "SuperWare-Portable-") && strings.HasSuffix(n, ".exe") {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return nil, fmt.Errorf("dist 目录 %s 无 SuperWare-Setup-*.exe / SuperWare-Portable-*.exe", distDir)
	}
	mf := &Manifest{
		Schema:      "superware-update/1",
		Version:     version,
		Channel:     channel,
		GeneratedAt: generatedAt,
		Notes:       notes,
		Files:       make([]FileEntry, 0, len(names)),
	}
	for _, n := range names {
		p := filepath.Join(distDir, n)
		fi, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		sum, err := sha256File(p)
		if err != nil {
			return nil, err
		}
		mf.Files = append(mf.Files, FileEntry{Name: n, Size: fi.Size(), SHA256: sum})
	}
	return mf, nil
}

func render(mf *Manifest) ([]byte, error) {
	b, err := json.MarshalIndent(mf, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

func main() {
	dist := flag.String("dist", "build/dist/host", "dist 目录（含 SuperWare-Setup/Portable exe）")
	out := flag.String("out", "publish/manifest.json", "输出 manifest 路径")
	version := flag.String("version", "", "版本（空 = 读 VERSION）")
	channel := flag.String("channel", "stable", "渠道")
	generatedAt := flag.String("generated-at", "", "生成时间（默认 now UTC RFC3339；测试可固定以保证字节一致）")
	notes := flag.String("notes", "", "发布说明")
	flag.Parse()
	ver := strings.TrimSpace(*version)
	if ver == "" {
		if b, err := os.ReadFile("VERSION"); err == nil {
			ver = strings.TrimSpace(string(b))
		}
	}
	if ver == "" {
		ver = "2.0.0"
	}
	ts := strings.TrimSpace(*generatedAt)
	if ts == "" {
		ts = time.Now().UTC().Format(time.RFC3339)
	}
	mf, err := Generate(*dist, ver, *channel, ts, *notes)
	if err != nil {
		fmt.Fprintln(os.Stderr, "releasegen:", err)
		os.Exit(1)
	}
	b, err := render(mf)
	if err != nil {
		fmt.Fprintln(os.Stderr, "releasegen:", err)
		os.Exit(1)
	}
	if dir := filepath.Dir(*out); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			fmt.Fprintln(os.Stderr, "releasegen:", err)
			os.Exit(1)
		}
	}
	if err := os.WriteFile(*out, b, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "releasegen:", err)
		os.Exit(1)
	}
	fmt.Printf("releasegen: %s v%s files=%d → %s\n", mf.Schema, mf.Version, len(mf.Files), *out)
}
