package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTmp(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "ui-tokens.json")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

const baseTokens = `{
  "version": 1,
  "primitive": {
    "fontSerif": "serif-stack",
    "fontMono": "mono-stack",
    "fontSizes": { "12": "12px", "14": "14px" },
    "letterSpacings": { "1": "1px", "2": "2px" },
    "spaces": { "4": "4px", "8": "8px" },
    "radii": { "5": "5px", "9": "9px" },
    "motion": { "trans": ".18s", "disabled": "0.45" }
  },
  "semantic": {
    "paper": { "light": "#f3ecdd", "dark": "#1f1c17" },
    "paper2": { "light": "#e9e0cb", "dark": "#2a261f" },
    "ink": { "light": "#1e1b17", "dark": "#e8e2d4" },
    "inkSoft": { "light": "#5c564c", "dark": "#b5ab98" },
    "inkFaint": { "light": "#8d8578", "dark": "#7a7262" },
    "cinnabar": { "light": "#b23a30", "dark": "#d96a5a" },
    "cinnabarSoft": { "light": "#c9604f", "dark": "#b5543f" },
    "celadon": { "light": "#4a6b73", "dark": "#6f97a0" },
    "gold": { "light": "#a8875a", "dark": "#c4a06e" },
    "line": { "light": "rgba(30,27,23,.14)", "dark": "rgba(232,226,212,.14)" },
    "cardLine": { "light": "rgba(30,27,23,.10)", "dark": "rgba(232,226,212,.10)" },
    "card": { "light": "rgba(255,252,245,.5)", "dark": "rgba(48,44,36,.55)" },
    "code": { "light": "#eae1d1", "dark": "#332e26" },
    "shadow": { "light": "0 1px 2px #000", "dark": "0 1px 2px #000" }
  },
  "component": {
    "btn": {
      "base": { "borderRadius": "--rd-9" },
      "variants": {
        "primary": { "background": "--gold", "color": "--paper" }
      },
      "states": {
        "hover": { "filter": "brightness(--motion-trans)" },
        "loading": { "opacity": "--motion-disabled" }
      }
    }
  }
}`

func mustLoad(t *testing.T, path string) (*Tokens, map[string]string, error) {
	t.Helper()
	tok, vars, err := load(path)
	if err != nil {
		return nil, nil, err
	}
	return tok, vars, validate(tok, vars)
}

func TestValidateOK(t *testing.T) {
	path := writeTmp(t, baseTokens)
	if _, _, err := mustLoad(t, path); err != nil {
		t.Fatalf("基线应通过校验: %v", err)
	}
}

func TestValidateMissingRef(t *testing.T) {
	path := writeTmp(t, strings.Replace(baseTokens, `"--gold"`, `"--nope"`, 1))
	if _, _, err := mustLoad(t, path); err == nil || !strings.Contains(err.Error(), "不存在的令牌") {
		t.Fatalf("缺引用应报错，got: %v", err)
	}
}

func TestValidateColorLiteralInComponent(t *testing.T) {
	path := writeTmp(t, strings.Replace(baseTokens, `"--gold"`, `"#a8875a"`, 1))
	if _, _, err := mustLoad(t, path); err == nil || !strings.Contains(err.Error(), "色值字面量") {
		t.Fatalf("component 层色值应报错，got: %v", err)
	}
}

func TestValidateSemanticCoverage(t *testing.T) {
	// 少一枚 semantic（§12.8 全表双向校验）。
	path := writeTmp(t, strings.Replace(baseTokens, `,
    "shadow": { "light": "0 1px 2px #000", "dark": "0 1px 2px #000" }`, "", 1))
	if _, _, err := mustLoad(t, path); err == nil || !strings.Contains(err.Error(), "semantic") {
		t.Fatalf("semantic 缺枚应报错，got: %v", err)
	}
}

func TestValidateExtraSemanticKey(t *testing.T) {
	path := writeTmp(t, strings.Replace(baseTokens, `"shadow":`, `"extraColor": { "light": "#000", "dark": "#111" },
    "shadow":`, 1))
	if _, _, err := mustLoad(t, path); err == nil || !strings.Contains(err.Error(), "semantic") {
		t.Fatalf("semantic 多枚应报错，got: %v", err)
	}
}

func TestEmitDeterministicAndVarRefs(t *testing.T) {
	path := writeTmp(t, baseTokens)
	tok, vars, err := mustLoad(t, path)
	if err != nil {
		t.Fatal(err)
	}
	_ = vars
	css1, css2 := emitCSS(tok), emitCSS(tok)
	if css1 != css2 {
		t.Fatal("emitCSS 两次输出不一致（幂等破坏）")
	}
	ts1, ts2 := emitTS(tok), emitTS(tok)
	if ts1 != ts2 {
		t.Fatal("emitTS 两次输出不一致（幂等破坏）")
	}
	for _, want := range []string{
		".btn { border-radius:var(--rd-9); }",
		".btn-primary { background:var(--gold); color:var(--paper); }",
		".btn:hover { filter:brightness(var(--motion-trans)); }",
		".btn-primary:hover { filter:brightness(var(--motion-trans)); }",
		".btn.is-loading { opacity:var(--motion-disabled); }",
		":root[data-theme=\"light\"] {",
		"--paper: #f3ecdd;",
		"--fs-12: 12px;",
	} {
		if !strings.Contains(css1, want) {
			t.Errorf("CSS 缺 %q\n---\n%s", want, css1)
		}
	}
	for _, want := range []string{
		"export const primitive = {",
		"fontSizes: { 12: \"12px\", 14: \"14px\" },",
		"export const semanticLight = {",
		"export const component = {",
		"\"--gold\"",
	} {
		if !strings.Contains(ts1, want) {
			t.Errorf("TS 缺 %q\n---\n%s", want, ts1)
		}
	}
}

func TestFontVars(t *testing.T) {
	path := writeTmp(t, baseTokens)
	tok, vars, err := mustLoad(t, path)
	if err != nil {
		t.Fatal(err)
	}
	if vars["font-serif"] != "serif-stack" || vars["font-mono"] != "mono-stack" {
		t.Fatalf("字体变量名映射错误: %v", vars)
	}
	if !strings.Contains(emitCSS(tok), "--font-serif: serif-stack;") {
		t.Fatal("CSS 缺 --font-serif")
	}
}
