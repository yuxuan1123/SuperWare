// tokengen：设计令牌生成器（设计文档 §12.8/§4.1；M2 D 段）。
//
// 从 schema/ui-tokens.json 单源生成：
//
//	ui/src/design/tokens.ts    宿主 TS 常量（与 CSS 变量同名同值）
//	resources/theme/plugin.css 插件页 CSS（:root 变量 + §12.10 组件类；
//	                           §12.1：仓库根 resources/，经内核 /res/* 暴露）
//
// 校验（check/all 均执行）：
//   - primitive/semantic 全表覆盖（semantic 与 §12.8 色彩表双向一致）；
//   - component 值中的 --token 引用必须存在于 primitive/semantic 变量集，
//     缺失即失败（M2 D 段约束②：引用存在性校验）；
//   - component 层禁止色值字面量（#hex / rgb / rgba / hsl——就近映射只经
//     semantic，M2 D 段约束①）。
//
// 幂等：输出无时间戳、排序稳定（字母序/数值序）；just gen 后 git diff
// --exit-code 干净（M2 D 段约束②）。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// ---------------------------------------------------------------------------
// 模型

type ThemePair struct {
	Light string `json:"light"`
	Dark  string `json:"dark"`
}

type Tokens struct {
	Version   int                        `json:"version"`
	Primitive map[string]json.RawMessage `json:"primitive"`
	Semantic  map[string]ThemePair       `json:"semantic"`
	Component map[string]Component       `json:"component"`
}

type Component struct {
	Base     map[string]string            `json:"base"`
	Variants map[string]map[string]string `json:"variants"`
	States   map[string]map[string]string `json:"states"`
}

// semanticNames：§12.8 色彩表 14 枚（JSON 键 → CSS 变量名）。双向校验全表覆盖。
var semanticNames = map[string]string{
	"paper": "paper", "paper2": "paper-2", "ink": "ink", "inkSoft": "ink-soft",
	"inkFaint": "ink-faint", "cinnabar": "cinnabar", "cinnabarSoft": "cinnabar-soft",
	"celadon": "celadon", "gold": "gold", "line": "line", "cardLine": "card-line",
	"card": "card", "code": "code", "shadow": "shadow",
}

// primitive 组：JSON 键 → CSS 变量前缀；fontSerif/fontMono 为字符串组。
var primPrefix = map[string]string{
	"fontSizes":      "fs",
	"letterSpacings": "ls",
	"spaces":         "sp",
	"radii":          "rd",
	"motion":         "motion",
	"z":              "z",
}

// pseudoStates：状态键 → 生成 CSS 伪类选择器（其余状态生成 .is-* 修饰类）。
var pseudoStates = map[string]bool{
	"hover": true, "active": true, "focus": true,
	"focus-within": true, "disabled": true, "checked": true,
}

// extraCSS：组件附件规则（伪元素/@keyframes/@media 等非声明块，按组件输出）。
var extraCSS = map[string][]string{
	"tag": {`.tag::before { content:''; width:6px; height:6px; border-radius:var(--rd-999); background:currentColor; }`},
	"progressbar": {
		`@keyframes oct-slide { from { background-position:0 0 } to { background-position:16px 0 } }`,
	},
	"spinner": {`@keyframes oct-spin { to { transform:rotate(360deg) } }`},
	"grid":    {`@media (max-width:900px) { .grid { grid-template-columns:1fr } }`},
}

// ---------------------------------------------------------------------------
// 加载与校验

var refRe = regexp.MustCompile(`--[\w-]+`)
var colorRe = regexp.MustCompile(`(?i)#[0-9a-f]{3,8}\b|rgba?\(|hsla?\(`)

func load(path string) (*Tokens, map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	var t Tokens
	if err := json.Unmarshal(data, &t); err != nil {
		return nil, nil, fmt.Errorf("ui-tokens.json 解析失败: %w", err)
	}
	primVars, err := loadPrimitive(t.Primitive)
	if err != nil {
		return nil, nil, err
	}
	return &t, primVars, nil
}

// loadPrimitive：把 primitive 原始结构摊平为 CSS 变量表（--fs-12 等）。
func loadPrimitive(raw map[string]json.RawMessage) (map[string]string, error) {
	vars := map[string]string{}
	for key, val := range raw {
		switch {
		case key == "fontSerif" || key == "fontMono":
			var s string
			if err := json.Unmarshal(val, &s); err != nil {
				return nil, fmt.Errorf("primitive.%s 非字符串: %w", key, err)
			}
			vars[fontVarName(key)] = s
		default:
			prefix, ok := primPrefix[key]
			if !ok {
				return nil, fmt.Errorf("primitive 未知组 %q", key)
			}
			var m map[string]string
			if err := json.Unmarshal(val, &m); err != nil {
				return nil, fmt.Errorf("primitive.%s 非阶值对象: %w", key, err)
			}
			for k, v := range m {
				vars[prefix+"-"+k] = v
			}
		}
	}
	return vars, nil
}

// camelKebab：camelCase → kebab-case。
func camelKebab(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= 'A' && r <= 'Z' {
			b.WriteByte('-')
			b.WriteByte(byte(r) + 32)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// fontVarName：fontSerif → font-serif，fontMono → font-mono。
func fontVarName(key string) string {
	switch key {
	case "fontSerif":
		return "font-serif"
	case "fontMono":
		return "font-mono"
	}
	return key
}

// validate：全表覆盖 + 引用存在性 + component 禁色值。
func validate(t *Tokens, primVars map[string]string) error {
	if t.Version != 1 {
		return fmt.Errorf("ui-tokens.json version 必须为 1，当前 %d", t.Version)
	}
	// semantic 全表双向覆盖（§12.8 色彩 14 枚）。
	if len(t.Semantic) != len(semanticNames) {
		return fmt.Errorf("semantic 表与 §12.8 不一致：文件 %d 枚，规格 %d 枚", len(t.Semantic), len(semanticNames))
	}
	for k, cssName := range semanticNames {
		if _, ok := t.Semantic[k]; !ok {
			return fmt.Errorf("semantic 缺 %q（§12.8 全表必含）", k)
		}
		if _, ok := t.Semantic[cssName]; ok && cssName != k {
			return fmt.Errorf("semantic 键 %q 与映射冲突", cssName)
		}
	}
	for k := range t.Semantic {
		if _, ok := semanticNames[k]; !ok {
			return fmt.Errorf("semantic 存在未定义键 %q（只允许 §12.8 色彩 14 枚）", k)
		}
	}
	// 可引用集（component 值中的引用形如 --token，键带 -- 前缀）。
	refs := map[string]bool{}
	for v := range primVars {
		refs["--"+v] = true
	}
	for _, cssName := range semanticNames {
		refs["--"+cssName] = true
	}
	// component：引用存在 + 禁色值。
	for compName, c := range t.Component {
		if compName != strings.ToLower(compName) {
			return fmt.Errorf("component 键 %q 必须全小写（CSS 类名）", compName)
		}
		groups := []map[string]string{c.Base}
		for _, m := range c.Variants {
			groups = append(groups, m)
		}
		for _, m := range c.States {
			groups = append(groups, m)
		}
		for _, m := range groups {
			for prop, val := range m {
				if colorRe.MatchString(val) {
					return fmt.Errorf("component.%s.%s=%q 含色值字面量（禁止；就近映射只经 semantic）", compName, prop, val)
				}
				for _, ref := range refRe.FindAllString(val, -1) {
					if !refs[ref] {
						return fmt.Errorf("component.%s.%s=%q 引用不存在的令牌 %s", compName, prop, val, ref)
					}
				}
			}
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// CSS 生成

// cssValue：--token → var(--token)。
func cssValue(v string) string {
	return refRe.ReplaceAllStringFunc(v, func(m string) string { return "var(" + m + ")" })
}

func emitCSS(t *Tokens) string {
	var b strings.Builder
	b.WriteString("/* SuperWare 插件页主题（§12.12 唯一接入方式：/res/theme/plugin.css） */\n")
	b.WriteString("/* 由 tools/tokengen 从 schema/ui-tokens.json 生成——勿手改（just gen 幂等）。 */\n")
	b.WriteString("/* 三层令牌：primitive（单值）→ semantic（明暗双值）→ component（§12.10 组件类）。 */\n\n")

	// 内嵌字体（§12.12：霞鹜文楷子集随宿主分发离线可用；缺失回落楷体/宋体不阻塞）。
	// url 用相对路径 ../fonts/：插件页（http://127.0.0.1:*/res/theme/plugin.css）
	// 解析后等价 /res/fonts/；宿主（file:// + vite 构建）按 CSS 源文件位置重写，
	// 绝对 /res/ 在 file:// 下会解析失败（G 段实测）。子集由 tools/fontgen 生成。
	b.WriteString("/* 内嵌霞鹜文楷子集（§12.12；缺失回落楷体/宋体，不阻塞渲染）。 */\n")
	b.WriteString("@font-face {\n")
	b.WriteString("  font-family: 'LXGW WenKai';\n")
	b.WriteString("  src: url('../fonts/LXGWWenKai-subset.woff2') format('woff2');\n")
	b.WriteString("  font-display: swap;\n")
	b.WriteString("  font-weight: 400;\n")
	b.WriteString("  font-style: normal;\n")
	b.WriteString("}\n\n")

	// primitive 变量。
	b.WriteString(":root {\n")
	for _, v := range sortedPrimVars(t.Primitive) {
		fmt.Fprintf(&b, "  --%s: %s;\n", v.name, v.value)
	}
	b.WriteString("}\n\n")

	// semantic 明暗双主题。
	writeTheme := func(theme string, get func(ThemePair) string) {
		fmt.Fprintf(&b, ":root[data-theme=%q] {\n", theme)
		keys := sortedKeys(t.Semantic)
		for _, k := range keys {
			fmt.Fprintf(&b, "  --%s: %s;\n", semanticNames[k], get(t.Semantic[k]))
		}
		b.WriteString("}\n\n")
	}
	writeTheme("light", func(p ThemePair) string { return p.Light })
	writeTheme("dark", func(p ThemePair) string { return p.Dark })

	// component 组件类。
	for _, compName := range sortedKeys(t.Component) {
		c := t.Component[compName]
		if len(c.Base) > 0 {
			writeRule(&b, "."+compName, c.Base)
		}
		for _, variant := range sortedKeys(c.Variants) {
			writeRule(&b, fmt.Sprintf(".%s-%s", compName, variant), c.Variants[variant])
		}
		// 状态：伪类版 + 修饰类版（各含基类与变体选择器）。
		for _, state := range sortedKeys(c.States) {
			props := c.States[state]
			if pseudoStates[state] {
				writeRule(&b, fmt.Sprintf(".%s:%s", compName, state), props)
				for _, variant := range sortedKeys(c.Variants) {
					writeRule(&b, fmt.Sprintf(".%s-%s:%s", compName, variant, state), props)
				}
			} else {
				writeRule(&b, fmt.Sprintf(".%s.is-%s", compName, state), props)
				for _, variant := range sortedKeys(c.Variants) {
					writeRule(&b, fmt.Sprintf(".%s-%s.is-%s", compName, variant, state), props)
				}
			}
		}
		for _, extra := range extraCSS[compName] {
			b.WriteString(extra)
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}
	return b.String()
}

func writeRule(b *strings.Builder, sel string, props map[string]string) {
	b.WriteString(sel + " { ")
	for _, prop := range sortedKeys(props) {
		fmt.Fprintf(b, "%s:%s; ", camelKebab(prop), cssValue(props[prop]))
	}
	b.WriteString("}\n")
}

// sortedPrimVars：primitive 变量按「组序 + 组内数值/字母序」稳定输出。
func sortedPrimVars(raw map[string]json.RawMessage) []struct{ name, value string } {
	groupOrder := []string{"fontSerif", "fontMono", "fontSizes", "letterSpacings", "spaces", "radii", "motion", "z"}
	type pv struct{ name, value string }
	var out []pv
	for _, group := range groupOrder {
		val := raw[group]
		switch group {
		case "fontSerif", "fontMono":
			var s string
			_ = json.Unmarshal(val, &s)
			out = append(out, pv{fontVarName(group), s})
		default:
			var m map[string]string
			_ = json.Unmarshal(val, &m)
			keys := sortedKeys(m)
			// 数字键按数值序，非数字键（z 组 content/titlebar/…）按字母序。
			sort.Slice(keys, func(i, j int) bool {
				ni, nj := num(keys[i]), num(keys[j])
				if ni >= 0 && nj >= 0 {
					return ni < nj
				}
				return keys[i] < keys[j]
			})
			for _, k := range keys {
				out = append(out, pv{primPrefix[group] + "-" + k, m[k]})
			}
		}
	}
	var res []struct{ name, value string }
	for _, v := range out {
		res = append(res, v)
	}
	return res
}

func num(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return -1
	}
	return n
}

// ---------------------------------------------------------------------------
// TS 生成

func emitTS(t *Tokens) string {
	var b strings.Builder
	b.WriteString("// SuperWare 设计令牌 TS 常量（§12.8；与 CSS 变量同名同值，CSS 侧 -- 前缀）。\n")
	b.WriteString("// 由 tools/tokengen 从 schema/ui-tokens.json 生成——勿手改（just gen 幂等）。\n")
	b.WriteString("// component 值以 '--token' 引用 primitive/semantic（CSS 侧生成 var(--token)）。\n\n")

	raw := t.Primitive
	b.WriteString("export const primitive = {\n")
	b.WriteString("  fontSerif: " + rawString(raw["fontSerif"]) + ",\n")
	b.WriteString("  fontMono: " + rawString(raw["fontMono"]) + ",\n")
	for _, group := range []string{"fontSizes", "letterSpacings", "spaces", "radii"} {
		var m map[string]string
		_ = json.Unmarshal(raw[group], &m)
		fmt.Fprintf(&b, "  %s: { %s },\n", group, tsNumMap(m))
	}
	var motion map[string]string
	_ = json.Unmarshal(raw["motion"], &motion)
	b.WriteString("  motion: { " + tsMap(motion) + " },\n")
	// z 组（层叠阶值表，U-1 令牌化）：content/titlebar/sidebar/palette/dialog。
	var z map[string]string
	_ = json.Unmarshal(raw["z"], &z)
	b.WriteString("  z: { " + tsMap(z) + " },\n")
	b.WriteString("} as const\n\n")

	b.WriteString("export const semanticLight = {\n")
	for _, k := range sortedKeys(t.Semantic) {
		fmt.Fprintf(&b, "  %s: %s,\n", k, strconv.Quote(t.Semantic[k].Light))
	}
	b.WriteString("} as const\n\nexport const semanticDark = {\n")
	for _, k := range sortedKeys(t.Semantic) {
		fmt.Fprintf(&b, "  %s: %s,\n", k, strconv.Quote(t.Semantic[k].Dark))
	}
	b.WriteString("} as const\n\nexport type SemanticKey = keyof typeof semanticLight\n\n")

	b.WriteString("export const component = {\n")
	for _, compName := range sortedKeys(t.Component) {
		c := t.Component[compName]
		fmt.Fprintf(&b, "  %s: {\n", compName)
		if len(c.Base) > 0 {
			b.WriteString("    base: { " + tsMap(c.Base) + " },\n")
		}
		if len(c.Variants) > 0 {
			b.WriteString("    variants: {\n")
			for _, v := range sortedKeys(c.Variants) {
				fmt.Fprintf(&b, "      %s: { %s },\n", strconv.Quote(v), tsMap(c.Variants[v]))
			}
			b.WriteString("    },\n")
		}
		if len(c.States) > 0 {
			b.WriteString("    states: {\n")
			for _, s := range sortedKeys(c.States) {
				fmt.Fprintf(&b, "      %s: { %s },\n", strconv.Quote(s), tsMap(c.States[s]))
			}
			b.WriteString("    },\n")
		}
		b.WriteString("  },\n")
	}
	b.WriteString("} as const\n")
	return b.String()
}

func rawString(raw json.RawMessage) string {
	var s string
	_ = json.Unmarshal(raw, &s)
	return strconv.Quote(s)
}

func tsNumMap(m map[string]string) string {
	keys := sortedKeys(m)
	sort.Slice(keys, func(i, j int) bool { return num(keys[i]) < num(keys[j]) })
	var parts []string
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s: %s", k, strconv.Quote(m[k])))
	}
	return strings.Join(parts, ", ")
}

func tsMap(m map[string]string) string {
	var parts []string
	for _, k := range sortedKeys(m) {
		parts = append(parts, fmt.Sprintf("%s: %s", k, strconv.Quote(m[k])))
	}
	return strings.Join(parts, ", ")
}

func sortedKeys[M ~map[string]V, V any](m M) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// ---------------------------------------------------------------------------
// 入口

func main() {
	root := flag.String("root", "", "仓库根（默认当前目录；须含 go.mod 与 schema/）")
	flag.Parse()
	cmd := "all"
	if flag.NArg() > 0 {
		cmd = flag.Arg(0)
	}

	repoRoot := *root
	if repoRoot == "" {
		wd, err := os.Getwd()
		check(err)
		repoRoot = wd
	}
	if _, err := os.Stat(filepath.Join(repoRoot, "go.mod")); err != nil {
		check(fmt.Errorf("仓库根无效（缺 go.mod）：%s", repoRoot))
	}

	tokensPath := filepath.Join(repoRoot, "schema", "ui-tokens.json")
	tsPath := filepath.Join(repoRoot, "ui", "src", "design", "tokens.ts")
	// §12.1（G 段起）：共享资源在仓库根 resources/（与 plugins/state 同级），
	// 经内核 /res/* 暴露；宿主渲染层经 electron-vite 别名引入。
	cssPath := filepath.Join(repoRoot, "resources", "theme", "plugin.css")

	tokens, primVars, err := load(tokensPath)
	check(err)
	check(validate(tokens, primVars))

	switch cmd {
	case "all":
		ts, css := emitTS(tokens), emitCSS(tokens)
		check(os.MkdirAll(filepath.Dir(tsPath), 0o755))
		check(os.MkdirAll(filepath.Dir(cssPath), 0o755))
		check(os.WriteFile(tsPath, []byte(ts), 0o644))
		check(os.WriteFile(cssPath, []byte(css), 0o644))
		fmt.Println("tokengen all: OK（ui/src/design/tokens.ts / resources/theme/plugin.css）")
	case "check":
		ts, css := emitTS(tokens), emitCSS(tokens)
		for _, f := range []struct{ path, want string }{{tsPath, ts}, {cssPath, css}} {
			got, err := os.ReadFile(f.path)
			if err != nil {
				check(fmt.Errorf("产物缺失 %s：%w", f.path, err))
			}
			if string(got) != f.want {
				check(fmt.Errorf("产物过期 %s：请运行 just gen", f.path))
			}
		}
		fmt.Println("tokengen check: OK（tokens.ts / plugin.css 与单源一致）")
	default:
		check(fmt.Errorf("未知子命令 %q（all/check）", cmd))
	}
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "tokengen:", err)
		os.Exit(1)
	}
}
