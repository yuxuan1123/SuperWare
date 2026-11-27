// params.go：生成 method_params.json（P7 参数校验真源快照）。
//
// 从 rpc.schema.json 提取 methods[].params 子 schema（原样，含 $ref），
// 渲染为 kernel/pkg/protocol/method_params.json（embed），内核 validate 包
// 按方法名编译并执行请求参数 JSON Schema 校验（§5.6 MUST，M1 P7）。
package emit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"superware/tools/protogen/internal/gen"
	"superware/tools/protogen/internal/load"
)

// ParamsFile 渲染 kernel/pkg/protocol/method_params.json（键=方法名，
// 值=params 子 schema；$ref 已展开为内联快照 → 自包含、内核校验器无需
// 跨文档引用解析；排序稳定 → 幂等，§4.1 工程基线）。
func ParamsFile(root string, rpc *load.RPC) error {
	if err := gen.ParamsCrossValidate(rpc); err != nil {
		return err
	}
	names := gen.SortedMethodNames(rpc)
	doc := make(map[string]json.RawMessage, len(names))
	for _, name := range names {
		expanded, err := expandRefs(rpc.Methods[name].Params, rpc.Defs)
		if err != nil {
			return fmt.Errorf("展开 %s params: %w", name, err)
		}
		doc[name] = expanded
	}
	b, err := marshalIndent(doc)
	if err != nil {
		return fmt.Errorf("序列化 method_params.json: %w", err)
	}
	path := filepath.Join(root, "kernel", "pkg", "protocol", "method_params.json")
	return writeFile(path, func(w *os.File) error {
		_, err := w.Write(b)
		return err
	})
}

// expandRefs 把 schema 中的 #/defs/* 引用递归展开为内联快照（defs 间
// 引用同样递归；交叉校验已保证无悬空引用、无环）。
func expandRefs(node json.RawMessage, defs map[string]json.RawMessage) (json.RawMessage, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(node, &m); err != nil {
		return nil, fmt.Errorf("节点非对象: %w", err)
	}
	if ref, ok := m["$ref"]; ok {
		var s string
		if json.Unmarshal(ref, &s) == nil && strings.HasPrefix(s, "#/defs/") {
			target, ok := defs[strings.TrimPrefix(s, "#/defs/")]
			if !ok {
				return nil, fmt.Errorf("引用悬空 defs.%s", strings.TrimPrefix(s, "#/defs/"))
			}
			return expandRefs(target, defs)
		}
	}
	for _, key := range []string{"properties", "definitions", "$defs"} {
		child, ok := m[key]
		if !ok {
			continue
		}
		var cm map[string]json.RawMessage
		if json.Unmarshal(child, &cm) != nil {
			continue
		}
		for k, v := range cm {
			nv, err := expandRefs(v, defs)
			if err != nil {
				return nil, err
			}
			cm[k] = nv
		}
		b, _ := json.Marshal(cm)
		m[key] = b
	}
	for _, key := range []string{"items", "additionalProperties", "not", "if", "then", "else"} {
		child, ok := m[key]
		if !ok {
			continue
		}
		var cm map[string]json.RawMessage
		if json.Unmarshal(child, &cm) != nil {
			continue // 非对象节点（如 bool additionalProperties）
		}
		nv, err := expandRefs(child, defs)
		if err != nil {
			return nil, err
		}
		m[key] = nv
	}
	b, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	return b, nil
}

// marshalIndent 稳定缩进序列化（json.MarshalIndent 对 map 键排序，
// 与 SortedMethodNames 无关但两者一致；保持输出确定性）。
func marshalIndent(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
