// Package emit 把 schema/ 单源渲染为三端产物。
package emit

import (
	"fmt"
	"os"
	"path/filepath"

	"superware/tools/protogen/internal/gen"
	"superware/tools/protogen/internal/load"
)

// schemaDir 是仓库内的契约真源目录（§4.1）。
const schemaDir = "schema"

// All 执行完整生成流水线（just gen = protogen all）：
// 载入 + 交叉校验 → generated.go → embed.go + schema 副本 → docs/REFERENCE.md。
func All(root string) error {
	errs, err := load.ErrorsFile(filepath.Join(root, schemaDir, "errors.json"))
	if err != nil {
		return err
	}
	rpc, err := load.RPCFile(filepath.Join(root, schemaDir, "rpc.schema.json"))
	if err != nil {
		return err
	}
	if err := load.ManifestCheck(filepath.Join(root, schemaDir, "manifest.schema.json")); err != nil {
		return err
	}
	if err := gen.CrossValidate(rpc, errs); err != nil {
		return err
	}
	if err := gen.ParamsCrossValidate(rpc); err != nil {
		return err
	}

	if err := GoCodeFile(filepath.Join(root, "kernel", "pkg", "protocol", "generated.go"), errs, rpc); err != nil {
		return err
	}
	if err := ParamsFile(root, rpc); err != nil {
		return err
	}
	if err := Embed(root); err != nil {
		return err
	}
	return ReferenceFile(filepath.Join(root, "docs", "REFERENCE.md"), errs, rpc)
}

// GoCodeFile 渲染 kernel/pkg/protocol/generated.go。
func GoCodeFile(path string, errs *load.Errors, rpc *load.RPC) error {
	return writeFile(path, func(w *os.File) error {
		return GoCode(w, errs, rpc)
	})
}

// ReferenceFile 渲染 docs/REFERENCE.md。
func ReferenceFile(path string, errs *load.Errors, rpc *load.RPC) error {
	return writeFile(path, func(w *os.File) error {
		return ReferenceDoc(w, errs, rpc)
	})
}

// writeFile 原子落盘（tmp + rename，与 §6.8 registry 原子写同一习惯），
// 保证输出确定、幂等（§4.1 工程基线：输出无时间戳）。
func writeFile(path string, fill func(w *os.File) error) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("建目录 %s: %w", filepath.Dir(path), err)
	}
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return fmt.Errorf("建临时文件 %s: %w", tmp, err)
	}
	if err := fill(f); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("关临时文件: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("落盘 %s: %w", path, err)
	}
	return nil
}
