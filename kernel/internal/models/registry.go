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
	backend       string
	path          string
	coldStartMs   int64
	authorDefault bool
}

// Store 是模型视图与 pin 的持有者（§9.5/§9.7）。
type Store struct {
	mu      sync.RWMutex
	entries map[string]*entry // id → entry（同 id 多插件声明：首登记者优先 + warn）
	byCap   map[string][]*entry
	pins    map[string]string // capability → modelID（用户 pin，§9.5 第一档）
	warn    func(string, ...any)
}

// NewStore 创建空 Store。warn 输出诊断（同 capability 多 default 等，§9.5）。
func NewStore(warn func(string, ...any)) *Store {
	return &Store{
		entries: map[string]*entry{},
		byCap:   map[string][]*entry{},
		pins:    map[string]string{},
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
			backend:       d.Backend,
			path:          d.Path,
			coldStartMs:   d.ColdStartMs,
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
// 优先级：用户 pin > 作者 default（唯一）> 宿主兜底（同能力最快 coldStartMs）。
// 多个作者 default 或全无 → 兜底并记诊断；companion 不参与默认选择；
// pin 指向的模型在重建后不存在 → 忽略该 pin 并诊断。
func (s *Store) resolveDefaultsLocked() {
	for _, es := range s.byCap {
		cap := es[0].Capability
		// 清零后重算。
		for _, e := range es {
			e.Default = false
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
		// 第二档：作者 default:true 唯一。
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
		if len(authors) == 1 {
			authors[0].Default = true
			continue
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
		// 第三档（C 段面）：宿主兜底 = 同能力最快者（coldStartMs 最小）。
		// 量化变体档（§9.5 第 3 档）随 D 段显存选择落地。
		best := candidates[0]
		for _, e := range candidates[1:] {
			if e.coldStartMs < best.coldStartMs {
				best = e
			}
		}
		best.Default = true
		if len(authors) == 0 && s.warn != nil {
			s.warn("能力 %s 无 default:true，按最快兜底 %s（§9.5）", cap, best.ID)
		}
	}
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
