package lifecycle

// normalizeCombo 单测（§12.5 MOD_ORDER/FKEYS/NAMED_KEYS/KEY_ALIAS；
// 与 ui/src/main/hotkeys.test.ts 用例逐字对齐，M4 G 段裁决 #4 内核单源）。

import "testing"

func TestNormalizeCombo(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		// MOD_ORDER 排序。
		{"Alt+M", "Alt+M", true},
		{"Shift+Ctrl+K", "Ctrl+Shift+K", true},
		{"Super+Alt+T", "Alt+Super+T", true},
		// KEY_ALIAS。
		{"CmdOrCtrl+P", "CommandOrControl+P", true},
		{"Cmd+P", "CommandOrControl+P", true},
		{"Esc", "Escape", true},
		{"Enter", "Return", true},
		{"Win+L", "Super+L", true},
		{"plus", "Plus", true},
		// FKEYS。
		{"F1", "F1", true},
		{"F24", "F24", true},
		{"F25", "", false},
		// 单键。
		{"A", "A", true},
		{"9", "9", true},
		{"CapsLock", "", false},
		// 非法。
		{"Ctrl", "", false},
		{"Ctrl+Shift", "", false},
		{"Ctrl+A+B", "", false},
		{"", "", false},
		{"   ", "", false},
		// 空白分隔等价 + 别名混合。
		{"Ctrl Shift K", "Ctrl+Shift+K", true},
		{"Shift+Shift+K", "Shift+K", true},
	}
	for _, c := range cases {
		got, ok := normalizeCombo(c.in)
		if ok != c.ok || (c.ok && got != c.want) {
			t.Errorf("normalizeCombo(%q) = (%q, %v)，want (%q, %v)", c.in, got, ok, c.want, c.ok)
		}
	}
}
