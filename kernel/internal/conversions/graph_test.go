package conversions

// A 段占位：类型与包边界编译守门。B 段填充建图/寻路后本文件并入 graph_test.go。

import "testing"

func TestEdgeTypesDistinct(t *testing.T) {
	if EdgeTool == EdgeCapability || EdgeTool == EdgeComposite || EdgeCapability == EdgeComposite {
		t.Fatal("EdgeType 三值必须互异（§10.2 三型）")
	}
}

func TestHopShape(t *testing.T) {
	h := Hop{PluginID: "p", Method: "m", EstMs: 1}
	if h.PluginID == "" || h.Method == "" || h.EstMs < 0 {
		t.Fatal("Hop 逐跳字段必须可填充（§10.2）")
	}
}
