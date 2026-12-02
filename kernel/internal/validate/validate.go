// Package validate 实现 §7.4 校验器规则（octctl validate / 内核加载期，同一实现）。
//
// 加载期（内核内嵌，MUST）：JSON Schema 全量校验 → 未知字段拒绝 →
// id 唯一、hotkey combo 查重、functions 名查重、entry 存在、profiles.entry
// 存在、spawn 与 externalDependencies 一致、heartbeat 约束、权限位白名单。
// 发布期（octctl 附加）：绝对路径拒绝、nativeLibs.sha256 必填、凭据启发式、
// busy 静态提示。
package validate

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/qri-io/jsonschema"

	"superware/kernel/internal/models"
	"superware/kernel/internal/watch"
	"superware/kernel/pkg/protocol"
)

// Mode 是校验模式（§7.4：加载期 / 发布期）。
type Mode int

const (
	// ModeLoad 内核加载期规则（§7.4 加载期 MUST）。
	ModeLoad Mode = iota
	// ModeRelease octctl 发布期附加规则（§7.4 发布期）。
	ModeRelease
)

// Issue 是一条校验发现（error 阻断，warning 告警）。
type Issue struct {
	Level string `json:"level"` // error | warning
	Path  string `json:"path"`  // 字段定位（JSON Pointer 风格）
	Msg   string `json:"msg"`
}

// Result 是校验结果。
type Result struct {
	Issues []Issue `json:"issues"`
}

// Add 追加一条发现。
func (r *Result) Add(level, path, msg string) {
	r.Issues = append(r.Issues, Issue{Level: level, Path: path, Msg: msg})
}

// AddError 追加 error 级发现。
func (r *Result) AddError(path, msg string) { r.Add("error", path, msg) }

// AddWarning 追加 warning 级发现。
func (r *Result) AddWarning(path, msg string) { r.Add("warning", path, msg) }

// HasError 是否有 error 级发现。
func (r *Result) HasError() bool {
	for _, i := range r.Issues {
		if i.Level == "error" {
			return true
		}
	}
	return false
}

// Errors 返回 error 级发现。
func (r *Result) Errors() []Issue {
	var out []Issue
	for _, i := range r.Issues {
		if i.Level == "error" {
			out = append(out, i)
		}
	}
	return out
}

// Warnings 返回 warning 级发现。
func (r *Result) Warnings() []Issue {
	var out []Issue
	for _, i := range r.Issues {
		if i.Level == "warning" {
			out = append(out, i)
		}
	}
	return out
}

// manifestDoc 是校验器关心的 manifest 结构子集（§7.2）。
// 未知字段由 JSON Schema additionalProperties:false 拒绝（等价 §7.4
// DisallowUnknownFields），本结构只提取规则所需字段。
type manifestDoc struct {
	Entry string `json:"entry"`
	UI    struct {
		Entry string `json:"entry"`
	} `json:"ui"`
	Functions []struct {
		Name   string `json:"name"`
		Method string `json:"method"`
	} `json:"functions"`
	Hotkeys []struct {
		Combo     string `json:"combo"`
		TimeoutMs int64  `json:"timeoutMs"`
	} `json:"hotkeys"`
	Profiles map[string]struct {
		Entry string `json:"entry"`
	} `json:"profiles"`
	Spawn                []string `json:"spawn"`
	ExternalDependencies []struct {
		ID string `json:"id"`
	} `json:"externalDependencies"`
	ProvidesModels []struct {
		Path string `json:"path"`
	} `json:"providesModels"`
	NativeLibs []struct {
		Path     string `json:"path"`
		Sha256   string `json:"sha256"`
		Optional bool   `json:"optional"`
		Note     string `json:"note"`
	} `json:"nativeLibs"`
	Heartbeat struct {
		IntervalMs int64 `json:"interval_ms"`
		TimeoutMs  int64 `json:"timeout_ms"`
	} `json:"heartbeat"`
	Limits struct {
		RequestTimeoutMs int64 `json:"request_timeout_ms"`
	} `json:"limits"`
	Conversions []struct {
		CostMs int64 `json:"costMs"`
	} `json:"conversions"`
}

var (
	schemaOnce sync.Once
	schemaRS   *jsonschema.Schema
	schemaErr  error
)

// loadSchema 加载 manifest.schema.json（协议包内嵌真源副本，§4.1 工程基线）。
func loadSchema() (*jsonschema.Schema, error) {
	schemaOnce.Do(func() {
		b, err := protocol.SchemaFS.ReadFile("schema/manifest.schema.json")
		if err != nil {
			schemaErr = fmt.Errorf("validate: 读 manifest.schema.json: %w", err)
			return
		}
		schemaRS = &jsonschema.Schema{}
		if err := schemaRS.UnmarshalJSON(b); err != nil {
			schemaErr = fmt.Errorf("validate: 解析 manifest.schema.json: %w", err)
		}
	})
	if schemaErr != nil {
		return nil, schemaErr
	}
	return schemaRS, nil
}

// ValidateDir 读取 dir/manifest.json 并校验（§4.2：插件唯一真源目录结构）。
func ValidateDir(dir string, mode Mode) *Result {
	res := &Result{}
	raw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		res.AddError("/manifest.json", fmt.Sprintf("读取失败: %v", err))
		return res
	}
	return ValidateBytes(dir, raw, mode)
}

// ValidateBytes 校验 manifest 字节流。dir 用于相对路径存在性检查；
// dir 为空时跳过存在性规则（纯结构校验）。
func ValidateBytes(dir string, raw []byte, mode Mode) *Result {
	res := &Result{}
	var doc manifestDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		res.AddError("/", fmt.Sprintf("JSON 解析失败: %v", err))
		return res
	}
	// ① JSON Schema 全量校验（draft 2020-12；未知字段因 additionalProperties:false
	// 被拒，等价 §7.4 DisallowUnknownFields；权限位白名单由 enum 覆盖，§13.2 八位）。
	rs, err := loadSchema()
	if err != nil {
		res.AddError("/", err.Error())
		return res
	}
	validateMu.Lock()
	keyErrs, err := rs.ValidateBytes(context.Background(), raw)
	validateMu.Unlock()
	if err != nil {
		res.AddError("/", fmt.Sprintf("schema 校验失败: %v", err))
		return res
	}
	if len(keyErrs) > 0 {
		for _, ke := range keyErrs {
			path := ke.PropertyPath
			if path == "" {
				path = "/"
			}
			res.AddError(path, ke.Message)
		}
	}
	// ② entry 文件存在（§7.4）。
	if dir != "" && doc.Entry != "" {
		if !fileExists(filepath.Join(dir, filepath.FromSlash(doc.Entry))) {
			res.AddError("/entry", fmt.Sprintf("entry 文件不存在: %s", doc.Entry))
		}
	}
	// ③ profiles.entry 存在（§7.4）。
	for name, p := range doc.Profiles {
		if dir != "" && p.Entry != "" {
			if !fileExists(filepath.Join(dir, filepath.FromSlash(p.Entry))) {
				res.AddError(fmt.Sprintf("/profiles/%s/entry", name),
					fmt.Sprintf("profile %s 的 entry 文件不存在: %s", name, p.Entry))
			}
		}
	}
	// ④ spawn 与 externalDependencies 一致（§7.4：spawn 必须出现在 externalDependencies）。
	extIDs := map[string]bool{}
	for _, e := range doc.ExternalDependencies {
		extIDs[e.ID] = true
	}
	for _, s := range doc.Spawn {
		if !extIDs[s] {
			res.AddError("/spawn", fmt.Sprintf("%q 未在 externalDependencies 中声明（§7.4）", s))
		}
	}
	// ⑤ heartbeat 约束（§7.3：timeout ≥ interval；未声明时按 §6.3 默认 5s/15s）。
	if _, _, err := watch.Heartbeat(doc.Heartbeat.IntervalMs, doc.Heartbeat.TimeoutMs); err != nil {
		res.AddError("/heartbeat", err.Error())
	}
	// ⑥ functions 名查重（§7.4：functions 名查重）。
	seen := map[string]string{}
	for _, f := range doc.Functions {
		for _, field := range []string{"name:" + f.Name, "method:" + f.Method} {
			if prev, ok := seen[field]; ok {
				res.AddError("/functions", fmt.Sprintf("functions 重复: %s 与 %s", field, prev))
			}
			seen[field] = fmt.Sprintf("%s/%s", f.Name, f.Method)
		}
	}
	// ⑦ hotkeys combo 查重（manifest 内，§7.4）。
	seenCombo := map[string]bool{}
	for _, h := range doc.Hotkeys {
		if h.Combo != "" {
			if seenCombo[h.Combo] {
				res.AddError("/hotkeys", fmt.Sprintf("hotkey combo 重复: %s", h.Combo))
			}
			seenCombo[h.Combo] = true
		}
	}
	if mode == ModeRelease {
		applyReleaseRules(res, &doc, raw)
	}
	return res
}

// applyReleaseRules 执行 §7.4 发布期（octctl 附加）规则。
func applyReleaseRules(res *Result, doc *manifestDoc, raw []byte) {
	// ⑧ providesModels.path 与全部路径不得绝对（盘符/根开头即拒绝，§7.4）。
	absRe := regexp.MustCompile(`^([A-Za-z]:[\\/]|[\\/])`)
	checkRel := func(path, jpath string) {
		if absRe.MatchString(path) {
			res.AddError(jpath, fmt.Sprintf("路径不得为绝对路径: %s（§7.4）", path))
		}
	}
	checkRel(doc.Entry, "/entry")
	if doc.UI.Entry != "" {
		checkRel(doc.UI.Entry, "/ui/entry")
	}
	for name, p := range doc.Profiles {
		checkRel(p.Entry, fmt.Sprintf("/profiles/%s/entry", name))
	}
	for i, m := range doc.ProvidesModels {
		// §9.7 归属语义（拍板方案 B）：默认相对 models-root；./ 插件内相对；
		// 绝对/越界拒绝。判定单一来源 = models.ClassifyModelPath（D 段
		// ResolveModelPath 复用同一函数，禁止漂移）。
		if _, err := models.ClassifyModelPath(m.Path); err != nil {
			res.AddError(fmt.Sprintf("/providesModels/%d/path", i), err.Error())
		}
	}
	for i, l := range doc.NativeLibs {
		// env: 前缀是环境变量引用（§7.2 样例 env:ORT_PATH），非绝对路径。
		if !strings.HasPrefix(l.Path, "env:") {
			checkRel(l.Path, fmt.Sprintf("/nativeLibs/%d/path", i))
		}
	}
	// ⑨ nativeLibs.sha256 必填（optional 库例外须显式 "skip" + note 理由，§7.4）。
	for i, l := range doc.NativeLibs {
		if l.Sha256 != "" && l.Sha256 != "skip" {
			continue
		}
		if l.Optional && l.Sha256 == "skip" && l.Note != "" {
			continue
		}
		res.AddError(fmt.Sprintf("/nativeLibs/%d/sha256", i),
			"nativeLibs.sha256 必填；optional 库例外须显式 \"skip\" + note 理由（§7.4）")
	}
	// ⑩ 凭据启发式（§7.4：base64/hex 长串告警人工复核）。
	// 文档外扩展（启发式实现）：≥40 字符的连续 hex/base64 字符序列判为疑似凭据。
	// M4 D 段修正：nativeLibs[].sha256 是发布期强制校验值（规则⑨已强制
	// 64hex 形态），从扫描文本中挖除，避免正当校验值被误报为凭据。
	scanRaw := raw
	for _, l := range doc.NativeLibs {
		if l.Sha256 != "" && l.Sha256 != "skip" {
			scanRaw = bytes.ReplaceAll(scanRaw, []byte(l.Sha256), nil)
		}
	}
	credRe := regexp.MustCompile(`[0-9A-Za-z+/]{40,}`)
	if m := credRe.Find(scanRaw); m != nil {
		res.AddWarning("/", fmt.Sprintf("疑似凭据（长 base64/hex 串），请人工复核: %.24s…", m))
	}
	// ⑪ busy 静态提示（§7.4：检测到长任务特征而未声明 busy 时告警）。
	// 文档外扩展（启发式实现）：§6.5 合规阈值「在途调用超过
	// limits.request_timeout_ms 一半」的静态镜像——hotkeys[].timeoutMs 或
	// conversions[].costMs 超过该阈值即提示实现中使用 sdk.busy。
	reqHalf := doc.Limits.RequestTimeoutMs / 2
	if reqHalf <= 0 {
		reqHalf = 15000 // 默认 30000ms 的一半
	}
	for _, h := range doc.Hotkeys {
		if h.TimeoutMs > reqHalf {
			res.AddWarning("/hotkeys",
				fmt.Sprintf("hotkey timeoutMs(%d) 超过 request_timeout_ms 一半(%d)，长任务实现请使用 sdk.busy（§6.5）", h.TimeoutMs, reqHalf))
		}
	}
	for _, c := range doc.Conversions {
		if c.CostMs > reqHalf {
			res.AddWarning("/conversions",
				fmt.Sprintf("conversion costMs(%d) 超过 request_timeout_ms 一半(%d)，长任务实现请使用 sdk.busy（§6.5）", c.CostMs, reqHalf))
		}
	}
}

// fileExists 判断文件存在且非目录。
func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

// ValidateBatch 批量校验目录列表并做跨插件查重（§7.4：id 唯一、
// hotkey combo 全局查重）。返回 map[dir]*Result；跨插件问题计入冲突方 Result。
func ValidateBatch(dirs []string, mode Mode) map[string]*Result {
	out := map[string]*Result{}
	type idDoc struct {
		ID      string `json:"id"`
		Hotkeys []struct {
			Combo string `json:"combo"`
		} `json:"hotkeys"`
	}
	ids := map[string]string{}    // id → dir
	combos := map[string]string{} // combo → dir
	for _, d := range dirs {
		res := ValidateDir(d, mode)
		if raw, err := os.ReadFile(filepath.Join(d, "manifest.json")); err == nil {
			var m idDoc
			if json.Unmarshal(raw, &m) == nil {
				if prev, ok := ids[m.ID]; ok {
					res.AddError("/id", fmt.Sprintf("插件 id %q 与 %s 冲突（§7.4 id 唯一）", m.ID, prev))
				} else if m.ID != "" {
					ids[m.ID] = d
				}
				for _, h := range m.Hotkeys {
					if h.Combo == "" {
						continue
					}
					if prev, ok := combos[h.Combo]; ok {
						res.AddError("/hotkeys", fmt.Sprintf("hotkey combo %q 与 %s 冲突（§7.4 全局查重）", h.Combo, prev))
					} else {
						combos[h.Combo] = d
					}
				}
			}
		}
		out[d] = res
	}
	return out
}
