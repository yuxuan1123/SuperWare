package models

import "testing"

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
