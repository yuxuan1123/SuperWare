package main

// node.go：ui 侧 pnpm 生产依赖树（pnpm list --prod --json --depth Infinity）。

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type nodeDep struct {
	Version      string              `json:"version"`
	Resolved     string              `json:"resolved"`
	Path         string              `json:"path"`
	Dependencies map[string]*nodeDep `json:"dependencies"`
}

type nodeProject struct {
	Name         string              `json:"name"`
	Version      string              `json:"version"`
	Dependencies map[string]*nodeDep `json:"dependencies"`
}

func nodeComponents(root string) ([]component, error) {
	cmd := exec.Command("pnpm", "-C", "ui", "list", "--prod", "--json", "--depth", "Infinity")
	cmd.Dir = root
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("pnpm -C ui list --prod: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	var projects []nodeProject
	if err := json.Unmarshal(stdout.Bytes(), &projects); err != nil {
		return nil, fmt.Errorf("解析 pnpm list 输出: %w", err)
	}

	return collectNodeComponents(projects, nodeLicense), nil
}

// collectNodeComponents：把 pnpm 依赖树拍平成组件清单（M6-C4 返修）。
//
// 关键：组件去重（seen）与子依赖遍历必须解耦——即使某 key 已被记录，也
// 必须无条件 walk(d.Dependencies)。pnpm 树里同一包（name@version|path）可能
// 出现多份：一份带 dependencies（如 react 下的 loose-envify → js-tokens），
// 另一份同 path 无子依赖（react-dom/scheduler 下）。map 遍历顺序随机；若在
// seen 命中时连子遍历一起跳过，会随机丢组件（js-tokens@4.0.0）。故去重只
// 影响 out 追加，不影响子树展开。
func collectNodeComponents(projects []nodeProject, licenseFn func(string) string) []component {
	if licenseFn == nil {
		licenseFn = func(string) string { return "unknown" }
	}
	seen := map[string]bool{}
	var out []component
	var walk func(deps map[string]*nodeDep)
	walk = func(deps map[string]*nodeDep) {
		for name, d := range deps {
			if d == nil || name == "" {
				continue
			}
			key := name + "@" + d.Version
			if d.Path != "" {
				key += "|" + d.Path
			}
			if !seen[key] {
				seen[key] = true
				c := component{
					Name:      name,
					Version:   d.Version,
					Ecosystem: "npm",
					Source:    d.Resolved,
					License:   licenseFn(d.Path),
					Scope:     "production",
					UsedBy:    []string{"ui"},
				}
				if c.Version == "" {
					c.Version = "unknown"
				}
				if c.Source == "" {
					c.Source = "npm (resolved URL 不可用)"
				}
				out = append(out, c)
			}
			// 无条件展开子依赖（即使节点已记录）。
			walk(d.Dependencies)
		}
	}
	for _, p := range projects {
		walk(p.Dependencies)
	}
	return out
}

func nodeLicense(dir string) string {
	if dir == "" {
		return "unknown"
	}
	raw, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err == nil {
		var meta struct {
			License json.RawMessage `json:"license"`
		}
		if json.Unmarshal(raw, &meta) == nil && len(meta.License) > 0 {
			var s string
			if json.Unmarshal(meta.License, &s) == nil && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
			var obj struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(meta.License, &obj) == nil && strings.TrimSpace(obj.Type) != "" {
				return strings.TrimSpace(obj.Type)
			}
		}
	}
	return detectLicenseDir(dir)
}
