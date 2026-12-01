package models

import (
	"os"
	"path/filepath"
	"testing"
)

// mkState 建临时 state 目录。
func mkState(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	return d
}

func TestResolveLevels(t *testing.T) {
	root := t.TempDir()

	// 第 4 档兜底：无设置/环境/目录/迁移 → default（<root>/models）。
	{
		r := Resolve(root, "", "", nil)
		if r.Source != SourceDefault || r.Dir != filepath.Join(root, "models") {
			t.Fatalf("四级全缺应 default：%+v", r)
		}
	}

	// 第 3 档：<root>/models 存在 → bundled。
	{
		if err := os.MkdirAll(filepath.Join(root, "models"), 0o755); err != nil {
			t.Fatal(err)
		}
		r := Resolve(root, "", "", nil)
		if r.Source != SourceBundled || r.Dir != filepath.Join(root, "models") {
			t.Fatalf("目录存在应 bundled：%+v", r)
		}
	}

	// 第 4 档：目录不存在 + 迁移登记 Root → migrated。
	{
		state := mkState(t)
		m := &Map{Root: `D:\old\models`}
		if err := SaveMap(state, m); err != nil {
			t.Fatal(err)
		}
		got, err := LoadMap(state)
		if err != nil {
			t.Fatal(err)
		}
		r := Resolve(root+"-nomodels", "", "", got)
		if r.Source != SourceMigrate || r.Dir != `D:\old\models` {
			t.Fatalf("迁移登记应 migrated：%+v", r)
		}
	}

	// 第 2 档：环境变量覆盖前两档。
	{
		r := Resolve(root, "", `E:\env-models`, nil)
		if r.Source != SourceEnv || r.Dir != `E:\env-models` {
			t.Fatalf("环境变量应 env：%+v", r)
		}
	}

	// 第 1 档：用户设置最高优先（覆盖环境变量与目录）。
	{
		r := Resolve(root, `F:\user-models`, `E:\env-models`, nil)
		if r.Source != SourceConfig || r.Dir != `F:\user-models` {
			t.Fatalf("用户设置应 config 且最高优先：%+v", r)
		}
	}

	// 相对路径：用户设置/环境相对 rootDir 绝对化（文档外扩展）。
	{
		r := Resolve(root, "rel-models", "", nil)
		if r.Dir != filepath.Join(root, "rel-models") {
			t.Fatalf("相对设置应相对 rootDir：%+v", r)
		}
		r = Resolve(root, "", "env-rel", nil)
		if r.Dir != filepath.Join(root, "env-rel") {
			t.Fatalf("相对环境变量应相对 rootDir：%+v", r)
		}
	}

	// 空串/纯空白 = 未设。
	{
		r := Resolve(root, "   ", "  ", nil)
		if r.Source != SourceBundled {
			t.Fatalf("纯空白应视为未设：%+v", r)
		}
	}
}

func TestRegisterMigration(t *testing.T) {
	state := mkState(t)

	// 首次登记：old 为空 → 只写 Root 不记流水。
	m1, err := RegisterMigration(state, "", `E:\new1`)
	if err != nil {
		t.Fatal(err)
	}
	if m1.Root != `E:\new1` || len(m1.History) != 0 {
		t.Fatalf("首次登记应无流水：%+v", m1)
	}

	// 旧→新：记流水。
	m2, err := RegisterMigration(state, `E:\new1`, `E:\new2`)
	if err != nil {
		t.Fatal(err)
	}
	if len(m2.History) != 1 || m2.History[0].Old != `E:\new1` || m2.History[0].New != `E:\new2` {
		t.Fatalf("应记 old→new 流水：%+v", m2)
	}

	// 同值：不记流水。
	m3, err := RegisterMigration(state, `E:\new2`, `E:\new2`)
	if err != nil {
		t.Fatal(err)
	}
	if len(m3.History) != 1 {
		t.Fatalf("同值不应记流水：%+v", m3)
	}

	// 持久化回读一致。
	got, err := LoadMap(state)
	if err != nil {
		t.Fatal(err)
	}
	if got.Root != `E:\new2` || len(got.History) != 1 {
		t.Fatalf("回读不一致：%+v", got)
	}
}

func TestRegisterMigrationHistoryCap(t *testing.T) {
	state := mkState(t)
	var err error
	prev := ""
	for i := 0; i < 25; i++ {
		cur := "E:\\m" + string(rune('a'+i))
		_, err = RegisterMigration(state, prev, cur)
		if err != nil {
			t.Fatal(err)
		}
		prev = cur
	}
	got, err := LoadMap(state)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.History) != 20 {
		t.Fatalf("流水应裁剪至 20：got %d", len(got.History))
	}
}
