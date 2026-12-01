package models

import (
	"path/filepath"
	"testing"
)

// 路径归属裁决方案 B 的单测（2026-12-01 拍板）：
// 默认 models-root；./ 插件内相对；绝对/越界拒绝；env: 放行；a/../b 合法。
func TestClassifyModelPath(t *testing.T) {
	cases := []struct {
		name    string
		path    string
		want    Kind
		wantErr bool
	}{
		// 合法：默认相对 models-root。
		{"默认相对", "qwen2.5-7b/q4_K_M/", KindModelsRoot, false},
		{"默认相对反斜杠", `qwen2.5-7b\q4_K_M\`, KindModelsRoot, false},
		{"段内往返", "a/../b", KindModelsRoot, false},
		// 合法：./ 插件内相对。
		{"./ 正斜杠", "./models/det.onnx", KindPluginRelative, false},
		{".\\ 反斜杠", `.\models\det.onnx`, KindPluginRelative, false},
		{"插件内往返", "./a/../det.onnx", KindPluginRelative, false},
		// 合法：env: 放行（语义挂后续里程碑待议）。
		{"env 前缀", "env:ORT_PATH", KindEnvRef, false},
		// 拒绝：绝对路径。
		{"盘符反斜杠", `C:\weights\x.gguf`, 0, true},
		{"盘符正斜杠", "C:/weights/x.gguf", 0, true},
		{"小写盘符", `d:\w\x`, 0, true},
		{"驱动器相对", "d:rives/x", 0, true},
		{"根正斜杠", "/weights/x", 0, true},
		{"根反斜杠", `\weights\x`, 0, true},
		{"UNC", `\\server\share\x`, 0, true},
		{"双正斜杠", "//server/share/x", 0, true},
		// 拒绝：越界。
		{"默认越界", "../x", 0, true},
		{"插件内越界", "./../x", 0, true},
		{"深层越界", "a/../../x", 0, true},
		{"反斜杠越界", `..\x`, 0, true},
		// 拒绝：空。
		{"空路径", "", 0, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			kind, err := ClassifyModelPath(c.path)
			if c.wantErr {
				if err == nil {
					t.Fatalf("%q 应拒绝，got kind=%v", c.path, kind)
				}
				return
			}
			if err != nil {
				t.Fatalf("%q 应合法: %v", c.path, err)
			}
			if kind != c.want {
				t.Fatalf("%q kind = %v（应 %v）", c.path, kind, c.want)
			}
		})
	}
}

// TestResolveModelPath：D 段 ResolveModelPath 复用 ClassifyModelPath 单一来源
// （拍板补充 ①/②）。KindModelsRoot → models-root；KindPluginRelative →
// pluginDir；KindEnvRef → 明确错误（不实现 env: 解析）。
func TestResolveModelPath(t *testing.T) {
	root := Root{Dir: `C:\models`}
	pluginDir := `C:\plugins\oct.demo`
	cases := []struct {
		name string
		path string
		want string
		err  error
	}{
		{"models-root 相对", "qwen/q4_K_M/", filepath.Join(`C:\models`, "qwen", "q4_K_M"), nil},
		{"models-root 段内往返", "a/../b", filepath.Join(`C:\models`, "b"), nil},
		{"插件内相对", "./ocr/det/", filepath.Join(pluginDir, "ocr", "det"), nil},
		{`插件内相对反斜杠`, `.\ocr\det`, filepath.Join(pluginDir, "ocr", "det"), nil},
		{"env 明确错误", "env:ORT_PATH", "", ErrModelEnvRef},
		{"越界拒绝", "../x", "", &ErrModelPath{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := ResolveModelPath(root, pluginDir, c.path)
			if c.err != nil {
				if err == nil {
					t.Fatalf("%q 应报错", c.path)
				}
				if c.err != ErrModelEnvRef {
					if _, ok := err.(*ErrModelPath); !ok {
						t.Fatalf("%q 错误类型 = %T", c.path, err)
					}
				} else if err != ErrModelEnvRef {
					t.Fatalf("%q 应返回 ErrModelEnvRef，got %v", c.path, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("%q 应解析成功: %v", c.path, err)
			}
			if got != c.want {
				t.Fatalf("%q → %q（应 %q）", c.path, got, c.want)
			}
		})
	}
}
