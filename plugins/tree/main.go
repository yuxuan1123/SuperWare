// tree：目录树 app 插件（§16.1，M5 段 D 迁移）。
//
// 方法：
//
//	scan    {root, rel?, maxDepth?, maxEntries?, showHidden?, fileFilter?,
//	         excludeExt?, excludeKw?} → {root, rel, entries, dirs, files, text}
//	preview {root, path, maxBytes?} → {root, path, bytes, truncated, content}
//
// 安全边界（§16 / PLAN-M5 段 D）：
//   - root 必须为绝对路径；拒绝 UNC（\\server\share）、盘符根（C:\）与 .. 段；
//   - 所有相对路径（rel / path）拒绝 ..、盘符（C:）、根/绝对路径、UNC，
//     解析后必须仍在 root 内（filepath.Rel 复核，防前缀相似越界）；
//   - 目录扫描设深度与条目数上限（默认 8 / 2000，硬上限 32 / 10000），
//     超限回明确错误（E_INVALID_PARAMS），不无限递归；符号链接不跟随；
//   - 文件预览经 gate.file_read（声明 file_read，受授权与审计约束）。
package main

import (
	"context"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	sdk "superware/sdk/go"
)

const (
	defaultMaxDepth   = 8
	hardMaxDepth      = 32
	defaultMaxEntries = 2000
	hardMaxEntries    = 10000
	defaultMaxBytes   = 64 * 1024
	hardMaxBytes      = 1024 * 1024
)

func paramErr(msg string) *sdk.Error {
	return &sdk.Error{Code: -32602, Message: msg, Data: &sdk.ErrorData{Diag: "E_INVALID_PARAMS"}}
}

func ioErr(msg string) *sdk.Error {
	return &sdk.Error{Code: -32010, Message: msg, Data: &sdk.ErrorData{Diag: "E_IO"}}
}

func main() {
	sdk.Main(map[string]sdk.Handler{
		"scan":    handleScan,
		"preview": handlePreview,
	}, sdk.MainOpts{})
}

// ── 路径校验（唯一入口） ─────────────────────────────────────────

// cleanRoot 校验扫描根：绝对路径、非 UNC、非盘符根、不含 .. 段。
func cleanRoot(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", paramErr("root 必填（目录绝对路径）")
	}
	if strings.ContainsRune(raw, 0) {
		return "", paramErr("root 含非法字符 NUL")
	}
	if strings.HasPrefix(raw, `\\`) || strings.HasPrefix(raw, "//") {
		return "", paramErr("root 不接受 UNC 路径（\\\\server\\share）")
	}
	if hasDotDotSegment(raw) {
		return "", paramErr("root 不允许包含 .. 路径段")
	}
	if !filepath.IsAbs(raw) {
		return "", paramErr("root 必须为绝对路径")
	}
	abs := filepath.Clean(raw)
	if isRootDir(abs) {
		return "", paramErr("root 不能是盘符根或文件系统根（如 C:\\）")
	}
	return abs, nil
}

// cleanRel 校验相对路径：拒绝 ..、盘符（C:）、根/绝对路径、UNC。
// 空串表示 root 自身（仅 scan 允许；preview 另行要求非空）。
func cleanRel(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if strings.ContainsRune(raw, 0) {
		return "", paramErr("path 含非法字符 NUL")
	}
	if strings.HasPrefix(raw, `\\`) || strings.HasPrefix(raw, "//") {
		return "", paramErr("path 不接受 UNC 路径（\\\\server\\share）")
	}
	if strings.Contains(raw, ":") {
		return "", paramErr("path 不允许盘符（如 C:）")
	}
	if strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, `\`) {
		return "", paramErr("path 必须是相对 root 的路径（不接受根/绝对路径）")
	}
	if hasDotDotSegment(raw) {
		return "", paramErr("path 不允许包含 ..（越界）")
	}
	clean := path.Clean(strings.ReplaceAll(raw, `\`, "/"))
	if clean == "." {
		return "", nil
	}
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", paramErr("path 越界（解析结果在 root 之外）")
	}
	return clean, nil
}

func hasDotDotSegment(p string) bool {
	for _, seg := range strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return true
		}
	}
	return false
}

func isRootDir(abs string) bool {
	vol := filepath.VolumeName(abs)
	rest := strings.TrimPrefix(abs, vol)
	return rest == "" || rest == `\` || rest == "/"
}

// joinInside 把已校验的相对路径拼到 root 下，并用 filepath.Rel 复核不越界。
func joinInside(root, rel string) (string, error) {
	full := filepath.Join(root, filepath.FromSlash(rel))
	r, err := filepath.Rel(root, full)
	if err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return "", paramErr("路径越界：解析结果不在 root 内")
	}
	return full, nil
}

// ── scan ─────────────────────────────────────────────────────────

type scanReq struct {
	Root       string   `json:"root"`
	Rel        string   `json:"rel"`
	MaxDepth   int      `json:"maxDepth"`
	MaxEntries int      `json:"maxEntries"`
	ShowHidden bool     `json:"showHidden"`
	FileFilter []string `json:"fileFilter"`
	ExcludeExt []string `json:"excludeExt"`
	ExcludeKw  []string `json:"excludeKw"`
}

type treeNode struct {
	name     string
	isDir    bool
	children []*treeNode
}

type scanState struct {
	maxDepth   int
	maxEntries int
	showHidden bool
	allowExt   map[string]bool
	excludeExt map[string]bool
	excludeKw  []string
	entries    int
	dirs       int
	files      int
}

func handleScan(params json.RawMessage, ch *sdk.Channel) (any, error) {
	_ = ch
	var q scanReq
	if err := json.Unmarshal(params, &q); err != nil {
		return nil, paramErr("scan 参数非法: " + err.Error())
	}
	root, err := cleanRoot(q.Root)
	if err != nil {
		return nil, err
	}
	rel, err := cleanRel(q.Rel)
	if err != nil {
		return nil, err
	}
	start, err := joinInside(root, rel)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(start)
	if err != nil {
		return nil, ioErr("目录不存在或不可读: " + start)
	}
	if !st.IsDir() {
		return nil, paramErr("不是目录: " + start)
	}
	maxDepth := q.MaxDepth
	if maxDepth <= 0 {
		maxDepth = defaultMaxDepth
	}
	if maxDepth > hardMaxDepth {
		return nil, paramErr("maxDepth 超上限（" + strconv.Itoa(hardMaxDepth) + "）")
	}
	maxEntries := q.MaxEntries
	if maxEntries <= 0 {
		maxEntries = defaultMaxEntries
	}
	if maxEntries > hardMaxEntries {
		return nil, paramErr("maxEntries 超上限（" + strconv.Itoa(hardMaxEntries) + "）")
	}
	ss := &scanState{
		maxDepth:   maxDepth,
		maxEntries: maxEntries,
		showHidden: q.ShowHidden,
		allowExt:   normExts(q.FileFilter),
		excludeExt: normExts(q.ExcludeExt),
		excludeKw:  q.ExcludeKw,
	}
	rootNode, err := ss.walk(start, filepath.Base(start), 0, rel)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	b.WriteString(rootNode.name)
	if rootNode.isDir {
		b.WriteString("/")
	}
	b.WriteString("\n")
	renderTree(&b, rootNode, "")
	return map[string]any{
		"root":    root,
		"rel":     rel,
		"entries": ss.entries,
		"dirs":    ss.dirs,
		"files":   ss.files,
		"depth":   maxDepth,
		"text":    b.String(),
	}, nil
}

func (s *scanState) walk(dir, name string, depth int, rel string) (*treeNode, error) {
	if depth > s.maxDepth {
		return nil, paramErr("目录深度超上限（maxDepth=" + strconv.Itoa(s.maxDepth) + "）: " + rel)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, ioErr("读取目录失败: " + dir + ": " + err.Error())
	}
	node := &treeNode{name: name, isDir: true}
	for _, e := range entries {
		if e.Type()&os.ModeSymlink != 0 {
			continue // 不跟随符号链接（防环/防越界）
		}
		en := e.Name()
		if !s.showHidden && strings.HasPrefix(en, ".") {
			continue
		}
		s.entries++
		if s.entries > s.maxEntries {
			return nil, paramErr("目录条目数超上限（maxEntries=" + strconv.Itoa(s.maxEntries) +
				"）：请缩小范围或提高 maxEntries（上限 " + strconv.Itoa(hardMaxEntries) + "）")
		}
		childRel := en
		if rel != "" {
			childRel = rel + "/" + en
		}
		if e.IsDir() {
			if depth+1 > s.maxDepth {
				return nil, paramErr("目录深度超上限（maxDepth=" + strconv.Itoa(s.maxDepth) + "）: " + childRel)
			}
			s.dirs++
			sub, err := s.walk(filepath.Join(dir, en), en, depth+1, childRel)
			if err != nil {
				return nil, err
			}
			node.children = append(node.children, sub)
			continue
		}
		if !s.keepFile(en) {
			continue
		}
		s.files++
		node.children = append(node.children, &treeNode{name: en})
	}
	return node, nil
}

func (s *scanState) keepFile(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	if len(s.allowExt) > 0 && !s.allowExt[ext] {
		return false
	}
	if s.excludeExt[ext] {
		return false
	}
	lower := strings.ToLower(name)
	for _, kw := range s.excludeKw {
		if kw != "" && strings.Contains(lower, strings.ToLower(kw)) {
			return false
		}
	}
	return true
}

func normExts(list []string) map[string]bool {
	out := map[string]bool{}
	for _, e := range list {
		e = strings.ToLower(strings.TrimSpace(e))
		if e == "" {
			continue
		}
		if !strings.HasPrefix(e, ".") {
			e = "." + e
		}
		out[e] = true
	}
	return out
}

func renderTree(b *strings.Builder, n *treeNode, prefix string) {
	kids := make([]*treeNode, len(n.children))
	copy(kids, n.children)
	sort.SliceStable(kids, func(i, j int) bool {
		if kids[i].isDir != kids[j].isDir {
			return kids[i].isDir
		}
		return strings.ToLower(kids[i].name) < strings.ToLower(kids[j].name)
	})
	for i, c := range kids {
		last := i == len(kids)-1
		branch, next := "├── ", "│   "
		if last {
			branch, next = "└── ", "    "
		}
		b.WriteString(prefix)
		b.WriteString(branch)
		b.WriteString(c.name)
		if c.isDir {
			b.WriteString("/")
		}
		b.WriteString("\n")
		if c.isDir {
			renderTree(b, c, prefix+next)
		}
	}
}

// ── preview ──────────────────────────────────────────────────────

type previewReq struct {
	Root     string `json:"root"`
	Path     string `json:"path"`
	MaxBytes int    `json:"maxBytes"`
}

func handlePreview(params json.RawMessage, ch *sdk.Channel) (any, error) {
	var q previewReq
	if err := json.Unmarshal(params, &q); err != nil {
		return nil, paramErr("preview 参数非法: " + err.Error())
	}
	root, err := cleanRoot(q.Root)
	if err != nil {
		return nil, err
	}
	rel, err := cleanRel(q.Path)
	if err != nil {
		return nil, err
	}
	if rel == "" {
		return nil, paramErr("path 必填（相对 root 的文件路径）")
	}
	full, err := joinInside(root, rel)
	if err != nil {
		return nil, err
	}
	maxBytes := q.MaxBytes
	if maxBytes <= 0 {
		maxBytes = defaultMaxBytes
	}
	if maxBytes > hardMaxBytes {
		maxBytes = hardMaxBytes
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	exists, err := ch.Gate().FileExists(ctx, full)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, ioErr("文件不存在: " + rel)
	}
	fi, err := os.Stat(full)
	if err != nil {
		return nil, ioErr("读取文件信息失败: " + err.Error())
	}
	if fi.IsDir() {
		return nil, paramErr("path 指向目录而非文件: " + rel)
	}
	size := fi.Size()
	// 分页读取首段（limit=maxBytes，避免大文件整读撞控制面 8MB 上限）。
	content := ""
	if size > 0 {
		res, err := ch.CallKernel(ctx, "gate.file_read", map[string]any{
			"path": full, "offset": 0, "limit": maxBytes,
		})
		if err != nil {
			return nil, err
		}
		m, _ := res.(map[string]any)
		if s, ok := m["content"].(string); ok {
			content = s
		}
	}
	truncated := size > int64(len(content))
	content = truncateUTF8(content, maxBytes)
	return map[string]any{
		"root":      root,
		"path":      rel,
		"bytes":     size,
		"truncated": truncated,
		"content":   content,
	}, nil
}

func truncateUTF8(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
