package conversions

// registry_test：聚合入口（§10.1）——三型分类、笛卡尔展开、显式 costMs
// 优先、退化边/空格式跳过、增删插件重建（热插拔语义的单测面）。

import (
	"reflect"
	"testing"
)

func TestBuildEdgesClassification(t *testing.T) {
	var warns []string
	edges := BuildEdges([]PluginDecl{
		{
			ID: "p1",
			Conversions: []ConvDecl{
				{From: []string{"md"}, To: []string{"docx"}, Method: "convert", CostMs: 1200},
				{From: []string{"txt"}, To: []string{"txt"}, Method: "translate", RequiresCapability: "translate"},
				{From: []string{"pdf"}, To: []string{"txt"}, Method: "convert", RequiresCapability: "ocr"},
				{From: []string{"txt"}, To: []string{"txt"}, Method: "noop"}, // 退化自环
				{From: []string{"  "}, To: []string{"pdf"}, Method: "x"},     // 空格式
			},
		},
	}, func(f string, a ...any) { warns = append(warns, f) })

	byKey := map[[2]string]Edge{}
	for _, e := range edges {
		byKey[[2]string{e.From, e.To}] = e
	}
	if e := byKey[[2]string{"md", "docx"}]; e.Type != EdgeTool || e.CostMs != 1200 {
		t.Fatalf("纯工具边: %+v", e)
	}
	if e := byKey[[2]string{"txt", "txt"}]; e.Type != EdgeCapability {
		t.Fatalf("能力边: %+v", e)
	}
	if e := byKey[[2]string{"pdf", "txt"}]; e.Type != EdgeComposite {
		t.Fatalf("复合边: %+v", e)
	}
	if _, ok := byKey[[2]string{"", "pdf"}]; ok {
		t.Fatal("空格式边不应存在")
	}
	if len(edges) != 3 {
		t.Fatalf("边数 = %d（应 3：退化自环/空格式跳过）", len(edges))
	}
	if len(warns) != 2 {
		t.Fatalf("warn 数 = %d（退化自环 + 空格式各一条）: %v", len(warns), warns)
	}
}

func TestBuildEdgesCartesianAndEstimate(t *testing.T) {
	edges := BuildEdges([]PluginDecl{{
		ID: "p2",
		Conversions: []ConvDecl{
			// 2×2 笛卡尔展开 + 缺省 costMs 走估算（每边各含基价 200）。
			{From: []string{"MD", "markdown"}, To: []string{".pdf", "DOCX"},
				Method: "convert", CostMs: 0},
		},
	}}, nil)
	if len(edges) != 4 {
		t.Fatalf("笛卡尔展开边数 = %d（应 4）", len(edges))
	}
	// 归一化 + 估算：md→pdf 近邻 800；md→docx 近邻 800；
	// markdown→pdf 近邻 800；markdown→docx 近邻 800。
	for _, e := range edges {
		if e.CostMs != 800 {
			t.Fatalf("%s→%s costMs = %d（应估算 800）", e.From, e.To, e.CostMs)
		}
		if e.From != "md" && e.From != "markdown" {
			t.Fatalf("from 未归一化: %q", e.From)
		}
	}
}

func TestBuildEdgesRebuildOnPluginRemove(t *testing.T) {
	// 热插拔语义（登记/注销即时反映，§10.1）：插件集合变化 → 重建边集。
	with := []PluginDecl{
		{ID: "a", Conversions: []ConvDecl{{From: []string{"md"}, To: []string{"docx"}, Method: "c"}}},
		{ID: "b", Conversions: []ConvDecl{{From: []string{"docx"}, To: []string{"pdf"}, Method: "c"}}},
	}
	g1 := NewGraph()
	g1.Replace(BuildEdges(with, nil))
	if p := g1.Path("md", "pdf"); !p.Found || len(p.Hops) != 2 {
		t.Fatalf("两插件链应可寻路: %+v", p)
	}
	// 移除插件 b：重建后 md→pdf 不可达（无直连边）。
	without := with[:1]
	g2 := NewGraph()
	g2.Replace(BuildEdges(without, nil))
	if p := g2.Path("md", "pdf"); p.Found {
		t.Fatalf("移除插件后不应可寻路: %+v", p)
	}
	if got := g2.Reachable("md"); !reflect.DeepEqual(got, []string{"docx"}) {
		t.Fatalf("可达集 = %v", got)
	}
}

// TestBuildEdgesSetStyleSelfLoopSilent 锁 PROBLEMS 214 的降级口径：
// 集合式声明（任一侧 >1 格式）产生的自环对是笛卡尔展开的结构性产物，
// 静默跳过不告警；单格式自环仍告警（视为声明笔误）。
func TestBuildEdgesSetStyleSelfLoopSilent(t *testing.T) {
	var warns []string
	edges := BuildEdges([]PluginDecl{{
		ID: "data-convert",
		Conversions: []ConvDecl{
			// 4 格式互转集：展开 16 对，其中 4 对自环应静默丢弃。
			{From: []string{"json", "yaml", "csv", "txt"}, To: []string{"json", "yaml", "csv", "txt"},
				Method: "convert", CostMs: 400},
			// 单格式自环：真笔误，仍须告警。
			{From: []string{"pdf"}, To: []string{"pdf"}, Method: "convert", CostMs: 100},
		},
	}}, func(f string, a ...any) { warns = append(warns, f) })

	if len(edges) != 12 {
		t.Fatalf("边数 = %d（应 12：16 对减 4 自环）", len(edges))
	}
	for _, e := range edges {
		if e.From == e.To {
			t.Fatalf("不应存在自环边: %s→%s", e.From, e.To)
		}
	}
	if len(warns) != 1 {
		t.Fatalf("warn 数 = %d（仅单格式自环一条）: %v", len(warns), warns)
	}
}
