package models

import (
	"errors"
	"fmt"
	"sort"
	"sync"
)

// Decl 是 providesModels 聚合输入（中性结构：避免 models 反向依赖 lifecycle，
// 与 conversions.PluginDecl 同模式）。
type Decl struct {
	PluginID    string
	PluginDir   string
	ID          string
	Capability  string
	Backend     string
	Path        string
	Quant       string
	Languages   []string
	MinVramGB   int
	ColdStartMs int64
	QualityTier string
	Default     bool
	Fallbacks   []string
	Companion   bool
	DownloadURL string
	DownloadSHA string
}

// Entry 是 registry.models.list 条目（§5.6 modelSummary 全字段 + §9.5 语义）。
// Default = 解析后的当前默认（pin > 作者 default > 兜底，§9.5 优先级）。
type Entry struct {
	ID          string   `json:"id"`
	Capability  string   `json:"capability"`
	Quant       string   `json:"quant"`
	State       string   `json:"state"`
	Companion   bool     `json:"companion"`
	Default     bool     `json:"default"`
	Fallbacks   []string `json:"fallbacks"`
	DownloadURL string   `json:"downloadUrl"`
}

// entry 是内部条目（含解析所需但 list 不暴露的字段）。
type entry struct {
	Entry
	pluginID      string
	pluginDir     string
	backend       string
	path          string
	coldStartMs   int64
	minVramGB     int
	authorDefault bool
}

// Store 是模型视图与 pin 的持有者（§9.5/§9.7）。
type Store struct {
	mu      sync.RWMutex
	entries map[string]*entry // id → entry（同 id 多插件声明：首登记者优先 + warn）
	byCap   map[string][]*entry
	pins    map[string]string // capability → modelID（用户 pin，§9.5 第一档）
	active  map[string]string // capability → modelID（registry.models.switch 后运行时默认，
	//   优先级高于 pin、不持久化、重启回落 pin 解析——文档外扩展，PROBLEMS 已登记）
	probe func() (int, bool) // 显存探测注入点（测试可替换；默认 ProbeBudget）
	warn  func(string, ...any)
}

// NewStore 创建空 Store。warn 输出诊断（同 capability 多 default 等，§9.5）。
func NewStore(warn func(string, ...any)) *Store {
	return &Store{
		entries: map[string]*entry{},
		byCap:   map[string][]*entry{},
		pins:    map[string]string{},
		active:  map[string]string{},
		probe:   ProbeBudget,
		warn:    warn,
	}
}

// Rebuild 全量重建视图：聚合 decls + states（id → 加载态，缺省 unregistered）
// + 按 §9.5 优先级解析每能力 default。warn 记录聚合诊断。
func (s *Store) Rebuild(decls []Decl, states map[string]string) {
	next := map[string]*entry{}
	byCap := map[string][]*entry{}
	for _, d := range decls {
		if d.ID == "" || d.Capability == "" {
			if s.warn != nil {
				s.warn("模型声明缺 id/capability（pluginId=%s）被跳过", d.PluginID)
			}
			continue
		}
		if _, dup := next[d.ID]; dup {
			// 同 id 多插件声明：首个优先 + 诊断（文档外扩展，PROBLEMS 已记）。
			if s.warn != nil {
				s.warn("模型 %s 被多插件声明（pluginId=%s），保留首登记者", d.ID, d.PluginID)
			}
			continue
		}
		st := states[d.ID]
		if st == "" {
			st = "unregistered"
		}
		e := &entry{
			Entry: Entry{
				ID:          d.ID,
				Capability:  d.Capability,
				Quant:       d.Quant,
				State:       st,
				Companion:   d.Companion,
				Fallbacks:   append([]string(nil), d.Fallbacks...),
				DownloadURL: d.DownloadURL,
			},
			pluginID:      d.PluginID,
			pluginDir:     d.PluginDir,
			backend:       d.Backend,
			path:          d.Path,
			coldStartMs:   d.ColdStartMs,
			minVramGB:     d.MinVramGB,
			authorDefault: d.Default,
		}
		next[d.ID] = e
		byCap[d.Capability] = append(byCap[d.Capability], e)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries = next
	s.byCap = byCap
	s.resolveDefaultsLocked()
}

// resolveDefaultsLocked 按 §9.5 解析每能力 default（锁内）。
// 优先级：active（switch 运行时默认）> 用户 pin > 作者 default（唯一）
//
//	> 量化变体（宿主按显存选择，§9.6 三档；探测失败 MUST 退 fallbacks）
//	> 作者 fallbacks > 宿主兜底（同能力最快 coldStartMs）。
//
// 多个作者 default 或全无 → 兜底并记诊断；companion 不参与默认选择；
// pin 指向的模型在重建后不存在 → 忽略该 pin 并诊断。
func (s *Store) resolveDefaultsLocked() {
	budget, probed := s.probe()
	for _, es := range s.byCap {
		cap := es[0].Capability
		// 清零后重算。
		for _, e := range es {
			e.Default = false
		}
		// 第零档：switch 运行时默认（悬空忽略，同 pin）。
		if mid, ok := s.active[cap]; ok && mid != "" {
			if e := s.entries[mid]; e != nil && e.Capability == cap {
				e.Default = true
				continue
			}
			delete(s.active, cap)
			if s.warn != nil {
				s.warn("active 模型 %s 不在能力 %s 下，回落 pin 解析（§9.5）", mid, cap)
			}
		}
		// 第一档：pin。
		if pid, ok := s.pins[cap]; ok && pid != "" {
			if e := s.entries[pid]; e != nil && e.Capability == cap {
				e.Default = true
				continue
			}
			if s.warn != nil {
				s.warn("pin 的模型 %s 不在能力 %s 下，忽略该 pin（§9.5）", pid, cap)
			}
		}
		// 第二档起：作者 default（唯一）。
		var candidates []*entry // 非 companion 候选
		var authors []*entry
		for _, e := range es {
			if e.Companion {
				continue
			}
			candidates = append(candidates, e)
			if e.authorDefault {
				authors = append(authors, e)
			}
		}
		if len(authors) > 1 && s.warn != nil {
			s.warn("能力 %s 声明 %d 个 default:true（§9.5 至多一个），按最快兜底", cap, len(authors))
		}
		if len(candidates) == 0 {
			if s.warn != nil {
				s.warn("能力 %s 无非伴随模型，无默认可解析（§9.5）", cap)
			}
			continue
		}
		if len(authors) == 1 {
			// 第三/四档（§9.6 量化自动适配）：候选链 = 作者 default + fallbacks。
			chain := []*entry{authors[0]}
			for _, fid := range authors[0].Fallbacks {
				if e := s.entries[fid]; e != nil && e.Capability == cap {
					chain = append(chain, e)
				}
			}
			if probed {
				if pick := SelectQuant(budget, chain); pick != nil {
					pick.Default = true
					if pick != authors[0] && s.warn != nil {
						s.warn("能力 %s 默认 %s 量化档不满足预算 %dG，落 fallbacks 成员 %s（§9.6 不足退 fallbacks）",
							cap, authors[0].ID, budget, pick.ID)
					}
					continue
				}
				if s.warn != nil {
					s.warn("能力 %s 预算 %dG 无满足量化档的候选（§9.6 不足退 fallbacks 未命中），按最快兜底", cap, budget)
				}
				// 链未命中 → 落第五档兜底（下方公共路径）。
				if pick := fastest(candidates); pick != nil {
					pick.Default = true
				}
				continue
			}
			// 探测失败 MUST 退 fallbacks（§9.6 安全硬约束）：跳过作者 default，
			// 取 fallbacks 链首。
			if len(chain) > 1 {
				chain[1].Default = true
				if s.warn != nil {
					s.warn("能力 %s 显存探测失败，MUST 退 fallbacks：default 解析为 %s（§9.6）", cap, chain[1].ID)
				}
				continue
			}
			if s.warn != nil {
				s.warn("能力 %s 显存探测失败且无 fallbacks 链，按最快兜底（§9.6）", cap)
			}
			if pick := fastest(candidates); pick != nil {
				pick.Default = true
			}
			continue
		}
		// 多个作者 default / 全无：宿主兜底 = 同能力最快者（coldStartMs 最小）。
		if pick := fastest(candidates); pick != nil {
			pick.Default = true
			if len(authors) == 0 && s.warn != nil {
				s.warn("能力 %s 无 default:true，按最快兜底 %s（§9.5）", cap, pick.ID)
			}
		}
	}
}

// fastest 返回同能力最快者（coldStartMs 最小，§9.5 兜底口径）。
func fastest(candidates []*entry) *entry {
	var best *entry
	for _, e := range candidates {
		if best == nil || e.coldStartMs < best.coldStartMs {
			best = e
		}
	}
	return best
}

// List 返回全量条目（按 id 排序，§5.6 registry.models.list）。
func (s *Store) List() []Entry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Entry, 0, len(s.entries))
	for _, e := range s.entries {
		out = append(out, e.Entry)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// ResolveFor 返回能力 cap 的当前默认模型（§9.5 解析结果）。
func (s *Store) ResolveFor(cap string) (Entry, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, e := range s.byCap[cap] {
		if e.Default {
			return e.Entry, true
		}
	}
	return Entry{}, false
}

// ErrModelNotInCapability：pin 的 modelId 不属于该 capability。
var ErrModelNotInCapability = errors.New("modelId 不属于该 capability")

// Pin 设用户 pin（§9.5 第一档）。modelId 必须存在于该 capability 下。
// 返回 pin 后的 default 解析结果供调用方校验。
func (s *Store) Pin(capability, modelID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.entries[modelID]
	if e == nil || e.Capability != capability {
		return fmt.Errorf("%w: %s / %s", ErrModelNotInCapability, capability, modelID)
	}
	s.pins[capability] = modelID
	s.resolveDefaultsLocked()
	return nil
}

// Pins 返回 pin 快照（capability → modelID，供持久化到 registry.json）。
func (s *Store) Pins() map[string]string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]string, len(s.pins))
	for k, v := range s.pins {
		out[k] = v
	}
	return out
}

// SetPins 恢复 pin（registry.json 读回后），并重算 default。
func (s *Store) SetPins(pins map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pins = make(map[string]string, len(pins))
	for k, v := range pins {
		s.pins[k] = v
	}
	s.resolveDefaultsLocked()
}

// SetActive 设运行时 default（registry.models.switch 成功后；不持久化，
// 重启回落 pin/作者解析——文档外扩展，PROBLEMS 已登记）。modelID 须属于
// capability，否则 ErrModelNotInCapability。
func (s *Store) SetActive(capability, modelID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.entries[modelID]
	if e == nil || e.Capability != capability {
		return fmt.Errorf("%w: %s / %s", ErrModelNotInCapability, capability, modelID)
	}
	s.active[capability] = modelID
	s.resolveDefaultsLocked()
	return nil
}

// SetState 同步运行时加载态（Acquire/Release/unload 后；§9.1 kind:model）。
// 未知 id 忽略（热插拔重建间竞态防御）。
func (s *Store) SetState(id, state string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e, ok := s.entries[id]; ok {
		e.State = state
	}
}

// Info 是 Lookup 返回的模型元信息（D 段 handover/ResolveModelPath 输入）。
type Info struct {
	ID          string
	Capability  string
	Quant       string
	Backend     string
	Path        string
	PluginDir   string
	MinVramGB   int
	ColdStartMs int64
	Companion   bool
	Fallbacks   []string
	State       string
}

// Lookup 取模型元信息。
func (s *Store) Lookup(id string) (Info, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	e, ok := s.entries[id]
	if !ok {
		return Info{}, false
	}
	return Info{
		ID:          e.ID,
		Capability:  e.Capability,
		Quant:       e.Quant,
		Backend:     e.backend,
		Path:        e.path,
		PluginDir:   e.pluginDir,
		MinVramGB:   e.minVramGB,
		ColdStartMs: e.coldStartMs,
		Companion:   e.Companion,
		Fallbacks:   append([]string(nil), e.Fallbacks...),
		State:       e.State,
	}, true
}

// CapView 是 registry.capabilities.list 条目（§5.6 capabilityView）。
// Providers = 该能力提供模型声明的插件 id（default 模型所属插件排最前，
// 去重保序；M4 E 段扩展——§16.2 capability-gateway 需要 provider 插件
// 维度做 invoke 路由/降级链，而 default 字段本身保持模型 id 语义）。
type CapView struct {
	Name      string   `json:"name"`
	Default   string   `json:"default"`
	Fallbacks []string `json:"fallbacks"`
	Limit     int      `json:"limit"`
	Providers []string `json:"providers"`
}

// Capabilities 返回能力视图（§5.6：name/default/fallbacks；limit 由调用方
// 与信号量合并；providers 见 CapView 注释）。按能力名排序。
func (s *Store) Capabilities() []CapView {
	s.mu.RLock()
	defer s.mu.RUnlock()
	names := make([]string, 0, len(s.byCap))
	for cap := range s.byCap {
		names = append(names, cap)
	}
	sort.Strings(names)
	out := make([]CapView, 0, len(names))
	for _, cap := range names {
		v := CapView{Name: cap}
		var defaultPlugin string
		seen := map[string]bool{}
		for _, e := range s.byCap[cap] {
			if e.Default {
				v.Default = e.ID
				v.Fallbacks = append([]string(nil), e.Fallbacks...)
				defaultPlugin = e.pluginID
			}
		}
		// providers：default 模型所属插件排最前，其余按登记序去重。
		if defaultPlugin != "" {
			v.Providers = append(v.Providers, defaultPlugin)
			seen[defaultPlugin] = true
		}
		for _, e := range s.byCap[cap] {
			if !seen[e.pluginID] {
				v.Providers = append(v.Providers, e.pluginID)
				seen[e.pluginID] = true
			}
		}
		out = append(out, v)
	}
	return out
}
