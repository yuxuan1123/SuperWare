// cmd_migrate_rules.go：octctl migrate 的 2.0 schema 字段白名单与结构变换辅助
// （与 cmd_migrate.go 同包；拆分以满足 §12.1 每文件 <500 行）。
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

var (
	migTopAllowed = toSet("backend", "codeDeps", "commands", "concurrency", "conversions",
		"dataChannel", "defaults", "entry", "externalDependencies", "functions", "heartbeat",
		"hotkeys", "id", "kind", "limits", "load_mode", "maintainer", "minHostVersion", "name",
		"nativeLibs", "net", "permissions", "profiles", "providesModels", "python_version",
		"recycle", "requiresCapabilities", "resilience", "schemaVersion", "settingsSchema",
		"spawn", "startup", "tags", "triggers", "type", "ui", "version")
	migPermAllowed = toSet("file_read", "file_write", "network", "execute_command",
		"local_model", "spawn_process", "screen", "mic")
	migProfileAllowed = toSet("entry", "args", "requiresResources", "startTimeoutMs",
		"net", "optional", "desc")
	migModelAllowed = toSet("id", "capability", "backend", "path", "quant", "languages",
		"minVramGB", "coldStartMs", "qualityTier", "default", "fallbacks", "companion",
		"downloadUrl", "downloadSha256")
	migNativeAllowed = toSet("path", "sha256", "optional", "note")
	migExtAllowed    = toSet("id", "kind", "optional", "locate", "backend")
	migConvAllowed   = toSet("from", "to", "method", "requiresCapability", "costMs", "cacheable", "note")
	migFuncAllowed   = toSet("name", "method", "desc")
	migCmdAllowed    = toSet("name", "desc", "method", "params")
	migParamAllowed  = toSet("name", "type", "needs")
	migHotkeyAllowed = toSet("id", "name", "combo", "scope", "method", "action", "params",
		"timeoutMs", "desc", "window")
	migWindowAllowed = toSet("page", "title", "width", "height", "frameless", "singleton")
	migUIAllowed     = toSet("type", "entry", "allowedOrigins", "sandbox", "bridgeMethods")
	migSandboxAllow  = toSet("allowSameOrigin")
)

func toSet(keys ...string) map[string]bool {
	m := make(map[string]bool, len(keys))
	for _, k := range keys {
		m[k] = true
	}
	return m
}

// filterMap 仅保留 allowed 中的键；丢弃的键写迁移注记。
func filterMap(src map[string]any, allowed map[string]bool, prefix string, notes *[]string) map[string]any {
	out := map[string]any{}
	var dropped []string
	for k, v := range src {
		if allowed[k] {
			out[k] = v
		} else {
			dropped = append(dropped, k)
		}
	}
	if len(dropped) > 0 {
		sort.Strings(dropped)
		*notes = append(*notes, fmt.Sprintf("%s 丢弃 1.0/未知字段: %s", prefix, strings.Join(dropped, ", ")))
	}
	return out
}

func filterArrayOfMaps(v any, key string, allowed map[string]bool, notes *[]string) any {
	arr, ok := v.([]any)
	if !ok {
		return v
	}
	out := make([]any, 0, len(arr))
	for i, it := range arr {
		if m, ok := it.(map[string]any); ok {
			out = append(out, filterMap(m, allowed, fmt.Sprintf("%s[%d]", key, i), notes))
		}
	}
	return out
}

func isNonEmptyArray(v any) bool {
	arr, ok := v.([]any)
	return ok && len(arr) > 0
}

// synthCodeDeps 从 requirements.txt 合成 2.0 codeDeps（仅当 1.0 有 dependencies 且无 codeDeps）。
func synthCodeDeps(srcDir string) (map[string]any, error) {
	raw, err := os.ReadFile(filepath.Join(srcDir, "requirements.txt"))
	if err != nil {
		return nil, err
	}
	var deps []any
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if i := strings.Index(line, " #"); i >= 0 {
			line = strings.TrimSpace(line[:i])
		}
		deps = append(deps, line)
	}
	if len(deps) == 0 {
		return nil, fmt.Errorf("requirements.txt 为空")
	}
	cd := map[string]any{
		"runtime": map[string]any{"language": "python", "version": ">=3.11"},
		"deps":    map[string]any{"python": deps},
	}
	if st, err := os.Stat(filepath.Join(srcDir, "start.lock")); err == nil && !st.IsDir() {
		cd["lockfile"] = "start.lock"
	}
	return cd, nil
}

// isAbsLikePath 判断盘符/根/UNC 开头的绝对路径（与 §7.4 发布期规则同口径）。
func isAbsLikePath(p string) bool {
	if len(p) >= 2 && p[1] == ':' && ((p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z')) {
		return true
	}
	return strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\`)
}

// relativizePath 绝对路径 → 相对路径（去盘符/根前缀，反斜杠转正斜杠）。
func relativizePath(p string) string {
	if len(p) >= 2 && p[1] == ':' {
		p = p[2:]
	}
	p = strings.TrimLeft(p, `/\`)
	p = strings.ReplaceAll(p, `\`, "/")
	return p
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func dedupeNotes(notes []string) []string {
	seen := map[string]bool{}
	out := notes[:0]
	for _, n := range notes {
		if seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	return out
}
