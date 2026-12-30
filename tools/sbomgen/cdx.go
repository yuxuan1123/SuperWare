package main

// cdx.go：CycloneDX 1.5 JSON 输出（M6 C4，主格式 sbom.cdx.json；sbom.json 并存）。
// 不引第三方依赖（手写结构）；输出确定性（无时间戳/随机 serialNumber，排序稳定）。
// 字段自检：bomFormat/specVersion/components/purl/license/sha256；至少一个组件
// 含 SHA-256（对仓内可定位文件 go.mod、ui/pnpm-lock.yaml、VERSION 实测），
// 其余外部依赖不伪造 hash。

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type cdxHash struct {
	Alg     string `json:"alg"`
	Content string `json:"content"`
}

type cdxLicenseChoice struct {
	License cdxLicense `json:"license"`
}

type cdxLicense struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
}

type cdxProperty struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type cdxComponent struct {
	Type       string             `json:"type"`
	BOMRef     string             `json:"bom-ref,omitempty"`
	Name       string             `json:"name"`
	Version    string             `json:"version,omitempty"`
	PURL       string             `json:"purl,omitempty"`
	Licenses   []cdxLicenseChoice `json:"licenses,omitempty"`
	Hashes     []cdxHash          `json:"hashes,omitempty"`
	Properties []cdxProperty      `json:"properties,omitempty"`
}

type cdxMetadata struct {
	Tools     []cdxTool      `json:"tools"`
	Component cdxComponent   `json:"component"`
}

type cdxTool struct {
	Vendor  string `json:"vendor"`
	Name    string `json:"name"`
	Version string `json:"version"`
}

type cdxBOM struct {
	BOMFormat   string         `json:"bomFormat"`
	SpecVersion string         `json:"specVersion"`
	Version     int            `json:"version"`
	Metadata    cdxMetadata    `json:"metadata"`
	Components  []cdxComponent `json:"components"`
}

var knownSPDX = map[string]bool{
	"MIT": true, "Apache-2.0": true, "ISC": true, "BSD-2-Clause": true, "BSD-3-Clause": true,
	"MPL-2.0": true, "Unlicense": true, "LGPL-2.1": true, "LGPL-3.0": true,
	"GPL-2.0": true, "GPL-3.0": true, "AGPL-3.0": true, "CC0-1.0": true,
}

func cdxLicenseChoiceFor(lic string) []cdxLicenseChoice {
	l := strings.TrimSpace(lic)
	if l == "" || strings.EqualFold(l, "unknown") {
		return []cdxLicenseChoice{{License: cdxLicense{Name: "unknown"}}}
	}
	if knownSPDX[l] {
		return []cdxLicenseChoice{{License: cdxLicense{ID: l}}}
	}
	return []cdxLicenseChoice{{License: cdxLicense{Name: l}}}
}

// cdxPURL 依 ecosystem 生成 purl（Go / npm / pypi）。
func cdxPURL(c component) string {
	name := c.Name
	ver := strings.TrimSpace(c.Version)
	switch c.Ecosystem {
	case "go":
		p := "pkg:golang/" + name
		if ver != "" && ver != "unknown" {
			p += "@" + ver
		}
		return p
	case "npm":
		n := name
		if strings.HasPrefix(n, "@") {
			n = "%40" + strings.TrimPrefix(n, "@")
		}
		p := "pkg:npm/" + n
		if ver != "" && ver != "unknown" {
			p += "@" + ver
		}
		return p
	case "pypi":
		n := strings.ToLower(name)
		n = strings.ReplaceAll(n, "_", "-")
		p := "pkg:pypi/" + n
		if ver != "" && ver != "unknown" {
			p += "@" + ver
		}
		return p
	default:
		return ""
	}
}

func sha256FileHex(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

// buildCDX：从已排序组件 + 仓内锁文件生成 CycloneDX 1.5 文档。
func buildCDX(root, ver string, comps []component) (*cdxBOM, error) {
	verFileHash := ""
	if h, err := sha256FileHex(filepath.Join(root, "VERSION")); err == nil {
		verFileHash = h
	}
	metaComp := cdxComponent{
		Type:    "application",
		BOMRef:  "pkg:generic/superware@" + ver,
		Name:    "superware",
		Version: ver,
		PURL:    "pkg:generic/superware@" + ver,
		Licenses: []cdxLicenseChoice{{License: cdxLicense{Name: "unknown"}}},
		Properties: []cdxProperty{
			{Name: "superware:ecosystem", Value: "application"},
		},
	}
	if verFileHash != "" {
		metaComp.Hashes = []cdxHash{{Alg: "SHA-256", Content: verFileHash}}
	}

	var out []cdxComponent
	for _, c := range comps {
		cc := cdxComponent{
			Type:     "library",
			Name:     c.Name,
			Version:  c.Version,
			PURL:     cdxPURL(c),
			Licenses: cdxLicenseChoiceFor(c.License),
			Properties: []cdxProperty{
				{Name: "superware:ecosystem", Value: c.Ecosystem},
				{Name: "superware:source", Value: c.Source},
			},
		}
		if c.Scope != "" {
			cc.Properties = append(cc.Properties, cdxProperty{Name: "superware:scope", Value: c.Scope})
		}
		if c.ReplacedBy != "" {
			cc.Properties = append(cc.Properties, cdxProperty{Name: "superware:replacedBy", Value: c.ReplacedBy})
		}
		if cc.PURL != "" {
			cc.BOMRef = cc.PURL
		} else {
			cc.BOMRef = "superware:component:" + c.Ecosystem + ":" + c.Name + "@" + c.Version
		}
		out = append(out, cc)
	}
	// 仓内可定位文件的 SHA-256（真实性可复核；文件缺失则跳过）。
	for _, rel := range []string{"go.mod", "ui/pnpm-lock.yaml", "VERSION"} {
		p := filepath.Join(root, filepath.FromSlash(rel))
		h, err := sha256FileHex(p)
		if err != nil {
			continue
		}
		fi, _ := os.Stat(p)
		size := int64(0)
		if fi != nil {
			size = fi.Size()
		}
		out = append(out, cdxComponent{
			Type:    "file",
			BOMRef:  "file:" + rel,
			Name:    rel,
			Version: fmt.Sprintf("%d", size),
			Hashes:  []cdxHash{{Alg: "SHA-256", Content: h}},
			Properties: []cdxProperty{
				{Name: "superware:role", Value: "repo-lockfile"},
			},
		})
	}
	bom := &cdxBOM{
		BOMFormat:   "CycloneDX",
		SpecVersion: "1.5",
		Version:     1,
		Metadata: cdxMetadata{
			Tools:     []cdxTool{{Vendor: "superware", Name: "sbomgen", Version: ver}},
			Component: metaComp,
		},
		Components: out,
	}
	return bom, nil
}

// validateCDX：字段自检（CI/生成期；失败即错）。
func validateCDX(b *cdxBOM) error {
	if b.BOMFormat != "CycloneDX" {
		return fmt.Errorf("bomFormat != CycloneDX: %q", b.BOMFormat)
	}
	if b.SpecVersion != "1.5" {
		return fmt.Errorf("specVersion != 1.5: %q", b.SpecVersion)
	}
	if len(b.Components) == 0 {
		return fmt.Errorf("components 为空")
	}
	if b.Metadata.Component.Name == "" || b.Metadata.Component.Version == "" || b.Metadata.Component.PURL == "" {
		return fmt.Errorf("metadata.component 缺 name/version/purl")
	}
	hasSHA := len(b.Metadata.Component.Hashes) > 0
	for i, c := range b.Components {
		if c.Name == "" || c.Type == "" {
			return fmt.Errorf("components[%d] 缺 name/type", i)
		}
		if c.Type == "library" {
			if c.PURL == "" || !strings.HasPrefix(c.PURL, "pkg:") {
				return fmt.Errorf("components[%d] %s 缺合法 purl: %q", i, c.Name, c.PURL)
			}
			if len(c.Licenses) == 0 || (c.Licenses[0].License.ID == "" && c.Licenses[0].License.Name == "") {
				return fmt.Errorf("components[%d] %s 缺 license", i, c.Name)
			}
		}
		for _, h := range c.Hashes {
			if h.Alg != "SHA-256" || len(h.Content) != 64 {
				return fmt.Errorf("components[%d] %s hash 非法", i, c.Name)
			}
			hasSHA = true
		}
	}
	for _, h := range b.Metadata.Component.Hashes {
		if h.Alg != "SHA-256" || len(h.Content) != 64 {
			return fmt.Errorf("metadata.component hash 非法")
		}
	}
	if !hasSHA {
		return fmt.Errorf("sbom 无任何 SHA-256 字段")
	}
	return nil
}

// 保持排序稳定（与 sbom.json 一致的组件序 + 文件组件固定序）。
func sortCDXComponents(cs []cdxComponent) {
	sort.SliceStable(cs, func(i, j int) bool { return cs[i].BOMRef < cs[j].BOMRef })
}
