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
			if seen[key] {
				continue
			}
			seen[key] = true
			c := component{
				Name:      name,
				Version:   d.Version,
				Ecosystem: "npm",
				Source:    d.Resolved,
				License:   nodeLicense(d.Path),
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
			walk(d.Dependencies)
		}
	}
	for _, p := range projects {
		walk(p.Dependencies)
	}
	return out, nil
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
