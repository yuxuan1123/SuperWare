// static.go：§6.9 静态服务（与 WS 同端口）。
//
// 路由（文档外扩展：具体路径前缀按 §6.9 落地）：
//   - /res/*           → <root>/resources/*（共享主题/图标）
//   - /plugin/<id>/*   → <root>/plugins/<id>/ui/*（iframe 静态页；
//                        disabled 插件返回占位页，不隐式启动进程）
//   - /favicon.ico     → <root>/resources/logo/favicon.ico（避免 404 噪音）
//
// 目录穿越防护：path.Clean 规范化后校验仍在目标根内（.. 逃逸 → 404）。
// 加载 UI 不隐式启动进程（§6.9：启动路径只在 plugin.start，本 handler 只读文件）。
package ipc

import (
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// staticHandler 是 §6.9 静态服务的根 handler。
func (s *Server) staticHandler(w http.ResponseWriter, r *http.Request) {
	up := path.Clean(r.URL.Path) // URL 语义规范化（去 ..//）
	var base string
	var rest string
	switch {
	case up == "/favicon.ico":
		s.serveFile(w, r, filepath.Join(s.root, "resources", "logo", "favicon.ico"))
		return
	case up == "/res" || strings.HasPrefix(up, "/res/"):
		base = filepath.Join(s.root, "resources")
		rest = strings.TrimPrefix(up, "/res")
		// M4 A 段（插件页字体 CORS 修复）：插件 UI 运行在 sandbox iframe
		//（origin null），加载 /res/* 共享资产（字体/图标/主题）需
		// CORS 放行，否则浏览器拦截字体请求（§6.9 静态服务）。
		w.Header().Set("Access-Control-Allow-Origin", "*")
	case up == "/plugin" || strings.HasPrefix(up, "/plugin/"):
		id, sub, ok := splitPluginPath(up)
		if !ok {
			http.NotFound(w, r)
			return
		}
		// disabled 插件返回占位页（§6.9；不隐式启动进程）。
		if s.pluginDisabled(id) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(disabledPage(id)))
			return
		}
		base = filepath.Join(s.root, "plugins", id, "ui")
		// sub 去掉 /ui 前缀（/plugin/<id>/ui/* → <ui 根>/*）；无 /ui 前缀
		// 的路径（如 /plugin/<id>/index.html）也直接接在 ui 根下（宽容解析）。
		rest = strings.TrimPrefix(sub, "/ui")
	default:
		http.NotFound(w, r)
		return
	}
	if rest == "" {
		rest = "/index.html"
	}
	s.serveFile(w, r, safeJoin(base, rest))
}

// splitPluginPath 解析 /plugin/<id>/<sub...>；sub 可为空（回 index.html）。
func splitPluginPath(up string) (id, sub string, ok bool) {
	if up == "/plugin" {
		return "", "", false
	}
	rest := strings.TrimPrefix(up, "/plugin/")
	if rest == "" {
		return "", "", false
	}
	i := strings.IndexByte(rest, '/')
	if i < 0 {
		return rest, "", true
	}
	return rest[:i], rest[i:], true
}

// pluginDisabled 查 registry 状态（经 manager；无 manager 时视为未禁用）。
func (s *Server) pluginDisabled(id string) bool {
	if s.mgr == nil {
		return false
	}
	for _, p := range s.mgr.List() {
		if string(p.ID) == id {
			return p.State == "disabled"
		}
	}
	return false
}

// safeJoin 目录穿越防护：join 后 Clean 并校验前缀。
func safeJoin(base, sub string) string {
	full := filepath.Clean(filepath.Join(base, sub))
	rel, err := filepath.Rel(base, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	return full
}

// serveFile 读文件 + MIME 表（未知类型 octet-stream）。
func (s *Server) serveFile(w http.ResponseWriter, r *http.Request, file string) {
	if file == "" {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(file)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", mimeByExt(file))
	http.ServeContent(w, r, st.Name(), st.ModTime(), f)
}

// mimeByExt 静态资产 MIME 表（§12 资源类型；缺省 octet-stream）。
func mimeByExt(file string) string {
	switch strings.ToLower(filepath.Ext(file)) {
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".ico":
		return "image/x-icon"
	case ".css":
		return "text/css; charset=utf-8"
	case ".js":
		return "text/javascript; charset=utf-8"
	case ".mjs":
		return "text/javascript; charset=utf-8"
	case ".json":
		return "application/json"
	case ".html", ".htm":
		return "text/html; charset=utf-8"
	case ".woff2":
		return "font/woff2"
	case ".woff":
		return "font/woff"
	case ".ttf":
		return "font/ttf"
	default:
		return "application/octet-stream"
	}
}

// disabledPage 是 disabled 插件 UI 的占位页（§6.9）。
func disabledPage(id string) string {
	return fmt.Sprintf(`<!doctype html><html><head><meta charset="utf-8"><title>%s</title></head>`+
		`<body style="font-family:sans-serif;display:grid;place-items:center;height:100vh;margin:0;background:#f3ecdd;color:#5c564c">`+
		`<div>插件 %s 已禁用</div></body></html>`, id, id)
}
