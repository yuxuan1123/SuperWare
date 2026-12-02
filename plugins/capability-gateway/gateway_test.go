package main

// gateway_test.go：网关纯函数单测（§16.2）——降级链解析、档位解析、
// 降级触发集合、provider 链解析（偏好优先于能力视图 default）。

import "testing"

func TestParseChain(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"a,b,c", []string{"a", "b", "c"}},
		{" a , b ,, c ", []string{"a", "b", "c"}},
		{"", nil},
		{"   ", nil},
	}
	for _, c := range cases {
		got := parseChain(c.in)
		if len(got) != len(c.want) {
			t.Fatalf("parseChain(%q) = %v（应 %v）", c.in, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("parseChain(%q) = %v（应 %v）", c.in, got, c.want)
			}
		}
	}
}

func TestModelOfTier(t *testing.T) {
	cases := []struct{ in, want string }{
		{"hy-mt-server:hy_mt", "hy_mt"},
		{"rapidocr-onnx:rapidocr", "rapidocr"},
		{"bare-model", "bare-model"},
		{"", ""},
		{"  ", ""},
	}
	for _, c := range cases {
		if got := modelOfTier(c.in); got != c.want {
			t.Fatalf("modelOfTier(%q) = %q（应 %q）", c.in, got, c.want)
		}
	}
}

func TestShouldDowngrade(t *testing.T) {
	for _, d := range []string{"E_PLUGIN_DOWN", "E_PLUGIN_CRASHED", "E_TIMEOUT",
		"E_PLUGIN_MISSING", "E_MODEL_NOT_READY", "E_MODEL_LOAD_TIMEOUT", "E_VRAM_INSUFFICIENT"} {
		if !shouldDowngrade(d) {
			t.Fatalf("%s 应触发降级", d)
		}
	}
	for _, d := range []string{"E_INVALID_PARAMS", "E_IO", "E_TOOL_UNAVAILABLE",
		"E_PERMISSION_DENIED", "", "E_FRAME_TOO_LARGE"} {
		if shouldDowngrade(d) {
			t.Fatalf("%s 不应触发降级（业务错误）", d)
		}
	}
}

func TestResolveChain(t *testing.T) {
	view := &capabilityView{Name: "ocr", Default: "ocr-model", Providers: []string{"rapidocr-onnx"}}

	// 偏好 providerChain 优先。
	chain := resolveChain("ocr", preference{ProviderChain: "p1, p2"}, view)
	if len(chain) != 2 || chain[0] != "p1" || chain[1] != "p2" {
		t.Fatalf("providerChain 优先失败: %v", chain)
	}
	// 偏好 preferredProvider 次之，view providers 补尾。
	chain = resolveChain("ocr", preference{PreferredProvider: "p3"}, view)
	if len(chain) != 2 || chain[0] != "p3" || chain[1] != "rapidocr-onnx" {
		t.Fatalf("preferred+providers 链失败: %v", chain)
	}
	// 无偏好 → 能力视图 providers（default 模型所属插件排最前）。
	chain = resolveChain("ocr", preference{}, &capabilityView{
		Name: "ocr", Default: "ocr-model",
		Providers: []string{"rapidocr-onnx", "rapidocr-fallback"},
	})
	if len(chain) != 2 || chain[0] != "rapidocr-onnx" || chain[1] != "rapidocr-fallback" {
		t.Fatalf("providers 回退失败: %v", chain)
	}
	// 无偏好无视图 → 空。
	if chain = resolveChain("ocr", preference{}, nil); len(chain) != 0 {
		t.Fatalf("空链失败: %v", chain)
	}
	// 去重。
	chain = resolveChain("ocr", preference{PreferredProvider: "rapidocr-onnx"}, view)
	if len(chain) != 1 {
		t.Fatalf("去重失败: %v", chain)
	}
}

func TestIsGatewayCapability(t *testing.T) {
	for _, c := range gatewayCapabilities {
		if !isGatewayCapability(c) {
			t.Fatalf("%s 应是网关能力", c)
		}
	}
	if isGatewayCapability("speech") {
		t.Fatal("speech 不应是网关四能力")
	}
}
