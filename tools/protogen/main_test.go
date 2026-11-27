package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"superware/tools/protogen/internal/emit"
	"superware/tools/protogen/internal/gen"
	"superware/tools/protogen/internal/load"
)

// TestGoldenGoCode 黄金文件锁死生成格式（生成器输出确定性）。
func TestGoldenGoCode(t *testing.T) {
	errs := mustLoadErrors(t, filepath.Join("testdata", "gold", "errors.json"))
	rpc := mustLoadRPC(t, filepath.Join("testdata", "gold", "rpc.json"))
	if err := gen.CrossValidate(rpc, errs); err != nil {
		t.Fatalf("golden 样本自相矛盾: %v", err)
	}
	var buf bytes.Buffer
	if err := emit.GoCode(&buf, errs, rpc); err != nil {
		t.Fatalf("生成: %v", err)
	}
	golden := filepath.Join("testdata", "gold", "generated.go.golden")
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(golden, buf.Bytes(), 0o644); err != nil {
			t.Fatalf("写 golden: %v", err)
		}
		return
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("读 golden（首次生成请 UPDATE_GOLDEN=1 go test ./tools/protogen）: %v", err)
	}
	if !bytes.Equal(buf.Bytes(), want) {
		t.Fatalf("golden 不一致：生成器输出已变化。若为有意变更，先 UPDATE_GOLDEN=1 更新 golden 再提交。")
	}
}

// TestCrossValidateNegative 验证未定义诊断码被交叉校验拦截（§5.6.1）。
func TestCrossValidateNegative(t *testing.T) {
	errs := mustLoadErrors(t, filepath.Join("testdata", "gold", "errors.json"))
	rpc := mustLoadRPC(t, filepath.Join("testdata", "gold", "rpc.json"))
	rpc.Methods["kernel.ping"] = load.Method{
		Direction: load.DirHostToKernel,
		Params:    []byte(`{"type":"object"}`),
		Result:    []byte(`{"type":"object"}`),
		Errors:    []string{"E_NOT_DEFINED_ANYWHERE"},
		Ref:       "§5.6",
	}
	if err := gen.CrossValidate(rpc, errs); err == nil {
		t.Fatal("期望拦截未定义诊断码，但校验通过")
	}
}

// TestGoldenMethodParams 黄金文件锁死 method_params.json 渲染（P7 生成物，
// $ref 展开为内联快照；生成器输出确定性）。
func TestGoldenMethodParams(t *testing.T) {
	rpc := mustLoadRPC(t, filepath.Join("testdata", "gold", "rpc.json"))
	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, "kernel", "pkg", "protocol"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := emit.ParamsFile(tmp, rpc); err != nil {
		t.Fatalf("ParamsFile: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(tmp, "kernel", "pkg", "protocol", "method_params.json"))
	if err != nil {
		t.Fatal(err)
	}
	golden := filepath.Join("testdata", "gold", "method_params.json.golden")
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(golden, got, 0o644); err != nil {
			t.Fatalf("写 golden: %v", err)
		}
		return
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("读 golden（首次生成请 UPDATE_GOLDEN=1 go test ./tools/protogen）: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("method_params.json golden 不一致：生成器输出已变化。若为有意变更，先 UPDATE_GOLDEN=1 更新 golden 再提交。")
	}
}

// TestParamsCrossValidateNegative 验证悬空 params $ref 被交叉校验拦截
// （§5.6.1 MUST：params 引用悬空 = 内核校验器编译失败，生成期拦截）。
func TestParamsCrossValidateNegative(t *testing.T) {
	rpc := mustLoadRPC(t, filepath.Join("testdata", "gold", "rpc.json"))
	rpc.Methods["$/stream.open"] = load.Method{
		Direction: load.DirHostToKernel,
		Params:    []byte(`{"type":"object","properties":{"pluginId":{"$ref":"#/defs/not_defined"}}}`),
		Result:    []byte(`{"type":"object"}`),
		Ref:       "§5.6",
	}
	if err := gen.ParamsCrossValidate(rpc); err == nil {
		t.Fatal("期望拦截悬空 params $ref，但校验通过")
	}
	if err := emit.ParamsFile(t.TempDir(), rpc); err == nil {
		t.Fatal("ParamsFile 应透传交叉校验失败")
	}
}

// TestSmokeRepo 对仓库真实 schema 冒烟：GoCode/ReferenceDoc 可生成、Embed 可落盘。
func TestSmokeRepo(t *testing.T) {
	repo := filepath.Join("..", "..")
	errs, err := load.ErrorsFile(filepath.Join(repo, "schema", "errors.json"))
	if err != nil {
		t.Fatalf("读真实 errors.json: %v", err)
	}
	rpc, err := load.RPCFile(filepath.Join(repo, "schema", "rpc.schema.json"))
	if err != nil {
		t.Fatalf("读真实 rpc.schema.json: %v", err)
	}
	if err := gen.CrossValidate(rpc, errs); err != nil {
		t.Fatalf("真实 schema 交叉校验失败: %v", err)
	}
	var buf bytes.Buffer
	if err := emit.GoCode(&buf, errs, rpc); err != nil {
		t.Fatalf("GoCode: %v", err)
	}
	out := buf.String()
	for _, want := range []string{"package protocol", "MethodKernelPing", "MethodPluginCall", "MethodGateFileRead", "MethodFunctionsMethod", "EventPluginState", "CodeEInvalidParams", "DiagEBusyUndeclared", "type PluginSummary struct", "MethodMeta"} {
		if !strings.Contains(out, want) {
			t.Errorf("generated.go 缺少 %q", want)
		}
	}
	var ref bytes.Buffer
	if err := emit.ReferenceDoc(&ref, errs, rpc); err != nil {
		t.Fatalf("ReferenceDoc: %v", err)
	}
	for _, want := range []string{"# REFERENCE", "| `plugin.call` |", "E_PERMISSION_DENIED", "帧信封"} {
		if !strings.Contains(ref.String(), want) {
			t.Errorf("REFERENCE 缺少 %q", want)
		}
	}
	// Embed 落盘到临时根。
	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, "schema"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"errors.json", "rpc.schema.json", "manifest.schema.json", "ui-schema-annotations.json", "ui-tokens.json"} {
		b, err := os.ReadFile(filepath.Join(repo, "schema", f))
		if err != nil {
			t.Fatalf("读 %s: %v", f, err)
		}
		if err := os.WriteFile(filepath.Join(tmp, "schema", f), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := emit.Embed(tmp); err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, "kernel", "pkg", "protocol", "schema", "manifest.schema.json")); err != nil {
		t.Fatalf("schema 副本缺失: %v", err)
	}
	eb, err := os.ReadFile(filepath.Join(tmp, "kernel", "pkg", "protocol", "embed.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(eb), "go:embed schema/*.json") {
		t.Fatal("embed.go 缺 go:embed 指令")
	}
}

func mustLoadErrors(t *testing.T, path string) *load.Errors {
	t.Helper()
	e, err := load.ErrorsFile(path)
	if err != nil {
		t.Fatalf("读 %s: %v", path, err)
	}
	return e
}

func mustLoadRPC(t *testing.T, path string) *load.RPC {
	t.Helper()
	r, err := load.RPCFile(path)
	if err != nil {
		t.Fatalf("读 %s: %v", path, err)
	}
	return r
}
