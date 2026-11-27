package perms

// §13.2 强制接线表 CI 静态检查（§18 M1 验收词「权限位 CI 静态检查过」）：
// 用 go/parser + go/ast 扫描 kernel/ 生产源码（跳过 _test.go），收集全部
// .Check(/.CheckDeclared( 调用点的权限位参数（字符串字面量或 perms 包常量
// PermXxx），断言八位每位至少一个 Check 调用点，且调用只使用八位白名单。
//
// 约定（§13.2 接线纪律）：gate.* 实现统一以 perms.PermXxx 常量作 Check
// 参数（限定名 perms）；字面量形式同样收集（防绕过白名单的新位）。

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// permConstName 权限位常量名 → 值（PermFileRead 等，§13.2）。
var permConstName = map[string]string{
	"PermFileRead":       PermFileRead,
	"PermFileWrite":      PermFileWrite,
	"PermNetwork":        PermNetwork,
	"PermExecuteCommand": PermExecuteCommand,
	"PermLocalModel":     PermLocalModel,
	"PermSpawnProcess":   PermSpawnProcess,
	"PermScreen":         PermScreen,
	"PermMic":            PermMic,
}

// TestWiring 静态检查八权限位 × gate.* 接线。
func TestWiring(t *testing.T) {
	kernelRoot := filepath.Clean(filepath.Join("..", "..", "..", "kernel"))
	used := map[string]int{} // perm → Check 调用点数
	highRiskCalls := 0       // IsHighRisk 调用点数
	var unknown []string

	err := filepath.Walk(kernelRoot, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if sel.Sel.Name == "IsHighRisk" {
				highRiskCalls++
				return true
			}
			if sel.Sel.Name != "Check" && sel.Sel.Name != "CheckDeclared" {
				return true
			}
			if len(call.Args) < 2 {
				return true
			}
			perm, ok := permOfArg(call.Args[1])
			if !ok {
				// 参数透传等无法静态求值的调用点跳过（如 Gate 内部实现）；
				// 接线点必须用常量——若某位因此无调用点，下方覆盖断言会失败。
				return true
			}
			if !IsKnownPerm(perm) {
				unknown = append(unknown, fmt.Sprintf("%s:%d: 白名单外权限位 %q", path, fset.Position(call.Args[1].Pos()).Line, perm))
				return true
			}
			used[perm]++
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("扫描 kernel/ 源码失败: %v", err)
	}
	for _, perm := range AllPerms {
		if used[perm] == 0 {
			t.Errorf("权限位 %s 无任何 Check 调用点（§13.2 强制接线表：每位至少一个）", perm)
		}
	}
	if len(unknown) > 0 {
		t.Errorf("Check 调用点不合法：\n  %s", strings.Join(unknown, "\n  "))
	}
	if highRiskCalls == 0 {
		t.Error("IsHighRisk 无任何调用点（§13.2：高危位二次确认需真实调用点）")
	}
	t.Logf("八位接线统计：%v；IsHighRisk 调用点 %d", used, highRiskCalls)
}

// permOfArg 静态求值权限位参数：字符串字面量或 perms.PermXxx 常量引用。
func permOfArg(arg ast.Expr) (string, bool) {
	switch a := arg.(type) {
	case *ast.BasicLit:
		if a.Kind != token.STRING {
			return "", false
		}
		return strings.Trim(a.Value, `"`), true
	case *ast.SelectorExpr:
		qual, ok := a.X.(*ast.Ident)
		if !ok || qual.Name != "perms" {
			return "", false
		}
		v, ok := permConstName[a.Sel.Name]
		return v, ok
	}
	return "", false
}
