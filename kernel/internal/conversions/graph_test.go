package conversions

// graph_test：图正确性单测（PLAN-M3 B 段判据）——边三型分类、Dijkstra
// 最短路径、可达集、原地边不进 BFS、costMs 估算三断言（表格驱动）。

import (
	"reflect"
	"testing"
)

func TestNormalizeFormat(t *testing.T) {
	cases := []struct{ in, want string }{
		{"MD", "md"}, {".docx", "docx"}, {" pdf ", "pdf"},
		{"Markdown", "markdown"}, {".", ""}, {"", ""}, {"  ", ""},
	}
	for _, c := range cases {
		if got := NormalizeFormat(c.in); got != c.want {
			t.Errorf("NormalizeFormat(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestEstimateMonotonic 三断言之一：单调序（同族 < 近邻 < 跨族）。
func TestEstimateMonotonic(t *testing.T) {
	same := EstimateCostMs("md", "html") // 同族 markup
	near := EstimateCostMs("md", "pdf")  // 近邻 markup↔office
	far := EstimateCostMs("md", "png")   // 跨族 markup↔image
	if !(same < near && near < far) {
		t.Fatalf("单调序被破坏: same=%d near=%d far=%d（须同族<近邻<跨族）", same, near, far)
	}
	if same != 250 || near != 800 {
		t.Fatalf("档位锚点漂移: same=%d near=%d（应 250/800）", same, near)
	}
}

// TestEstimateMedia 三断言之二：media 叠加（audio/video 合并为 media 家族）。
func TestEstimateMedia(t *testing.T) {
	cases := []struct {
		from, to string
		want     int64
	}{
		{"mp4", "mp3", 1250}, // 同族 50 + media 1000 + 基价 200
		{"mp3", "wav", 1250}, // audio 转 audio：同 media 家族
		{"mp4", "txt", 2700}, // 跨族 1500 + media 1000 + 200
		{"md", "wav", 2700},  // 用户示例：md→wav = 2700
		{"txt", "md", 800},   // 近邻 600 + 200
	}
	for _, c := range cases {
		if got := EstimateCostMs(c.from, c.to); got != c.want {
			t.Errorf("EstimateCostMs(%s,%s) = %d, want %d", c.from, c.to, got, c.want)
		}
	}
}

// TestEstimateEveryEdgeHasBase 多跳基价口径（用户裁决）：每条边各含一个基价
// 200，路径成本 = 各边之和。txt→md = 800、md→wav = 2700，两跳合计 3500。
func TestEstimateEveryEdgeHasBase(t *testing.T) {
	a := EstimateCostMs("txt", "md")
	b := EstimateCostMs("md", "wav")
	if a != 800 || b != 2700 {
		t.Fatalf("边权重 = %d/%d（应 800/2700）", a, b)
	}
	if total := a + b; total != 3500 {
		t.Fatalf("txt→md→wav 两跳合计 = %d（应 3500，每边各含基价）", total)
	}
}

func TestEstimateEmptyFormat(t *testing.T) {
	if EstimateCostMs("", "pdf") != 0 || EstimateCostMs("md", " ") != 0 {
		t.Fatal("空格式边应返回 0（聚合时跳过）")
	}
}

// testGraph 装配小图：
//
//	md --a(800)--> docx --b(250)--> pdf --e(800, 复合)--> txt
//	md --c(5000, 显式)--> pdf
//	txt --cap(能力边, 原地)--> txt
func testGraph() *Graph {
	g := NewGraph()
	g.Replace([]Edge{
		{From: "md", To: "docx", PluginID: "a", Method: "convert", CostMs: 800, Type: EdgeTool},
		{From: "docx", To: "pdf", PluginID: "b", Method: "convert", CostMs: 250, Type: EdgeTool},
		{From: "md", To: "pdf", PluginID: "c", Method: "direct", CostMs: 5000, Type: EdgeTool, Cacheable: true},
		{From: "pdf", To: "txt", PluginID: "e", Method: "convert", RequiresCapability: "ocr", CostMs: 800, Type: EdgeComposite},
		{From: "txt", To: "txt", PluginID: "cap", Method: "translate", RequiresCapability: "translate", CostMs: 900, Type: EdgeCapability},
	})
	return g
}

func TestPathShortest(t *testing.T) {
	g := testGraph()
	p := g.Path("md", "pdf")
	if !p.Found || p.InPlace {
		t.Fatalf("md→pdf 应可寻路: %+v", p)
	}
	// Dijkstra 选两跳 1050 而非直连 5000（§10.2 按 costMs 最短）。
	if p.TotalMs != 1050 {
		t.Fatalf("md→pdf 最短总代价 = %d（应 800+250=1050，直连 5000 不选）", p.TotalMs)
	}
	want := []Hop{
		{From: "md", To: "docx", PluginID: "a", Method: "convert", EstMs: 800},
		{From: "docx", To: "pdf", PluginID: "b", Method: "convert", EstMs: 250},
	}
	if !reflect.DeepEqual(p.Hops, want) {
		t.Fatalf("逐跳 = %+v, want %+v", p.Hops, want)
	}
}

func TestPathCompositeAndInPlace(t *testing.T) {
	g := testGraph()
	// 复合边参与 BFS：md→txt = a+b+e = 1850。
	p := g.Path("md", "txt")
	if !p.Found || p.TotalMs != 1850 || len(p.Hops) != 3 {
		t.Fatalf("md→txt（经复合边）应 3 跳 1850: %+v", p)
	}
	// 原地语义：from==to → InPlace 空路径。
	q := g.Path("txt", "txt")
	if !q.Found || !q.InPlace || len(q.Hops) != 0 || q.TotalMs != 0 {
		t.Fatalf("txt→txt 应 InPlace 空路径: %+v", q)
	}
	// 归一化后等价。
	if q2 := g.Path(" TXT ", ".txt"); !q2.InPlace {
		t.Fatal("归一化后 from==to 应 InPlace")
	}
}

func TestPathUnreachable(t *testing.T) {
	g := testGraph()
	if p := g.Path("pdf", "md"); p.Found {
		t.Fatalf("pdf→md 无反向边，不应可寻路: %+v", p)
	}
	if p := g.Path("", "pdf"); p.Found {
		t.Fatal("空格式不应可寻路")
	}
}

func TestReachableExcludesCapabilityEdges(t *testing.T) {
	g := testGraph()
	got := g.Reachable("md")
	want := []string{"docx", "pdf", "txt"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("md 可达集 = %v, want %v", got, want)
	}
	// 能力边（原地）不产生格式可达性：txt 只能原地。
	if got := g.Reachable("txt"); len(got) != 0 {
		t.Fatalf("txt 经能力边不应产生新可达格式: %v", got)
	}
}

func TestNodesAndEdgesView(t *testing.T) {
	g := testGraph()
	nodes := g.Nodes()
	if len(nodes) != 4 { // md/docx/pdf/txt
		t.Fatalf("节点数 = %d, want 4: %+v", len(nodes), nodes)
	}
	byFormat := map[string]string{}
	for _, n := range nodes {
		byFormat[n.Format] = n.Family
	}
	if byFormat["md"] != "markup" || byFormat["pdf"] != "office" || byFormat["txt"] != "text" {
		t.Fatalf("家族视图错误: %+v", byFormat)
	}
	if g.EdgeCount() != 5 {
		t.Fatalf("边数 = %d, want 5（含能力边）", g.EdgeCount())
	}
}
