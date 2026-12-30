// mdeditor：Monaco Markdown 编辑器 app 插件（§16.1，M5 段 D 迁移）。
//
// 方法：
//
//	state   {} → {root, recent[]}
//	setroot {dir} → {ok, root}（切换并记忆根目录，最近列表上限 10）
//	list    {} → {root, files:[{path,title,size,mtime,words}], truncated}
//	read    {path, offset?, limit?, dest?} → {path, size, offset, content, nextOffset, done}
//	        ≤16MB 走控制面分页（gate.file_read）；>16MB 走数据面流：插件开流
//	        （OpenStream）并 Emit "mdeditor.stream" {streamId,hostPipe,path:dest,bytes}，
//	        宿主消费端连 hostPipe 落临时文件校验字节后 rename；控制面只回元数据。
//	write   {path, content, offset?, final?} → {ok, path, bytes, size}
//	        >16MB 走宿主主动开流（$/stream.open kind="mdeditor.write:<bytes>:<b64url(rel)>"）
//	        写面：宿主推帧 → 插件 OnStream 落 <target>.oct-tmp 校验字节后原子 rename。
//	        （小文件仍走控制面分块；权限检查仍经 gate.file_write、读经 gate.file_exists）
//
//
// 安全与语义：
//   - root 必须是绝对路径（拒绝 UNC / 盘符根 / ..）；相对路径拒绝 .. / 盘符 /
//     根 / UNC，解析后必须仍在 root 内（filepath.Rel 复核）；
//   - list 递归扫描 .md/.markdown，深度 ≤8、条目 ≤5000，跳过隐藏目录与符号链接；
//   - read 经 gate.file_read 分页读取（声明 file_read），默认 512KB/页、硬上限
//     4MB/页，大文件由 UI 按 nextOffset 续读（控制面分页；数据面留待宿主消费端落地）；
//   - write 原子写：先写同目录临时文件 <target>.oct-tmp（经 gate.file_write，
//     支持 offset 分块追加），全部写完再 os.Rename 覆盖目标；任何一步失败不碰
//     目标文件（声明 file_write）。
package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	sdk "superware/sdk/go"
)

const (
	defaultReadLimit = 512 * 1024
	hardReadLimit    = 4 * 1024 * 1024
	maxListDepth     = 8
	maxListEntries   = 5000
	maxRecent        = 10
	// streamThreshold：文件大小超过 16MB 走 §3.5 数据面流；≤16MB 保留控制面
	// 分页路径（M6 B1；阈值口径见 PLAN-M6）。
	streamThreshold = 16 * 1024 * 1024
	streamChunk     = 512 * 1024
	// writeKindPrefix：宿主主动开流写大文件时 $/stream.open 的 kind 前缀
	// （mdeditor.write:<bytes>:<base64url(relPath)>）。
	writeKindPrefix = "mdeditor.write:"
	maxStreamBytes  = 1 << 30 // 1GB 上限（防异常声明）
)

// chanRef：OnStream 回调不携带 Channel，由 OnReady 捕获（M6 B1）。
var chanRef atomic.Pointer[sdk.Channel]

func paramErr(msg string) *sdk.Error {
	return &sdk.Error{Code: -32602, Message: msg, Data: &sdk.ErrorData{Diag: "E_INVALID_PARAMS"}}
}

func ioErr(msg string) *sdk.Error {
	return &sdk.Error{Code: -32010, Message: msg, Data: &sdk.ErrorData{Diag: "E_IO"}}
}

func main() {
	sdk.Main(map[string]sdk.Handler{
		"state":   handleState,
		"setroot": handleSetRoot,
		"list":    handleList,
		"read":    handleRead,
		"write":   handleWrite,
	}, sdk.MainOpts{
		OnReady: func(ch *sdk.Channel) { chanRef.Store(ch) },
		OnStream: func(st *sdk.Stream) {
			go handleWriteStream(st)
		},
	})
}

// ── 路径校验 ─────────────────────────────────────────────────────

func cleanRoot(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", paramErr("目录必填（绝对路径）")
	}
	if strings.ContainsRune(raw, 0) {
		return "", paramErr("目录含非法字符 NUL")
	}
	if strings.HasPrefix(raw, `\\`) || strings.HasPrefix(raw, "//") {
		return "", paramErr("不接受 UNC 路径（\\\\server\\share）")
	}
	if hasDotDotSegment(raw) {
		return "", paramErr("目录不允许包含 .. 路径段")
	}
	if !filepath.IsAbs(raw) {
		return "", paramErr("目录必须为绝对路径")
	}
	abs := filepath.Clean(raw)
	vol := filepath.VolumeName(abs)
	rest := strings.TrimPrefix(abs, vol)
	if rest == "" || rest == `\` || rest == "/" {
		return "", paramErr("不能把盘符根或文件系统根作为根目录（如 C:\\）")
	}
	return abs, nil
}

func cleanRel(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", paramErr("path 必填（相对根目录的路径）")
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
		return "", paramErr("path 必须是相对根目录的路径（不接受根/绝对路径）")
	}
	if hasDotDotSegment(raw) {
		return "", paramErr("path 不允许包含 ..（越界）")
	}
	clean := path.Clean(strings.ReplaceAll(raw, `\`, "/"))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", paramErr("path 非法或越界")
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

func joinInside(root, rel string) (string, error) {
	full := filepath.Join(root, filepath.FromSlash(rel))
	r, err := filepath.Rel(root, full)
	if err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return "", paramErr("路径越界：解析结果不在根目录内")
	}
	return full, nil
}

// ── 状态持久化（OCT_PLUGIN_DATA/mdeditor_state.json） ───────────

type stateData struct {
	Root   string   `json:"root"`
	Recent []string `json:"recent"`
}

func statePath(ch *sdk.Channel) string {
	return filepath.Join(ch.DataDir(), "mdeditor_state.json")
}

func loadState(ch *sdk.Channel) stateData {
	var st stateData
	b, err := os.ReadFile(statePath(ch))
	if err == nil {
		_ = json.Unmarshal(b, &st)
	}
	if st.Recent == nil {
		st.Recent = []string{}
	}
	if st.Root != "" {
		if r, err := cleanRoot(st.Root); err == nil {
			st.Root = r
		} else {
			st.Root = ""
		}
	}
	return st
}

func saveState(ch *sdk.Channel, st stateData) error {
	if st.Recent == nil {
		st.Recent = []string{}
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	dir := ch.DataDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp := statePath(ch) + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, statePath(ch))
}

func pushRecent(list []string, dir string) []string {
	out := []string{dir}
	for _, d := range list {
		if d != dir && len(out) < maxRecent {
			out = append(out, d)
		}
	}
	return out
}

// ── state / setroot ──────────────────────────────────────────────

func handleState(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	st := loadState(ch)
	return map[string]any{"root": st.Root, "recent": st.Recent}, nil
}

func handleSetRoot(params json.RawMessage, ch *sdk.Channel) (any, error) {
	var q struct {
		Dir string `json:"dir"`
	}
	if err := json.Unmarshal(params, &q); err != nil {
		return nil, paramErr("setroot 参数非法: " + err.Error())
	}
	dir, err := cleanRoot(q.Dir)
	if err != nil {
		return nil, err
	}
	fi, err := os.Stat(dir)
	if err != nil {
		return nil, ioErr("目录不存在或不可读: " + dir)
	}
	if !fi.IsDir() {
		return nil, paramErr("不是目录: " + dir)
	}
	st := loadState(ch)
	st.Root = dir
	st.Recent = pushRecent(st.Recent, dir)
	if err := saveState(ch, st); err != nil {
		return nil, ioErr("保存状态失败: " + err.Error())
	}
	return map[string]any{"ok": true, "root": dir, "recent": st.Recent}, nil
}

// ── list ─────────────────────────────────────────────────────────

type mdFile struct {
	Path  string `json:"path"`
	Title string `json:"title"`
	Size  int64  `json:"size"`
	Mtime string `json:"mtime"`
	Words int    `json:"words"`
}

func handleList(_ json.RawMessage, ch *sdk.Channel) (any, error) {
	st := loadState(ch)
	if st.Root == "" {
		return map[string]any{"root": "", "files": []mdFile{}, "truncated": false}, nil
	}
	files := []mdFile{}
	truncated := false
	var walk func(dir, rel string, depth int)
	walk = func(dir, rel string, depth int) {
		if depth > maxListDepth || len(files) >= maxListEntries {
			truncated = true
			return
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			if len(files) >= maxListEntries {
				truncated = true
				return
			}
			if e.Type()&os.ModeSymlink != 0 {
				continue
			}
			name := e.Name()
			childRel := name
			if rel != "" {
				childRel = rel + "/" + name
			}
			if e.IsDir() {
				if strings.HasPrefix(name, ".") || name == "node_modules" {
					continue
				}
				walk(filepath.Join(dir, name), childRel, depth+1)
				continue
			}
			ext := strings.ToLower(filepath.Ext(name))
			if ext != ".md" && ext != ".markdown" {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			files = append(files, mdFile{
				Path:  childRel,
				Title: strings.TrimSuffix(name, filepath.Ext(name)),
				Size:  info.Size(),
				Mtime: info.ModTime().Format(time.RFC3339),
				Words: countWordsApprox(filepath.Join(dir, name), info.Size()),
			})
		}
	}
	walk(st.Root, "", 0)
	sort.SliceStable(files, func(i, j int) bool {
		return strings.ToLower(files[i].Path) < strings.ToLower(files[j].Path)
	})
	return map[string]any{"root": st.Root, "files": files, "truncated": truncated}, nil
}

// countWordsApprox 统计字数（CJK 按字计，其余按空白分词；仅用于列表展示，
// 超过 1MB 的文件不做全文统计以免拖慢扫描）。
func countWordsApprox(full string, size int64) int {
	if size <= 0 || size > 1024*1024 {
		return 0
	}
	b, err := os.ReadFile(full)
	if err != nil {
		return 0
	}
	n := 0
	inWord := false
	for _, r := range string(b) {
		if unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) ||
			unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r) {
			n++
			inWord = false
			continue
		}
		if unicode.IsSpace(r) {
			inWord = false
			continue
		}
		if !inWord {
			n++
			inWord = true
		}
	}
	return n
}

// ── read ─────────────────────────────────────────────────────────

func handleRead(params json.RawMessage, ch *sdk.Channel) (any, error) {
	var q struct {
		Path   string `json:"path"`
		Offset int64  `json:"offset"`
		Limit  int64  `json:"limit"`
		Dest   string `json:"dest"`
	}
	if err := json.Unmarshal(params, &q); err != nil {
		return nil, paramErr("read 参数非法: " + err.Error())
	}
	st := loadState(ch)
	if st.Root == "" {
		return nil, paramErr("尚未设置根目录（先调用 setroot）")
	}
	rel, err := cleanRel(q.Path)
	if err != nil {
		return nil, err
	}
	full, err := joinInside(st.Root, rel)
	if err != nil {
		return nil, err
	}
	if q.Offset < 0 {
		return nil, paramErr("offset 不能为负")
	}
	limit := q.Limit
	if limit <= 0 {
		limit = defaultReadLimit
	}
	if limit > hardReadLimit {
		limit = hardReadLimit
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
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
	if q.Offset > size {
		return nil, paramErr("offset 超出文件大小（" + strconv.FormatInt(size, 10) + "）")
	}
	// M6 B1：大文件（>16MB）改走数据面流，控制面响应只携带元数据。
	if size > streamThreshold {
		return readViaStream(ch, rel, full, size, q.Offset, q.Dest)
	}
	content := ""
	if q.Offset < size {
		res, err := ch.CallKernel(ctx, "gate.file_read", map[string]any{
			"path": full, "offset": q.Offset, "limit": limit,
		})
		if err != nil {
			return nil, err
		}
		m, _ := res.(map[string]any)
		if s, ok := m["content"].(string); ok {
			content = s
		}
	}
	next := q.Offset + int64(len(content))
	return map[string]any{
		"path":       rel,
		"size":       size,
		"offset":     q.Offset,
		"content":    content,
		"nextOffset": next,
		"done":       next >= size,
		"truncated":  next < size,
	}, nil
}

// ── write（原子写：tmp + rename，支持 offset 分块） ──────────────

func handleWrite(params json.RawMessage, ch *sdk.Channel) (any, error) {
	var q struct {
		Path    string `json:"path"`
		Content string `json:"content"`
		Offset  int64  `json:"offset"`
		Final   *bool  `json:"final"`
	}
	if err := json.Unmarshal(params, &q); err != nil {
		return nil, paramErr("write 参数非法: " + err.Error())
	}
	st := loadState(ch)
	if st.Root == "" {
		return nil, paramErr("尚未设置根目录（先调用 setroot）")
	}
	rel, err := cleanRel(q.Path)
	if err != nil {
		return nil, err
	}
	full, err := joinInside(st.Root, rel)
	if err != nil {
		return nil, err
	}
	if q.Offset < 0 {
		return nil, paramErr("offset 不能为负")
	}
	if fi, err := os.Stat(full); err == nil && fi.IsDir() {
		return nil, paramErr("path 指向目录，不能写入: " + rel)
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return nil, ioErr("创建父目录失败: " + err.Error())
	}
	tmp := full + ".oct-tmp"
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var werr error
	if q.Offset == 0 {
		werr = ch.Gate().WriteFile(ctx, tmp, q.Content)
	} else {
		_, werr = ch.CallKernel(ctx, "gate.file_write", map[string]any{
			"path": tmp, "content": q.Content, "offset": q.Offset,
		})
	}
	if werr != nil {
		return nil, werr
	}
	final := q.Final == nil || *q.Final
	written := q.Offset + int64(len(q.Content))
	if !final {
		return map[string]any{"ok": true, "path": rel, "bytes": written, "done": false}, nil
	}
	if err := os.Rename(tmp, full); err != nil {
		_ = os.Remove(tmp)
		return nil, ioErr("原子替换失败（目标保持原样）: " + err.Error())
	}
	fi, err := os.Stat(full)
	if err != nil {
		return nil, ioErr("写入后读取文件信息失败: " + err.Error())
	}
	return map[string]any{"ok": true, "path": rel, "bytes": written, "size": fi.Size(), "done": true}, nil
}

// ── 数据面流（M6 B1） ───────────────────────────────────────────

// readViaStream：大文件读方向（插件 OpenStream → Emit "mdeditor.stream" →
// 宿主消费端连 hostPipe 落盘）。权限已由 handleRead 的 gate.file_exists 检查
// （即使文件不存在也先 Check file_read）；dest 为宿主落盘目标路径。
func readViaStream(ch *sdk.Channel, rel, full string, size, offset int64, dest string) (any, error) {
	if offset != 0 {
		return nil, paramErr("大文件（>16MB）数据面流只支持 offset=0 整文件读取")
	}
	dest = strings.TrimSpace(dest)
	if dest == "" {
		return nil, paramErr("文件超过 16MB，需经数据面流读取：请提供 dest（宿主落盘绝对路径）")
	}
	if strings.ContainsRune(dest, 0) {
		return nil, paramErr("dest 含非法字符 NUL")
	}
	if strings.HasPrefix(dest, `\\`) || strings.HasPrefix(dest, "//") {
		return nil, paramErr("dest 不接受 UNC 路径")
	}
	if !filepath.IsAbs(dest) {
		return nil, paramErr("dest 必须为绝对路径")
	}
	dest = filepath.Clean(dest)
	if fi, err := os.Stat(dest); err == nil && fi.IsDir() {
		return nil, paramErr("dest 指向目录: " + dest)
	}
	f, err := os.Open(full)
	if err != nil {
		return nil, ioErr("打开文件失败: " + err.Error())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	st, hostPipe, err := ch.OpenStream(ctx, "mdeditor.read")
	if err != nil {
		_ = f.Close()
		return nil, ioErr("数据面开流失败: " + err.Error())
	}
	evt := map[string]any{
		"streamId": st.ID,
		"hostPipe": hostPipe,
		"path":     dest,
		"bytes":    size,
	}
	if err := ch.Emit("mdeditor.stream", evt); err != nil {
		_ = st.Close()
		_ = f.Close()
		return nil, ioErr("数据面流事件发送失败: " + err.Error())
	}
	go streamFileTo(st, f, size)
	return map[string]any{
		"path":       rel,
		"size":       size,
		"offset":     0,
		"content":    "", // 控制面不携带大 payload（M6 B1 判据）
		"nextOffset": size,
		"done":       true,
		"via":        "stream",
		"streamId":   st.ID,
		"bytes":      size,
		"dest":       dest,
	}, nil
}

// streamFileTo 后台把文件字节分帧写入插件侧流；任何错误/短读只关闭流（宿主
// 消费端校验字节数不符即丢弃临时文件、不覆盖目标）。
func streamFileTo(st *sdk.Stream, f *os.File, size int64) {
	defer st.Close()
	defer f.Close()
	chunk := int64(streamChunk)
	if st.MaxFrameBytes > 0 && chunk > st.MaxFrameBytes {
		chunk = st.MaxFrameBytes
	}
	buf := make([]byte, chunk)
	var sent int64
	for sent < size {
		n := chunk
		if rem := size - sent; rem < n {
			n = rem
		}
		rn, err := f.Read(buf[:n])
		if rn > 0 {
			if werr := st.Write(buf[:rn]); werr != nil {
				return
			}
			sent += int64(rn)
		}
		if err != nil {
			return
		}
	}
}

// handleWriteStream：大文件写方向（宿主 $/stream.open 主动开流 → 插件落
// 临时文件 → 校验字节数后原子 rename）。kind 携带目标相对路径与期望字节数：
//
//	mdeditor.write:<bytes>:<base64url(relPath)>
//
// 权限仍经 gate.file_write（对临时文件空写创建 + Check）；流中断/字节数不符
// 删除临时文件，目标文件保持原样。
func handleWriteStream(st *sdk.Stream) {
	ch := chanRef.Load()
	if ch == nil {
		_ = st.Close()
		return
	}
	if !strings.HasPrefix(st.Kind, writeKindPrefix) {
		_ = st.Close()
		return
	}
	rest := strings.TrimPrefix(st.Kind, writeKindPrefix)
	parts := strings.SplitN(rest, ":", 2)
	if len(parts) != 2 {
		_ = st.Close()
		return
	}
	rel := ""
	fail := func(msg string) {
		_ = st.Close()
		_ = ch.Emit("mdeditor.write.done", map[string]any{"path": rel, "ok": false, "error": msg})
	}
	wantBytes, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || wantBytes <= 0 || wantBytes > maxStreamBytes {
		fail("kind 期望字节数非法")
		return
	}
	rawRel, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		fail("kind 路径编码非法")
		return
	}
	cleanRelPath, err := cleanRel(string(rawRel))
	if err != nil {
		fail("路径非法: " + err.Error())
		return
	}
	rel = cleanRelPath
	state := loadState(ch)
	if state.Root == "" {
		fail("尚未设置根目录")
		return
	}
	full, err := joinInside(state.Root, rel)
	if err != nil {
		fail(err.Error())
		return
	}
	if fi, serr := os.Stat(full); serr == nil && fi.IsDir() {
		fail("目标是目录，不能写入")
		return
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		fail("创建父目录失败: " + err.Error())
		return
	}
	tmp := full + ".oct-tmp"
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// 权限检查 + 创建临时文件（gate.file_write 的 Check file_write 语义不变）。
	if err := ch.Gate().WriteFile(ctx, tmp, ""); err != nil {
		fail("权限或临时文件创建失败: " + err.Error())
		return
	}
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		_ = os.Remove(tmp)
		fail("打开临时文件失败: " + err.Error())
		return
	}
	var total int64
	abort := func(msg string) {
		_ = f.Close()
		_ = os.Remove(tmp)
		fail(msg)
	}
	for {
		payload, rerr := st.Read()
		if rerr != nil {
			break // EOF/断流：由字节数校验裁定
		}
		if total+int64(len(payload)) > wantBytes {
			abort("写入字节数超出声明")
			return
		}
		if _, werr := f.Write(payload); werr != nil {
			abort("写临时文件失败: " + werr.Error())
			return
		}
		total += int64(len(payload))
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		fail("关闭临时文件失败: " + err.Error())
		return
	}
	if total != wantBytes {
		_ = os.Remove(tmp)
		fail("字节数不符（期望 " + strconv.FormatInt(wantBytes, 10) + "，实际 " + strconv.FormatInt(total, 10) + "），目标未覆盖")
		return
	}
	if err := os.Rename(tmp, full); err != nil {
		_ = os.Remove(tmp)
		fail("原子替换失败: " + err.Error())
		return
	}
	_ = st.Close()
	_ = ch.Emit("mdeditor.write.done", map[string]any{"path": rel, "bytes": total, "ok": true})
}
