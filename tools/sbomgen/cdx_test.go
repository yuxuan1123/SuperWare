package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestBuildCDXFieldsAndDeterministic(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "VERSION"), []byte("2.0.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module superware\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	comps := []component{
		{Name: "github.com/gorilla/websocket", Version: "v1.5.3", Ecosystem: "go", Source: "go module: x", License: "BSD-2-Clause", Scope: "required"},
		{Name: "@vitejs/plugin-react", Version: "4.3.0", Ecosystem: "npm", Source: "npm", License: "MIT", Scope: "production"},
		{Name: "some_pkg", Version: "1.0", Ecosystem: "pypi", Source: "pypi", License: "unknown"},
	}
	b1, err := buildCDX(root, "2.0.0", comps)
	if err != nil {
		t.Fatal(err)
	}
	sortCDXComponents(b1.Components)
	if err := validateCDX(b1); err != nil {
		t.Fatalf("validateCDX: %v", err)
	}
	raw1, _ := json.MarshalIndent(b1, "", "  ")
	raw1 = append(raw1, '\n')
	b2, _ := buildCDX(root, "2.0.0", comps)
	sortCDXComponents(b2.Components)
	raw2, _ := json.MarshalIndent(b2, "", "  ")
	raw2 = append(raw2, '\n')
	if !bytes.Equal(raw1, raw2) {
		t.Fatal("重复生成 CycloneDX 字节不一致")
	}
	var doc map[string]any
	if err := json.Unmarshal(raw1, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["bomFormat"] != "CycloneDX" || doc["specVersion"] != "1.5" {
		t.Fatalf("bomFormat/specVersion 不符: %+v", doc)
	}
	// 组件字段 + file 组件 sha256 与实测一致。
	wantGoPurl := "pkg:golang/github.com/gorilla/websocket@v1.5.3"
	wantNpmPurl := "pkg:npm/%40vitejs/plugin-react@4.3.0"
	wantPyPurl := "pkg:pypi/some-pkg@1.0"
	var purls, fileHashes = map[string]bool{}, map[string]string{}
	for _, c := range b1.Components {
		if c.Type == "library" {
			purls[c.PURL] = true
			if len(c.Licenses) == 0 {
				t.Fatalf("%s 缺 licenses", c.Name)
			}
		}
		for _, h := range c.Hashes {
			if h.Alg == "SHA-256" {
				fileHashes[c.Name] = h.Content
			}
		}
	}
	for _, p := range []string{wantGoPurl, wantNpmPurl, wantPyPurl} {
		if !purls[p] {
			t.Fatalf("缺 purl %s（got %v）", p, purls)
		}
	}
	gomod, _ := os.ReadFile(filepath.Join(root, "go.mod"))
	sum := sha256.Sum256(gomod)
	if fileHashes["go.mod"] != hex.EncodeToString(sum[:]) {
		t.Fatalf("go.mod sha256 不符: %s", fileHashes["go.mod"])
	}
}
