package conversions

// cache_test：PLAN-M3 B 段判据——内容 sha256 key、TTL 过期、LRU 上限、
// Get/Put 回环。registry_test 与 cache_test 同包。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestKeyOfFileContentSemantics(t *testing.T) {
	dir := t.TempDir()
	fa := filepath.Join(dir, "a.bin")
	fb := filepath.Join(dir, "b.bin")
	if err := os.WriteFile(fa, []byte("same-content"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fb, []byte("same-content"), 0o644); err != nil {
		t.Fatal(err)
	}
	ca, _ := os.ReadFile(fa)
	cb, _ := os.ReadFile(fb)
	k1 := KeyOf("md", "pdf", []byte(`{"x":1}`), ca)
	k2 := KeyOf("md", "pdf", []byte(`{"x":1}`), cb)
	if k1 != k2 {
		t.Fatalf("同内容不同路径应同 key（拍板：内容 sha256）: %s vs %s", k1, k2)
	}
	// 不同内容 → 不同 key。
	if err := os.WriteFile(fa, []byte("other-content"), 0o644); err != nil {
		t.Fatal(err)
	}
	ca2, _ := os.ReadFile(fa)
	if KeyOf("md", "pdf", []byte(`{"x":1}`), ca2) == k1 {
		t.Fatal("不同内容应不同 key")
	}
	// 无 file / 不同 params / 不同 from/to 均影响 key。
	if KeyOf("md", "pdf", []byte(`{"x":1}`), nil) == k1 {
		t.Fatal("有/无 file 应不同 key")
	}
	if KeyOf("md", "pdf", []byte(`{"x":2}`), ca2) == KeyOf("md", "pdf", []byte(`{"x":1}`), ca2) {
		t.Fatal("params 不同应不同 key")
	}
	if KeyOf("MD", "PDF", []byte(`{"x":1}`), nil) != KeyOf("md", "pdf", []byte(`{"x":1}`), nil) {
		t.Fatal("归一化后 key 应一致")
	}
}

func TestCacheRoundtripAndTTL(t *testing.T) {
	c := NewCache(filepath.Join(t.TempDir(), "conversions"))
	key := KeyOf("md", "docx", []byte(`{"t":"hi"}`), nil)
	if _, ok := c.Get(key); ok {
		t.Fatal("空缓存不应命中")
	}
	c.Put(key, "md", "docx", []byte(`result-bytes`))
	got, ok := c.Get(key)
	if !ok || string(got) != "result-bytes" {
		t.Fatalf("回环失败: %q %v", got, ok)
	}
	// 磁盘回环：清内存后仍命中（新 Cache 实例同 root）。
	c2 := NewCache(c.rootForTest())
	got, ok = c2.Get(key)
	if !ok || string(got) != "result-bytes" {
		t.Fatalf("磁盘回环失败: %q %v", got, ok)
	}
	// TTL 过期：篡改磁盘 ts 为 8 天前 → 未命中且条目被删。
	raw, err := os.ReadFile(filepath.Join(c.rootForTest(), key+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var ent diskEntry
	if err := json.Unmarshal(raw, &ent); err != nil {
		t.Fatal(err)
	}
	ent.Ts = time.Now().Add(-8 * 24 * time.Hour)
	rewrite, _ := json.Marshal(&ent)
	if err := os.WriteFile(filepath.Join(c.rootForTest(), key+".json"), rewrite, 0o644); err != nil {
		t.Fatal(err)
	}
	c3 := NewCache(c.rootForTest())
	if _, ok := c3.Get(key); ok {
		t.Fatal("过期条目不应命中")
	}
	if _, err := os.Stat(filepath.Join(c.rootForTest(), key+".json")); !os.IsNotExist(err) {
		t.Fatal("过期条目应被删除")
	}
}

func TestCacheLRULimit(t *testing.T) {
	c := NewCache(filepath.Join(t.TempDir(), "conversions"))
	c.setCapForTest(4, 64)
	for i := 0; i < 6; i++ {
		key := KeyOf("md", "pdf", []byte(string(rune('a'+i))), nil)
		c.Put(key, "md", "pdf", []byte(string(rune('a'+i))))
	}
	if n := c.Len(); n != 4 {
		t.Fatalf("内存 LRU 上限未生效: len=%d", n)
	}
	// 最老的 a/b 已从内存淘汰（磁盘仍可回环——Get 会恢复，这是设计行为）。
	ka := KeyOf("md", "pdf", []byte("a"), nil)
	c.mu.Lock()
	_, aInMem := c.mem[ka]
	c.mu.Unlock()
	if aInMem {
		t.Fatal("最老条目应被 LRU 淘汰（内存）")
	}
	if _, ok := c.Get(KeyOf("md", "pdf", []byte("c"), nil)); !ok {
		t.Fatal("较新条目不应被淘汰")
	}
}

func TestCacheDiskLimit(t *testing.T) {
	c := NewCache(filepath.Join(t.TempDir(), "conversions"))
	c.setCapForTest(64, 5)
	for i := 0; i < 8; i++ {
		key := KeyOf("md", "pdf", []byte(string(rune('a'+i))), nil)
		c.Put(key, "md", "pdf", []byte("x"))
	}
	entries, err := os.ReadDir(c.rootForTest())
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) > 5 {
		t.Fatalf("磁盘上限未生效: %d 条目", len(entries))
	}
}
