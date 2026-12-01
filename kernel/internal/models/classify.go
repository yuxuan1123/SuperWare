package models

import (
	"fmt"
	"path/filepath"
	"strings"
)

// Kind 是模型路径归属（§9.7 末行：只允许相对 models-root 或插件内相对；
// 归属判定为文档外扩展，裁决方案 B——默认相对 models-root，./ 前缀插件内相对，
// 已拍板 2026-12-01，PROBLEMS 登记全文）。
type Kind int

const (
	// KindModelsRoot：无前缀相对路径，相对 §9.7 解析出的 models-root。
	KindModelsRoot Kind = iota
	// KindPluginRelative：./ 或 .\ 开头，插件内相对（插件目录 = manifest 所在目录）。
	KindPluginRelative
	// KindEnvRef：env: 前缀（变量引用）。M4 B 段白名单口径定稿：保留枚举
	// OCT_MODELS_ROOT + 用户设置 env.* 键（系统保留变量黑名单拒绝），
	// 见 ResolveModelPath（PROBLEMS 登记）。
	KindEnvRef
)

// ErrModelPath 是模型路径非法错误（绝对/越界）。
type ErrModelPath struct {
	Path string
	Msg  string
}

func (e *ErrModelPath) Error() string {
	return fmt.Sprintf("模型路径非法: %s（%s）", e.Path, e.Msg)
}

// ClassifyModelPath 判定 providesModels.path 的归属与合法性（§9.7）。
// 单一来源：validate release ⑧ 与 D 段 ResolveModelPath 共用，禁止两处
// 各自实现（拍板补充 ②）。纯字符串判定（不依赖 OS 文件路径语义，Linux CI
// 上对 Windows 盘符路径的判定保持一致）。
//
// 规则（裁决方案 B）：
//   - 盘符（C:\、C:/）、根（\、/）、UNC（\\）→ 绝对，拒绝；
//   - ./ 或 .\ 前缀 → KindPluginRelative（剥前缀后做越界检查）；
//   - env: 前缀 → KindEnvRef（放行，语义待议）；
//   - 其余 → KindModelsRoot；
//   - 越界：按 / 或 \ 分段归一，任一步段深度为负（../ 越出归属根）→ 拒绝；
//     a/../b 归一化后仍在根内 → 合法。
func ClassifyModelPath(p string) (Kind, error) {
	if p == "" {
		return 0, &ErrModelPath{p, "空路径"}
	}
	if strings.HasPrefix(p, "env:") {
		return KindEnvRef, nil
	}
	// 绝对路径：盘符（X: 开头，含驱动器相对形态 X:foo）/ 根 / UNC
	// （Windows 语义，跨平台字符串判定）。
	if len(p) >= 2 && isASCIIAlpha(p[0]) && p[1] == ':' {
		return 0, &ErrModelPath{p, "绝对路径（盘符开头）"}
	}
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, "\\") {
		return 0, &ErrModelPath{p, "绝对路径（根/UNC 开头）"}
	}
	kind := KindModelsRoot
	rest := p
	if strings.HasPrefix(p, "./") || strings.HasPrefix(p, `.\`) {
		kind = KindPluginRelative
		rest = p[2:]
	}
	if err := checkEscape(p, rest); err != nil {
		return 0, err
	}
	return kind, nil
}

// checkEscape 越界检查：段深度不允许为负（../ 越出归属根，§9.7 封闭根）。
func checkEscape(orig, p string) error {
	depth := 0
	for _, seg := range splitPathSegs(p) {
		switch seg {
		case "..":
			depth--
			if depth < 0 {
				return &ErrModelPath{orig, ".. 越出归属根（models-root 或插件目录）"}
			}
		case ".", "":
			// 忽略当前目录与空段（a//b、./ 残余）。
		default:
			depth++
		}
	}
	return nil
}

// splitPathSegs 按 / 与 \ 分段。
func splitPathSegs(p string) []string {
	return strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' })
}

func isASCIIAlpha(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// ErrModelEnvRef：env: 前缀模型路径解析失败（M4 B 段白名单口径，拍板
// 2026-12-01，PROBLEMS 登记）。Denied=true 表示变量名命中系统保留变量
// 黑名单（越权，-32005）；false 表示变量名合法但用户设置未配置该键
// （-32016，提示配置）。
type EnvRefError struct {
	Key    string
	Denied bool
}

func (e *EnvRefError) Error() string {
	if e.Denied {
		return fmt.Sprintf("env:%s 命中系统保留变量黑名单（越权）", e.Key)
	}
	return fmt.Sprintf("env:%s 未授权（用户设置未配置 env.%s）", e.Key, e.Key)
}

// EnvLookup 是 env: 引用白名单查询（值来自用户设置 env.* 键；lifecycle
// 装配注入；models 包不依赖 config 分层）。
type EnvLookup func(key string) (string, bool)

// systemEnvDenylist 系统保留变量黑名单（M4 B 段裁决）：KEY 命中 → 越权
// 拒绝（-32005）。名单 = 系统/会话/供应链面变量，用户设置键不可与这些
// 变量同名（大小写不敏感，Windows 语义）。
var systemEnvDenylist = map[string]bool{
	"PATH": true, "PATHEXT": true,
	"SYSTEMROOT": true, "WINDIR": true, "SYSTEMDRIVE": true,
	"TEMP": true, "TMP": true,
	"APPDATA": true, "LOCALAPPDATA": true, "ALLUSERSPROFILE": true,
	"PROGRAMDATA": true, "USERPROFILE": true,
	"HOMEDRIVE": true, "HOMEPATH": true,
	"PROGRAMFILES": true, "PROGRAMFILES(X86)": true, "COMMONPROGRAMFILES": true,
	"COMSPEC": true, "OS": true, "PROCESSOR_ARCHITECTURE": true,
	"NUMBER_OF_PROCESSORS": true, "COMPUTERNAME": true, "USERNAME": true,
	"USERDOMAIN": true, "LOGONSERVER": true,
	"HOME": true, "SHELL": true, "PWD": true, "OLDPWD": true, "USER": true,
	"LD_LIBRARY_PATH": true, "DYLD_LIBRARY_PATH": true,
	"PS1": true, "TERM": true, "LANG": true, "LANGUAGE": true,
	"PIP_INDEX_URL": true, "NPM_CONFIG_REGISTRY": true, "GOPROXY": true,
}

// ResolveModelPath 把 providesModels.path 解析为绝对路径（§9.7 归属语义）。
// 归属判定复用 ClassifyModelPath（拍板补充 ①：单一来源，禁止两处各自实现）：
//   - KindModelsRoot → models-root 下相对（root.Dir + path）；
//   - KindPluginRelative → 插件内相对（pluginDir + path[2:]，插件目录 =
//     manifest 所在目录，打包后子目录以 manifest 为准）；
//   - KindEnvRef → env:KEY/subpath 展开（M4 B 段白名单口径）：
//     KEY = OCT_MODELS_ROOT → models-root 四级解析最终值（root.Dir，
//     单一来源，不读进程环境变量原值——拍板）；其余查 env 白名单
//     （用户设置 env.* 键）；命中系统保留黑名单 → EnvRefError{Denied:true}；
//     未配置 → EnvRefError{Denied:false}。展开值 = 用户授权的路径根，
//     可为绝对路径；subpath 越界（.. 逃出展开根）仍拒绝。
//
// ClassifyModelPath 已保证越界拒绝，Join 不会再逃出归属根；仍以 Join 结果
// 前缀校验兜底（防御性，§9.7 封闭根）。
func ResolveModelPath(root Root, pluginDir, path string, env EnvLookup) (string, error) {
	kind, err := ClassifyModelPath(path)
	if err != nil {
		return "", err
	}
	base, rel := root.Dir, path
	switch kind {
	case KindModelsRoot:
		// root.Dir + path
	case KindPluginRelative:
		base, rel = pluginDir, path[2:]
	case KindEnvRef:
		key, sub := splitEnvRef(path[4:])
		switch {
		case key == "":
			return "", &EnvRefError{Key: key, Denied: true}
		case strings.EqualFold(key, "OCT_MODELS_ROOT"):
			// 保留枚举：models-root 四级解析最终值（单一来源，拍板）。
			base, rel = root.Dir, sub
			if err := checkEscape(sub, sub); err != nil {
				return "", err
			}
		case systemEnvDenylist[strings.ToUpper(key)]:
			return "", &EnvRefError{Key: key, Denied: true}
		default:
			if env == nil {
				return "", &EnvRefError{Key: key}
			}
			val, ok := env(key)
			if !ok || val == "" {
				return "", &EnvRefError{Key: key}
			}
			if err := checkEscape(sub, sub); err != nil {
				return "", err
			}
			base, rel = val, sub
		}
	}
	full := filepath.Join(base, rel)
	// 防御性兜底：归一化后仍须在根内（§9.7 封闭根）。
	if !strings.HasPrefix(full, base+string(filepath.Separator)) && full != base {
		return "", &ErrModelPath{path, "解析结果逃出归属根（防御性拦截）"}
	}
	return full, nil
}

// splitEnvRef 拆 env:KEY/subpath（KEY 与 sub 按首个 / 或 \ 分界）。
func splitEnvRef(spec string) (key, sub string) {
	if i := strings.IndexAny(spec, "/\\"); i >= 0 {
		return spec[:i], spec[i+1:]
	}
	return spec, ""
}
