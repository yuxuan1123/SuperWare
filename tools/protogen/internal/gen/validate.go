// Package gen 提供跨单源文件的交叉校验。
package gen

import (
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

// SortedMethodNames 返回按名称排序的方法清单（生成器输出的确定性来源）。
func SortedMethodNames(rpc *load.RPC) []string {
	keys := make([]string, 0, len(rpc.Methods))
	for k := range rpc.Methods {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
