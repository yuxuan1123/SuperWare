package models

import (
	"fmt"
	"strings"
	"testing"
)

// warnBuf 收集诊断。
type warnBuf struct{ got []string }

func (w *warnBuf) warnf(f string, a ...any) { w.got = append(w.got, strings.TrimSpace(fmt.Sprintf(f, a...))) }

// fixtureDecls：translate 两模型（7b default、3b fallbacks 目标）+ ocr 两模型
//（det companion、rec default）。
func fixtureDecls() []Decl {
	return []Decl{
		{PluginID: "p1", ID: "qwen2.5:7b", Capability: "translate", Backend: "ollama",
			Path: "qwen2.5-7b/q4_K_M/", Quant: "q4_K_M", ColdStartMs: 15000,
			Default: true, Fallbacks: []string{"qwen2.5:3b"}, DownloadURL: "https://x/7b.gguf"},
		{PluginID: "p1", ID: "qwen2.5:3b", Capability: "translate", Backend: "ollama",
			Path: "qwen2.5-3b/q4_K_M/", Quant: "q4_K_M", ColdStartMs: 9000},
		{PluginID: "p1", ID: "ocr-det", Capability: "ocr", Backend: "onnx",
			Path: "ocr/det/", Quant: "fp32", ColdStartMs: 3000, Companion: true},
		{PluginID: "p1", ID: "ocr-rec", Capability: "ocr", Backend: "onnx",
			Path: "ocr/rec/", Quant: "fp32", ColdStartMs: 3000, Default: true},
	}
}

func TestRebuildListFields(t *testing.T) {
	var w warnBuf
	s := NewStore(w.warnf)
	s.Rebuild(fixtureDecls(), map[string]string{"qwen2.5:7b": "ready"})
	got := s.List()
	if len(got) != 4 {
		t.Fatalf("条目数 = %d（应 4）", len(got))
	}
	byID := map[string]Entry{}
	for _, e := range got {
		byID[e.ID] = e
	}
	seven := byID["qwen2.5:7b"]
	if seven.Capability != "translate" || seven.Quant != "q4_K_M" || seven.State != "ready" ||
		!seven.Default || seven.Companion || len(seven.Fallbacks) != 1 ||
		seven.Fallbacks[0] != "qwen2.5:3b" || seven.DownloadURL != "https://x/7b.gguf" {
		t.Fatalf("7b 条目字段不符：%+v", seven)
	}
	det := byID["ocr-det"]
	if !det.Companion || det.Default {
		t.Fatalf("companion 不参与默认选择：%+v", det)
	}
	rec := byID["ocr-rec"]
	if !rec.Default {
		t.Fatalf("ocr-rec 应保持作者 default：%+v", rec)
	}
}

func TestResolveForFallbackWhenNoAuthorDefault(t *testing.T) {
	var w warnBuf
	s := NewStore(w.warnf)
	decls := []Decl{
		{PluginID: "p", ID: "a", Capability: "c", ColdStartMs: 1000},
		{PluginID: "p", ID: "b", Capability: "c", ColdStartMs: 500},
	}
	s.Rebuild(decls, nil)
	e, ok := s.ResolveFor("c")
	if !ok || e.ID != "b" {
		t.Fatalf("无作者 default 应最快兜底 b：%+v %v", e, ok)
	}
	if len(w.got) == 0 {
		t.Fatal("兜底应记诊断")
	}
}

func TestMultiAuthorDefaultFallsBack(t *testing.T) {
	var w warnBuf
	s := NewStore(w.warnf)
	decls := []Decl{
		{PluginID: "p", ID: "a", Capability: "c", ColdStartMs: 1000, Default: true},
		{PluginID: "p", ID: "b", Capability: "c", ColdStartMs: 500, Default: true},
	}
	s.Rebuild(decls, nil)
	e, ok := s.ResolveFor("c")
	if !ok || e.ID != "b" {
		t.Fatalf("多 default 应最快兜底 b：%+v %v", e, ok)
	}
	if len(w.got) == 0 {
		t.Fatal("多 default 应记诊断")
	}
}

func TestPinOverridesDefault(t *testing.T) {
	var w warnBuf
	s := NewStore(w.warnf)
	s.Rebuild(fixtureDecls(), nil)
	// pin 前 default = 作者 7b。
	if e, _ := s.ResolveFor("translate"); e.ID != "qwen2.5:7b" {
		t.Fatalf("pin 前 default 应 7b：%+v", e)
	}
	// pin 到 3b（非作者 default）→ default 变化（§9.5 第一档生效）。
	if err := s.Pin("translate", "qwen2.5:3b"); err != nil {
		t.Fatal(err)
	}
	if e, _ := s.ResolveFor("translate"); e.ID != "qwen2.5:3b" {
		t.Fatalf("pin 后 default 应 3b：%+v", e)
	}
	got := s.List()
	for _, e := range got {
		if e.Capability == "translate" {
			if e.ID == "qwen2.5:3b" && !e.Default {
				t.Fatal("3b 应标记 default")
			}
			if e.ID == "qwen2.5:7b" && e.Default {
				t.Fatal("7b 应失去 default")
			}
		}
	}
}

func TestPinRejectsForeignModel(t *testing.T) {
	var w warnBuf
	s := NewStore(w.warnf)
	s.Rebuild(fixtureDecls(), nil)
	if err := s.Pin("translate", "ocr-rec"); err == nil {
		t.Fatal("跨能力 pin 应拒绝")
	}
	if err := s.Pin("translate", "no-such"); err == nil {
		t.Fatal("不存在模型 pin 应拒绝")
	}
}

func TestPinsRoundTrip(t *testing.T) {
	var w warnBuf
	s := NewStore(w.warnf)
	s.Rebuild(fixtureDecls(), nil)
	if err := s.Pin("translate", "qwen2.5:3b"); err != nil {
		t.Fatal(err)
	}
	pins := s.Pins()
	if pins["translate"] != "qwen2.5:3b" {
		t.Fatalf("Pins 快照不符：%+v", pins)
	}
	// 恢复后 default 仍由 pin 解析。
	var w2 warnBuf
	s2 := NewStore(w2.warnf)
	s2.Rebuild(fixtureDecls(), nil)
	s2.SetPins(pins)
	if e, _ := s2.ResolveFor("translate"); e.ID != "qwen2.5:3b" {
		t.Fatalf("SetPins 后 default 应 3b：%+v", e)
	}
}

func TestStalePinIgnored(t *testing.T) {
	var w warnBuf
	s := NewStore(w.warnf)
	s.Rebuild(fixtureDecls(), nil)
	if err := s.Pin("translate", "qwen2.5:3b"); err != nil {
		t.Fatal(err)
	}
	// 重建后 3b 消失（仅 7b）→ pin 悬空被忽略 + 诊断，default 回落作者 7b。
	s.Rebuild([]Decl{fixtureDecls()[0]}, nil)
	if e, _ := s.ResolveFor("translate"); e.ID != "qwen2.5:7b" {
		t.Fatalf("悬空 pin 应回落作者 default：%+v", e)
	}
	found := false
	for _, m := range w.got {
		if strings.Contains(m, "qwen2.5:3b") && strings.Contains(m, "translate") {
			found = true
		}
	}
	if !found {
		t.Fatalf("悬空 pin 应记诊断：%v", w.got)
	}
}

func TestCompanionOnlyCapabilityHasNoDefault(t *testing.T) {
	var w warnBuf
	s := NewStore(w.warnf)
	s.Rebuild([]Decl{
		{PluginID: "p", ID: "det", Capability: "ocr", Companion: true},
		{PluginID: "p", ID: "rec", Capability: "ocr", Companion: true},
	}, nil)
	if _, ok := s.ResolveFor("ocr"); ok {
		t.Fatal("全 companion 能力不应有默认可解析")
	}
}
