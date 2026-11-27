// Package gen 提供跨单源文件的交叉校验。
package gen

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"superware/tools/protogen/internal/load"
)

// CrossValidate 校验 methods[].errors 的每个诊断码都收录于 errors.json
// （§5.6.1 MUST：杜绝「方法表出现未定义错误码」）。
func CrossValidate(rpc *load.RPC, errs *load.Errors) error {
	var problems []string
	names := SortedMethodNames(rpc)
	for _, name := range names {
		m := rpc.Methods[name]
		for _, diag := range m.Errors {
			if diag == "" {
				problems = append(problems, fmt.Sprintf("方法 %s：errors 含空诊断码", name))
				continue
			}
			if !errs.HasDiag(diag) {
				problems = append(problems, fmt.Sprintf("方法 %s 引用了未定义的诊断码 %s（errors.json 未收录，§5.6.1）", name, diag))
			}
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("交叉校验失败：\n  - %s", strings.Join(problems, "\n  - "))
	}
	return nil
}

// ParamsCrossValidate 校验 methods[].params 里出现的每个 $ref 都指向已定义的
// defs（§5.6.1 MUST：params 引用悬空 = 生成 method_params.json 后内核校验器
// 编译失败，必须在生成期拦截）。
func ParamsCrossValidate(rpc *load.RPC) error {
	var problems []string
	names := SortedMethodNames(rpc)
	for _, name := range names {
		m := rpc.Methods[name]
		refs, err := collectRefs(m.Params)
		if err != nil {
			problems = append(problems, fmt.Sprintf("方法 %s：params schema 非法: %v", name, err))
			continue
		}
		for _, ref := range refs {
			def := strings.TrimPrefix(ref, "#/defs/")
			if _, ok := rpc.Defs[def]; !ok {
				problems = append(problems,
					fmt.Sprintf("方法 %s：params 引用悬空 defs.%s（rpc.schema.json 未定义，§5.6.1）", name, def))
			}
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("params 交叉校验失败：\n  - %s", strings.Join(problems, "\n  - "))
	}
	return nil
}

// collectRefs 递归收集 schema 节点中的 $ref 字符串（含嵌套 properties/items）。
func collectRefs(node json.RawMessage) ([]string, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(node, &m); err != nil {
		return nil, err
	}
	var out []string
	var walk func(obj map[string]json.RawMessage)
	walk = func(obj map[string]json.RawMessage) {
		if ref, ok := obj["$ref"]; ok {
			var s string
			if json.Unmarshal(ref, &s) == nil && strings.HasPrefix(s, "#/defs/") {
				out = append(out, s)
			}
		}
		// 「属性名 → 子 schema」映射：递归每个值。
		for _, key := range []string{"properties", "definitions", "$defs", "patternProperties"} {
			child, ok := obj[key]
			if !ok {
				continue
			}
			var cm map[string]json.RawMessage
			if json.Unmarshal(child, &cm) != nil {
				continue
			}
			for _, v := range cm {
				var vm map[string]json.RawMessage
				if json.Unmarshal(v, &vm) == nil {
					walk(vm)
				}
			}
		}
		// 直接子 schema 节点：递归本身。
		for _, key := range []string{"items", "additionalProperties", "not", "if", "then", "else", "contains"} {
			child, ok := obj[key]
			if !ok {
				continue
			}
			var cm map[string]json.RawMessage
			if json.Unmarshal(child, &cm) == nil {
				walk(cm)
			}
		}
	}
	walk(m)
	return out, nil
}

// SortedMethodNames 返回按名称排序的方法清单（生成器输出的确定性来源）。
func SortedMethodNames(rpc *load.RPC) []string {
	keys := make([]string, 0, len(rpc.Methods))
	for k := range rpc.Methods {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
