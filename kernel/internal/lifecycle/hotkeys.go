// hotkeys.go：组合键归一化（§12.5 MOD_ORDER/FKEYS/NAMED_KEYS/KEY_ALIAS）。
// 单源口径（M4 G 段裁决 #4）：用户覆盖（hotkeys.set）由内核归一化后落盘，
// 宿主 globalShortcut 注册用 hotkeys.get 回读值；宿主 TS 侧 normalizeCombo
// 仅用于 manifest 声明的本地注册，规则与本文件逐字对齐。
package lifecycle

import "strings"

// modOrder 修饰键归一化顺序（§12.5）：Ctrl → Alt → Shift → Super。
var modOrder = []string{"Ctrl", "Alt", "Shift", "Super"}

// keyAlias 命名键别名（§12.5 KEY_ALIAS）：manifest 写法 → accelerator 键名。
var keyAlias = map[string]string{
	"Esc":       "Escape",
	"Enter":     "Return",
	"CmdOrCtrl": "CommandOrControl",
	"Command":   "CommandOrControl",
	"Cmd":       "CommandOrControl",
	"Win":       "Super",
	"plus":      "Plus",
	"Plus":      "Plus",
	"Minus":     "Minus",
}

// namedKeys 无修饰单键合法命名键（§12.5 NAMED_KEYS）。
var namedKeys = map[string]bool{
	"Escape": true, "Space": true, "Tab": true, "Return": true,
	"Backspace": true, "Delete": true, "Insert": true, "Home": true,
	"End": true, "PageUp": true, "PageDown": true, "Up": true,
	"Down": true, "Left": true, "Right": true, "Plus": true, "Minus": true,
}

func isFKey(k string) bool {
	if len(k) != 2 && len(k) != 3 {
		return false
	}
	if k[0] != 'F' {
		return false
	}
	n := 0
	for i := 1; i < len(k); i++ {
		if k[i] < '0' || k[i] > '9' {
			return false
		}
		n = n*10 + int(k[i]-'0')
	}
	return n >= 1 && n <= 24
}

func isSingleAlphaNum(k string) bool {
	if len(k) != 1 {
		return false
	}
	c := k[0]
	return (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

// normalizeCombo manifest combo（"Alt+M"、"Ctrl+Shift+K"、"CmdOrCtrl+P"）
// → accelerator 归一形态（§12.5）。非法组合 → ok=false。
func normalizeCombo(combo string) (string, bool) {
	combo = strings.TrimSpace(combo)
	if combo == "" {
		return "", false
	}
	raw := strings.FieldsFunc(combo, func(r rune) bool { return r == '+' || r == ' ' || r == '\t' })
	parts := make([]string, 0, len(raw))
	for _, p := range raw {
		if p == "" {
			continue
		}
		if v, ok := keyAlias[p]; ok {
			p = v
		}
		parts = append(parts, p)
	}
	if len(parts) == 0 {
		return "", false
	}
	mods := []string{}
	key := ""
	hasKey := false
	for _, p := range parts {
		switch p {
		case "CommandOrControl", "Ctrl", "Alt", "Shift", "Super":
			dup := false
			for _, m := range mods {
				if m == p {
					dup = true
				}
			}
			if !dup {
				mods = append(mods, p)
			}
		default:
			if hasKey {
				return "", false // 多主键
			}
			key = p
			hasKey = true
		}
	}
	if !hasKey {
		return "", false // 裸修饰键
	}
	if len(mods) == 0 {
		if !isFKey(key) && !namedKeys[key] && !isSingleAlphaNum(key) {
			return "", false
		}
		return key, true
	}
	ordered := []string{}
	for _, m := range modOrder {
		for _, mm := range mods {
			if mm == m {
				ordered = append(ordered, m)
			}
		}
	}
	hasCmdOrCtrl := false
	for _, m := range mods {
		if m == "CommandOrControl" {
			hasCmdOrCtrl = true
		}
	}
	hasCtrl := false
	for _, m := range ordered {
		if m == "Ctrl" {
			hasCtrl = true
		}
	}
	if hasCmdOrCtrl && !hasCtrl {
		ordered = append(ordered, "CommandOrControl")
	}
	return strings.Join(append(ordered, key), "+"), true
}
