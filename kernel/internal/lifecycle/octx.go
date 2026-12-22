// octx.go：插件分发包 .octx（zip）的打包/解包/校验（M5 段 A，裁决 2/3/4）。
//
// 格式（docs/SPEC-OCTX.md，裁决 2「顶层 manifest.json + files/」）：
//
//	<id>-<version>.octx = zip
//	  manifest.json          插件 manifest（与目录安装同一文件）
//	  files/<相对路径>...     插件其余文件树（含 ui/、入口脚本、dict 等）
//
// 打包纪律：
//   - 条目按名字排序、固定修改时间（1980-01-01）→ 同输入产出字节稳定，
//     便于 CI 比对与 content hash 复算；
//   - 排除 VCS 目录与构建缓存（.git/.svn/.hg、__pycache__/.venv/venv/
//     node_modules/.pytest_cache、*.pyc/*.pyo）；**不排除 .exe/.dll**——
//     .octx 是发布包，§7.1 要求 Go 插件发布包必须携带预编译 .exe，
//     nativeLibs（如 rapidocr 的 onnxruntime.dll）也须在包内（裁决 2，2026-12-21）；
//   - 打包源 = 含可部署产物的目录（build/plugins/<id>，先 just dev-build）；
//     entry 声明的文件必须在包内，缺失即报错并提示先 dev-build；
//   - manifest.json 必须存在且可解析出合法 id（否则打包直接失败）。
//
// 解包纪律（防御外来输入）：
//   - 拒绝绝对路径、`..` 段、反斜杠归一化后的穿越、符号链接与非常规条目；
//   - 只接受 `manifest.json` 与 `files/**` 两类条目，其他一律拒（E_INVALID_PARAMS）；
//   - 条目数 / 解压总大小上限，防 zip bomb。
//
// 完整性（裁决 3）：整包 sha256 + manifest.json sha256 双校验，签名留 deferral。
package lifecycle

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// OctxExt 是分发包后缀（§附录 A：octx = 插件分发包格式 zip）。
const OctxExt = ".octx"

const (
	octxManifestEntry = "manifest.json"
	octxFilesPrefix   = "files/"

	// octxMaxEntries / octxMaxUnpacked 是解包防御上限（zip bomb）。
	octxMaxEntries  = 20000
	octxMaxUnpacked = int64(2 << 30) // 2 GiB
)

// octxExcludeDirs 是不进包的目录名（VCS/缓存产物；裁决 2，2026-12-21 放宽：
// build/dist 不再排除，打包源就是 build/plugins/<id>）。
var octxExcludeDirs = map[string]bool{
	".git": true, ".svn": true, ".hg": true,
	"__pycache__": true, ".venv": true, "venv": true,
	"node_modules": true, ".pytest_cache": true,
}

// octxExcludeSuffixes 是不进包的文件（仅解释器缓存字节码；.exe/.dll 必须携带）。
var octxExcludeSuffixes = []string{".pyc", ".pyo"}

// OctxInfo 是打包/解包的结果摘要（octctl 输出与 import 响应复用）。
type OctxInfo struct {
	PluginID       string `json:"pluginId"`
	Version        string `json:"version"`
	ManifestSHA256 string `json:"manifestSha256"`
	PackageSHA256  string `json:"packageSha256,omitempty"`
	Files          int    `json:"files"`
}

// IsOctxPath 判断路径是否 .octx 分发包（大小写不敏感）。
func IsOctxPath(p string) bool {
	return strings.EqualFold(filepath.Ext(p), OctxExt)
}

// PackOctx 把插件目录打成 .octx（字节稳定：排序 + 固定 mtime）。
func PackOctx(srcDir, outPath string) (*OctxInfo, error) {
	srcDir = filepath.Clean(srcDir)
	mfRaw, err := os.ReadFile(filepath.Join(srcDir, octxManifestEntry))
	if err != nil {
		return nil, fmt.Errorf("读取 manifest.json: %w", err)
	}
	mf, err := LoadManifest(srcDir)
	if err != nil {
		return nil, fmt.Errorf("解析 manifest.json: %w", err)
	}
	if !pluginIDRe.MatchString(mf.ID) {
		return nil, fmt.Errorf("manifest.id 非法（^[a-z0-9][a-z0-9._-]*$）: %q", mf.ID)
	}

	relFiles, err := collectPackFiles(srcDir)
	if err != nil {
		return nil, err
	}
	// 裁决 2（2026-12-21）：entry 声明的文件必须在包内——.octx 是发布包，
	// 对纯源码目录打包（未 dev-build）会产出不可启动的包，必须明确报错。
	if mf.Entry != "" && !containsPackFile(relFiles, path.Clean(filepath.ToSlash(mf.Entry))) {
		return nil, fmt.Errorf("entry 文件缺失: %s（打包源须为含可部署产物的目录，如 build/plugins/<id>；先执行 just dev-build 再打包）", mf.Entry)
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return nil, fmt.Errorf("创建输出目录: %w", err)
	}
	tmp := outPath + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return nil, fmt.Errorf("创建包文件: %w", err)
	}
	defer func() {
		_ = f.Close()
		_ = os.Remove(tmp)
	}()

	zw := zip.NewWriter(f)
	fixed := time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)
	add := func(name string, body []byte) error {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: fixed})
		if err != nil {
			return err
		}
		_, err = w.Write(body)
		return err
	}
	if err := add(octxManifestEntry, mfRaw); err != nil {
		return nil, fmt.Errorf("写入 manifest.json: %w", err)
	}
	for _, rel := range relFiles {
		body, err := os.ReadFile(filepath.Join(srcDir, filepath.FromSlash(rel)))
		if err != nil {
			return nil, fmt.Errorf("读取 %s: %w", rel, err)
		}
		if err := add(octxFilesPrefix+rel, body); err != nil {
			return nil, fmt.Errorf("写入 %s: %w", rel, err)
		}
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("关闭 zip: %w", err)
	}
	if err := f.Close(); err != nil {
		return nil, fmt.Errorf("关闭包文件: %w", err)
	}
	if err := os.Rename(tmp, outPath); err != nil {
		return nil, fmt.Errorf("落盘 %s: %w", outPath, err)
	}
	sum, err := fileSHA256(outPath)
	if err != nil {
		return nil, err
	}
	msum := sha256.Sum256(mfRaw)
	return &OctxInfo{
		PluginID:       mf.ID,
		Version:        mf.Version,
		ManifestSHA256: hex.EncodeToString(msum[:]),
		PackageSHA256:  sum,
		Files:          len(relFiles),
	}, nil
}

// UnpackOctx 解包 .octx 到 destDir（destDir 需为空或不存在；调用方负责清理）。
func UnpackOctx(pkgPath, destDir string) (*OctxInfo, error) {
	zr, err := zip.OpenReader(pkgPath)
	if err != nil {
		return nil, fmt.Errorf("打开 .octx: %w", err)
	}
	defer zr.Close()
	if len(zr.File) > octxMaxEntries {
		return nil, fmt.Errorf("包内条目数 %d 超上限 %d", len(zr.File), octxMaxEntries)
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return nil, fmt.Errorf("创建目标目录: %w", err)
	}
	var total int64
	var declared int64
	var files int
	hasManifest := false
	for _, zf := range zr.File {
		name, err := octxEntryName(zf)
		if err != nil {
			return nil, err
		}
		if strings.HasSuffix(name, "/") { // 目录条目：按需创建
			if name == octxFilesPrefix {
				continue // files/ 根目录条目由普通条目 MkdirAll 隐式创建
			}
			if !strings.HasPrefix(name, octxFilesPrefix) {
				return nil, fmt.Errorf("非法条目（只接受 manifest.json 与 files/**）: %q", name)
			}
			if err := os.MkdirAll(filepath.Join(destDir, filepath.FromSlash(strings.TrimSuffix(name, "/"))), 0o755); err != nil {
				return nil, err
			}
			continue
		}
		rel, ok := octxEntryRel(name)
		if !ok {
			return nil, fmt.Errorf("非法条目（只接受 manifest.json 与 files/**）: %q", name)
		}
		// zip bomb 防御（头部预检）：先按中央目录声明大小累计，超限立即拒绝——
		// 不先解压再判（旧实现 readZipEntry 会把单条目最多 2GiB 读进内存，
		// 3GiB 压缩炸弹在 -race 下触发 ThreadSanitizer 分配失败 / 真实 DoS）。
		if zf.UncompressedSize64 > uint64(octxMaxUnpacked) ||
			declared+int64(zf.UncompressedSize64) > octxMaxUnpacked {
			return nil, fmt.Errorf("解压总大小超上限 %d 字节", octxMaxUnpacked)
		}
		declared += int64(zf.UncompressedSize64)
		dst := filepath.Join(destDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return nil, err
		}
		// 流式落盘 + 运行时累计上限（头部声明可伪造，双保险）：不把条目整体读入内存。
		n, err := extractZipEntry(zf, dst, octxMaxUnpacked-total)
		if err != nil {
			return nil, fmt.Errorf("读取条目 %q: %w", name, err)
		}
		total += n
		if rel == octxManifestEntry {
			hasManifest = true
		} else {
			files++
		}
	}
	if !hasManifest {
		return nil, errors.New("包内缺 manifest.json（octx 顶层必需）")
	}
	mf, err := LoadManifest(destDir)
	if err != nil {
		return nil, fmt.Errorf("解包后 manifest 解析失败: %w", err)
	}
	sum, err := fileSHA256(pkgPath)
	if err != nil {
		return nil, err
	}
	msum, err := fileSHA256(filepath.Join(destDir, octxManifestEntry))
	if err != nil {
		return nil, err
	}
	return &OctxInfo{
		PluginID:       mf.ID,
		Version:        mf.Version,
		ManifestSHA256: msum,
		PackageSHA256:  sum,
		Files:          files,
	}, nil
}

// collectPackFiles 收集待打包文件（相对 srcDir，正斜杠），已排除 manifest.json
// 与构建/缓存产物；排序保证字节稳定。
func collectPackFiles(srcDir string) ([]string, error) {
	var out []string
	err := filepath.Walk(srcDir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(srcDir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		if info.IsDir() {
			if octxExcludeDirs[info.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if rel == octxManifestEntry {
			return nil // manifest 单独写（顶层）
		}
		if !info.Mode().IsRegular() {
			return nil // 符号链接/设备文件不进包
		}
		for _, suf := range octxExcludeSuffixes {
			if strings.EqualFold(filepath.Ext(rel), suf) {
				return nil
			}
		}
		out = append(out, rel)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(out)
	return out, nil
}

// containsPackFile 判断相对路径是否在待打包文件列表内（排序切片二分）。
func containsPackFile(sorted []string, rel string) bool {
	i := sort.SearchStrings(sorted, rel)
	return i < len(sorted) && sorted[i] == rel
}

// octxEntryName 归一化并校验条目名（防路径穿越 / 符号链接 / 绝对路径）。
func octxEntryName(zf *zip.File) (string, error) {
	if zf.FileInfo().Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("包内含符号链接（拒绝）: %q", zf.Name)
	}
	name := strings.ReplaceAll(zf.Name, "\\", "/")
	if strings.HasPrefix(name, "/") || (len(name) > 1 && name[1] == ':') {
		return "", fmt.Errorf("包内含绝对路径（拒绝）: %q", zf.Name)
	}
	clean := path.Clean(name)
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("包内含路径穿越（拒绝）: %q", zf.Name)
	}
	if strings.HasSuffix(name, "/") {
		return clean + "/", nil
	}
	return clean, nil
}

// octxEntryRel 把条目名映射到目标相对路径（manifest.json 顶层 / files/** 去前缀）。
func octxEntryRel(name string) (string, bool) {
	if name == octxManifestEntry {
		return octxManifestEntry, true
	}
	if strings.HasPrefix(name, octxFilesPrefix) {
		rel := strings.TrimPrefix(name, octxFilesPrefix)
		if rel == "" || strings.HasSuffix(rel, "/") {
			return "", false
		}
		return rel, true
	}
	return "", false
}

// extractZipEntry 流式解包单条目到 dst，运行时累计超过 limit 字节即报错并删半成品。
// 不把条目整体读进内存（旧 readZipEntry 用 io.ReadAll 最多吃 2GiB → 压缩炸弹
// 解包阶段撑爆内存）；与 UnpackOctx 的头部声明大小预检构成双保险。
func extractZipEntry(zf *zip.File, dst string, limit int64) (int64, error) {
	rc, err := zf.Open()
	if err != nil {
		return 0, err
	}
	defer rc.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return 0, err
	}
	n, cpErr := io.Copy(out, io.LimitReader(rc, limit+1))
	clErr := out.Close()
	if cpErr != nil {
		return n, cpErr
	}
	if clErr != nil {
		return n, clErr
	}
	if n > limit {
		_ = os.Remove(dst)
		return n, fmt.Errorf("解压总大小超上限 %d 字节", octxMaxUnpacked)
	}
	return n, nil
}

func fileSHA256(p string) (string, error) {
	f, err := os.Open(p)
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

// manifestSHA256Of 读目录下 manifest.json 的 sha256（import 的 contentSha256 口径）。
func manifestSHA256Of(dir string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(dir, octxManifestEntry))
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

// octxMetaJSON 是 octctl pack 的机器可读输出（--json）。
func octxMetaJSON(info *OctxInfo) ([]byte, error) {
	return json.MarshalIndent(info, "", "  ")
}
