package main

import (
	"encoding/json"
	"sort"
	"testing"
)

// sharedTreeFixture：复现 M6-C4 缺陷的最小 pnpm 树——
// loose-envify@1.4.0（同 path）在 react 下带子依赖 js-tokens@4.0.0，
// 在 react-dom / scheduler 下无子依赖。map 遍历顺序随机：若去重命中时跳过
// 子遍历，js-tokens 会随机丢失。修复后无论访问顺序如何都必须出现。
func sharedTreeFixture() []nodeProject {
	leaf := func() *nodeDep {
		return &nodeDep{Version: "1.4.0", Path: "/nm/loose-envify"}
	}
	withChild := leaf()
	withChild.Dependencies = map[string]*nodeDep{
		"js-tokens": {Version: "4.0.0", Path: "/nm/js-tokens"},
	}
	withoutChild := leaf()
	withoutChild.Dependencies = map[string]*nodeDep{}
	return []nodeProject{{
		Name: "ui",
		Dependencies: map[string]*nodeDep{
			"react": {
				Version: "18.3.1", Path: "/nm/react",
				Dependencies: map[string]*nodeDep{"loose-envify": withChild},
			},
			"react-dom": {
				Version: "18.3.1", Path: "/nm/react-dom",
				Dependencies: map[string]*nodeDep{"loose-envify": withoutChild},
			},
			"scheduler": {
				Version: "0.23.2", Path: "/nm/scheduler",
				Dependencies: map[string]*nodeDep{"loose-envify": leaf()},
			},
		},
	}}
}

// TestCollectNodeComponentsSharedChildNotLost：锁住「去重不得跳过子遍历」缺陷。
// 固定 map 种子不可控，重复 200 次以覆盖随机访问顺序（修复前几乎必红）。
func TestCollectNodeComponentsSharedChildNotLost(t *testing.T) {
	for iter := 0; iter < 200; iter++ {
		comps := collectNodeComponents(sharedTreeFixture(), nil)
		names := map[string]bool{}
		for _, c := range comps {
			names[c.Name+"@"+c.Version] = true
		}
		for _, want := range []string{
			"react@18.3.1", "react-dom@18.3.1", "scheduler@0.23.2",
			"loose-envify@1.4.0", "js-tokens@4.0.0",
		} {
			if !names[want] {
				t.Fatalf("iter=%d 丢失组件 %s（got %v）", iter, want, names)
			}
		}
		// loose-envify 同 key 去重后只应出现 1 次。
		cnt := 0
		for _, c := range comps {
			if c.Name == "loose-envify" {
				cnt++
			}
		}
		if cnt != 1 || len(comps) != 5 {
			t.Fatalf("iter=%d 组件数/去重异常: loose=%d total=%d", iter, cnt, len(comps))
		}
	}
}

// TestCollectNodeComponentsStable：nodeComponents 输出稳定性（固定 50 次，
// 排序后序列化完全一致；可配合 -count=50）。
func TestCollectNodeComponentsStable(t *testing.T) {
	var baseline string
	for iter := 0; iter < 50; iter++ {
		comps := collectNodeComponents(sharedTreeFixture(), func(string) string { return "MIT" })
		sort.Slice(comps, func(i, j int) bool {
			if comps[i].Name != comps[j].Name {
				return comps[i].Name < comps[j].Name
			}
			return comps[i].Version < comps[j].Version
		})
		raw, err := json.Marshal(comps)
		if err != nil {
			t.Fatal(err)
		}
		if iter == 0 {
			baseline = string(raw)
			continue
		}
		if string(raw) != baseline {
			t.Fatalf("iter=%d 输出不稳定:\n%s\nvs\n%s", iter, raw, baseline)
		}
	}
}
