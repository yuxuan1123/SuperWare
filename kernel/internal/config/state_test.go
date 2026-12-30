package config

import (
	"path/filepath"
	"testing"
)

// TestStateDirResolution（M6 C2）：状态根单一路径解析口径。
func TestStateDirResolution(t *testing.T) {
	root := filepath.Join("D:", "app", "resources")
	plain := filepath.Join("D:", "app", "repo")
	t.Setenv("OCT_STATE_ROOT", "")
	t.Setenv("OCT_PORTABLE", "")

	if got, want := StateDir(plain), filepath.Join(plain, "state"); got != want {
		t.Fatalf("默认状态根 = %q（应 %q）", got, want)
	}
	t.Setenv("OCT_PORTABLE", "1")
	if got, want := StateDir(root), filepath.Join("D:", "app", "state"); got != want {
		t.Fatalf("便携 resources 布局状态根 = %q（应 %q）", got, want)
	}
	if got, want := StateDir(plain), filepath.Join(plain, "state"); got != want {
		t.Fatalf("便携非 resources 布局状态根 = %q（应 %q）", got, want)
	}
	override := filepath.Join("E:", "custom-state")
	t.Setenv("OCT_STATE_ROOT", override)
	if got := StateDir(root); got != override {
		t.Fatalf("OCT_STATE_ROOT 应优先，got %q", got)
	}
}
