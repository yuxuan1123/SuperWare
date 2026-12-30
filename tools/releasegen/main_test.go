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

func TestGenerateFieldsAndSHA256(t *testing.T) {
	dist := t.TempDir()
	setup := filepath.Join(dist, "SuperWare-Setup-2.0.0.exe")
	portable := filepath.Join(dist, "SuperWare-Portable-2.0.0.exe")
	if err := os.WriteFile(setup, []byte("SETUP-BYTES"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(portable, []byte("PORTABLE-BYTES-123"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dist, "other.tmp"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	mf, err := Generate(dist, "2.0.0", "stable", "2026-12-30T00:00:00Z", "notes")
	if err != nil {
		t.Fatal(err)
	}
	if mf.Schema != "superware-update/1" || mf.Version != "2.0.0" || len(mf.Files) != 2 {
		t.Fatalf("manifest 字段不符: %+v", mf)
	}
	for _, f := range mf.Files {
		raw, err := os.ReadFile(filepath.Join(dist, f.Name))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(raw)
		if f.SHA256 != hex.EncodeToString(sum[:]) {
			t.Fatalf("%s sha256 不符: %s vs 实测 %x", f.Name, f.SHA256, sum)
		}
		if f.Size != int64(len(raw)) {
			t.Fatalf("%s size 不符: %d vs %d", f.Name, f.Size, len(raw))
		}
	}
	// JSON 字段自检 + 重复运行字节一致。
	b1, err := render(mf)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(b1, &decoded); err != nil {
		t.Fatalf("manifest 非合法 JSON: %v", err)
	}
	if decoded["schema"] != "superware-update/1" {
		t.Fatalf("schema 字段缺失: %+v", decoded)
	}
	mf2, err := Generate(dist, "2.0.0", "stable", "2026-12-30T00:00:00Z", "notes")
	if err != nil {
		t.Fatal(err)
	}
	b2, _ := render(mf2)
	if !bytes.Equal(b1, b2) {
		t.Fatal("重复运行 manifest 字节不一致")
	}
}

func TestGenerateRejectsEmptyDist(t *testing.T) {
	if _, err := Generate(t.TempDir(), "2.0.0", "stable", "t", ""); err == nil {
		t.Fatal("空 dist 应报错")
	}
}
