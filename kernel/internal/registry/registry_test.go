package registry

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestOpenMissingInitializes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "registry.json")
	r, err := Open(path)
	if err != nil {
		t.Fatalf("Open 缺失文件应初始化空表: %v", err)
	}
	snap := r.Snapshot()
	if snap.SchemaVersion != CurrentSchemaVersion {
		t.Fatalf("schemaVersion = %d, want %d", snap.SchemaVersion, CurrentSchemaVersion)
	}
	if len(snap.Plugins) != 0 || len(snap.Resources) != 0 {
		t.Fatalf("空表应无条目")
	}
}

func TestMutateAndAtomicPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "registry.json")
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	err = r.Mutate(func(d *Data) error {
		d.Plugins["oct.a"] = PluginRec{Version: "1.0.0", State: "registered", InstalledAt: time.Now()}
		return nil
	})
	if err != nil {
		t.Fatalf("Mutate: %v", err)
	}
	// 重新 Open 验证原子写落盘（§6.8 tmp+rename）。
	r2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	rec, ok := r2.Snapshot().Plugins["oct.a"]
	if !ok || rec.Version != "1.0.0" {
		t.Fatalf("持久化读取 = %+v", r2.Snapshot().Plugins)
	}
}

func TestMutateErrorNoWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "registry.json")
	r, _ := Open(path)
	_ = r.Mutate(func(d *Data) error {
		d.Plugins["oct.b"] = PluginRec{State: "running"}
		return nil
	})
	err := r.Mutate(func(d *Data) error {
		d.Plugins["oct.b"] = PluginRec{State: "hacked"}
		return os.ErrInvalid // 模拟事务失败
	})
	if err == nil {
		t.Fatal("事务失败应返回错误")
	}
	r2, _ := Open(path)
	if r2.Snapshot().Plugins["oct.b"].State != "running" {
		t.Fatal("事务失败不应落盘")
	}
}

func TestHigherSchemaVersionRejected(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "registry.json")
	_ = os.WriteFile(path, []byte(`{"schemaVersion":3,"plugins":{},"resources":{}}`), 0o644)
	if _, err := Open(path); err == nil {
		t.Fatal("未知高版本应拒载（§6.8）")
	}
}

func TestAuditKeepsLast20(t *testing.T) {
	rec := &PluginRec{}
	for i := 0; i < 25; i++ {
		AppendAudit(rec, "evt", "detail")
	}
	if len(rec.Audit) != 20 {
		t.Fatalf("audit 应裁剪到 20 条，got %d", len(rec.Audit))
	}
	if rec.Audit[0].Evt != "evt" || rec.Audit[0].Detail != "detail" {
		t.Fatal("audit 条目结构异常")
	}
}

func TestConcurrentMutate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "registry.json")
	r, _ := Open(path)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_ = r.Mutate(func(d *Data) error {
				rec := d.Plugins["oct.c"]
				AppendAudit(&rec, "spawn", "")
				d.Plugins["oct.c"] = rec
				return nil
			})
		}(i)
	}
	wg.Wait()
	r2, _ := Open(path)
	if got := len(r2.Snapshot().Plugins["oct.c"].Audit); got != 20 {
		t.Fatalf("并发 Mutate 后 audit = %d（应 20，且无数据竞争损坏）", got)
	}
}
