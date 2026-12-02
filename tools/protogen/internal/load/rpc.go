package load

import (
	"encoding/json"
	"fmt"
	"os"
)

// MethodDirection 三值封闭（§5.6.1）。
const (
	DirHostToKernel   = "host-to-kernel"
	DirKernelToPlugin = "kernel-to-plugin"
	DirPluginToKernel = "plugin-to-kernel"
)

// Method 是 methods 清单中的一项（§5.6.1 元模型）。
type Method struct {
	Direction string          `json:"direction"`
	// Directions 可选（M4 C 段扩展）：同名方法在多个端点合法的列表——
	// 三值封闭仍成立，仅表达「宿主面 + 插件面同名方法」（如 $/stream.open）。
	// 空 = 只有 Direction 单方向（缺省行为不变）。
	Directions []string        `json:"directions"`
	Params     json.RawMessage `json:"params"`
	Result     json.RawMessage `json:"result"`
	Errors     []string        `json:"errors"`
	Summary    string          `json:"summary"`
	Ref        string          `json:"ref"`
}

// Event 是 events 清单中的一项（§5.7）。
type Event struct {
	Data    json.RawMessage `json:"data"`
	Summary string          `json:"summary"`
	Ref     string          `json:"ref"`
}

// RPC 是 rpc.schema.json 的内存结构（§5.6.1 顶层）。
type RPC struct {
	Schema          string                     `json:"$schema"`
	ID              string                     `json:"$id"`
	Title           string                     `json:"title"`
	Description     string                     `json:"description"`
	ProtocolVersion int                        `json:"protocolVersion"`
	Defs            map[string]json.RawMessage `json:"defs"`
	Methods         map[string]Method          `json:"methods"`
	Events          map[string]Event           `json:"events"`
	Frames          map[string]json.RawMessage `json:"frames"`
}

// RPCFile 读取并校验 rpc.schema.json。
func RPCFile(path string) (*RPC, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读 %s: %w", path, err)
	}
	var r RPC
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("解析 %s: %w", path, err)
	}
	if err := r.validate(); err != nil {
		return nil, fmt.Errorf("校验 %s: %w", path, err)
	}
	return &r, nil
}

func (r *RPC) validate() error {
	if r.ProtocolVersion != 2 {
		return fmt.Errorf("protocolVersion = %d，期望 2（§5.6.1）", r.ProtocolVersion)
	}
	if len(r.Methods) == 0 {
		return fmt.Errorf("methods 为空")
	}
	for name, m := range r.Methods {
		dirs := m.Directions
		if len(dirs) == 0 {
			dirs = []string{m.Direction}
		}
		for _, d := range dirs {
			switch d {
			case DirHostToKernel, DirKernelToPlugin, DirPluginToKernel:
			default:
				return fmt.Errorf("方法 %s 的 direction=%q 非法（三值封闭，§5.6.1）", name, d)
			}
		}
		if len(m.Directions) > 0 {
			contains := false
			for _, d := range m.Directions {
				if d == m.Direction {
					contains = true
					break
				}
			}
			if !contains {
				return fmt.Errorf("方法 %s 的 direction=%q 不在 directions=%v 中", name, m.Direction, m.Directions)
			}
		}
		if len(m.Params) == 0 || len(m.Result) == 0 {
			return fmt.Errorf("方法 %s 缺 params 或 result schema（§5.6.1）", name)
		}
		if m.Ref == "" {
			return fmt.Errorf("方法 %s 缺 ref 出处标注（§5.6.1）", name)
		}
	}
	return nil
}

// ManifestCheck 校验 manifest.schema.json 本身是合法 JSON 且带 schemaVersion/required 基线。
func ManifestCheck(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("读 %s: %w", path, err)
	}
	var m struct {
		SchemaVersion string          `json:"$schema"`
		Title         string          `json:"title"`
		Type          string          `json:"type"`
		Required      []string        `json:"required"`
		Properties    json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return fmt.Errorf("解析 %s: %w", path, err)
	}
	if m.Title == "" {
		return fmt.Errorf("%s 缺 title", path)
	}
	if m.Type != "object" {
		return fmt.Errorf("%s type=%q，期望 object", path, m.Type)
	}
	if len(m.Required) == 0 {
		return fmt.Errorf("%s 缺 required 基线", path)
	}
	return nil
}
