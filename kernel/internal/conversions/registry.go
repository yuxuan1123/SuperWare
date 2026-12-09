package conversions

// registry.go：登记时聚合入口（§10.1「octd 在登记时聚合全部 conversions 边」）。
//
// 输入用中性结构 PluginDecl/ConvDecl——避免 conversions 反向依赖 lifecycle
// （lifecycle 聚合时把 Plugin.Manifest.Conversions 平移过来）。
// 聚合规则（§10.2 + 文档外扩展细节，已登记 PROBLEMS）：
//   - manifest 的 from/to 集合笛卡尔展开为单格式边；
//   - 边分类：cap=="" 且 from!=to → 纯工具边；cap!="" 且 from!=to → 复合边；
//     cap!="" 且 from==to → 能力边（原地，不进 BFS）；
//     cap=="" 且 from==to → 退化自环，跳过并 warn；
//     （集合式声明例外：from/to 任一侧多于一个格式时，自环对是笛卡尔展开的
//     结构性产物而非笔误——静默跳过不告警，见 M5 段 0 / PROBLEMS 214）
//   - costMs：显式正值优先；缺省/≤0 用 EstimateCostMs（含基价 200）；
//   - 空格式（归一化后）跳过并 warn。

import "sort"

// PluginDecl 是聚合输入（插件维度）。
type PluginDecl struct {
	ID          string
	Conversions []ConvDecl
}

// ConvDecl 是单条 conversions 声明（与 manifest 字段对齐，§7.2 L855）。
type ConvDecl struct {
	From               []string
	To                 []string
	Method             string
	RequiresCapability string
	CostMs             int64
	Cacheable          bool
}

// BuildEdges 聚合插件声明 → 展开边集（§10.1）。warn 用于登记退化边/空格式
//（nil 忽略）。输出排序稳定（from,to,pluginId）。
func BuildEdges(decls []PluginDecl, warn func(format string, args ...any)) []Edge {
	var out []Edge
	for _, d := range decls {
		for _, c := range d.Conversions {
			for _, rawFrom := range c.From {
				from := NormalizeFormat(rawFrom)
				if from == "" {
					if warn != nil {
						warn("插件 %s 的 conversions 边 from %q 归一化后为空，跳过", d.ID, rawFrom)
					}
					continue
				}
				for _, rawTo := range c.To {
					to := NormalizeFormat(rawTo)
					if to == "" {
						if warn != nil {
							warn("插件 %s 的 conversions 边 to %q 归一化后为空，跳过", d.ID, rawTo)
						}
						continue
					}
					cap := c.RequiresCapability
					var typ EdgeType
					switch {
					case cap == "" && from != to:
						typ = EdgeTool
					case cap != "" && from != to:
						typ = EdgeComposite
					case cap != "" && from == to:
						typ = EdgeCapability
					default:
						// 无能力且 from==to：退化自环，不产生可达性（§10.2）。
						// 集合式声明（任一侧 >1 格式）的自环对是笛卡尔展开的
						// 结构性产物（如 data-convert 的 4 格式互转集），静默
						// 跳过；单格式自环才视为声明笔误并告警（PROBLEMS 214）。
						if warn != nil && len(c.From) == 1 && len(c.To) == 1 {
							warn("插件 %s 的 conversions 边 %s→%s 无能力且格式不变（退化自环），跳过", d.ID, from, to)
						}
						continue
					}
					cost := c.CostMs
					if cost <= 0 {
						cost = EstimateCostMs(from, to) // 缺省估算（文档外扩展表）
					}
					out = append(out, Edge{
						From:               from,
						To:                 to,
						PluginID:           d.ID,
						Method:             c.Method,
						RequiresCapability: cap,
						CostMs:             cost,
						Cacheable:          c.Cacheable,
						Type:               typ,
					})
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].From != out[j].From {
			return out[i].From < out[j].From
		}
		if out[i].To != out[j].To {
			return out[i].To < out[j].To
		}
		return out[i].PluginID < out[j].PluginID
	})
	return out
}
