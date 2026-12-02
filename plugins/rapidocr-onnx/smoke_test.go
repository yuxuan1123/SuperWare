package main

// smoke_test.go：ORT v1.28 绑定 + PP-OCRv6 管线冒烟（M4 D 段）。
// 依赖本机资源（onnxruntime.dll / det+rec onnx / PIL 生成的样例图），
// 任一缺失自动 skip（CI 无这些资源）。判据「样例图→txt」的完整
// harness 版在 test/harness；本测试定位到绑定序位与预处理代码。

import (
	"os"
	"strings"
	"testing"
)

func TestSmokeORTBinding(t *testing.T) {
	dll := os.Getenv("OCT_ONNXRUNTIME_PATH")
	if dll == "" {
		dll = `D:\Project\ElectronProject\OctPlugins\plugins\rapidocr-onnx\onnxruntime.dll`
	}
	detPath := `D:\AI_Model\paddle\official_models\PP-OCRv6_tiny_det_onnx\inference.onnx`
	recPath := `D:\AI_Model\paddle\official_models\PP-OCRv6_tiny_rec_onnx\inference.onnx`
	sample := `D:\language\tmp\ocr_input.png`
	for _, p := range []string{dll, detPath, recPath, sample} {
		if _, err := os.Stat(p); err != nil {
			t.Skipf("本机资源缺失 %s（跳过绑定冒烟）", p)
		}
	}
	t.Setenv("OCT_ONNXRUNTIME_PATH", dll)

	eng, err := loadORT(t.TempDir())
	if err != nil {
		t.Fatalf("loadORT: %v", err)
	}
	e := &ocrEngine{eng: eng}
	dict, err := loadDict("dict.txt")
	if err != nil {
		t.Fatalf("loadDict: %v", err)
	}
	e.dict = dict
	if _, err := ensureOCREngine(".", detPath, recPath); err != nil {
		t.Fatalf("ensureOCREngine: %v", err)
	}
	raw, err := os.ReadFile(sample)
	if err != nil {
		t.Fatal(err)
	}
	bgr, err := decodeImageBGR(raw, "png")
	if err != nil {
		t.Fatalf("decodeImageBGR: %v", err)
	}
	ocrMu.Lock()
	text, err := runOCR(ocrInst, bgr)
	ocrMu.Unlock()
	if err != nil {
		t.Fatalf("runOCR: %v", err)
	}
	t.Logf("OCR 结果: %q", text)
	if !strings.Contains(strings.ReplaceAll(text, " ", ""), "SuperWare2026") {
		t.Fatalf("OCR 文本不含预期内容（绑定序位或预处理有误）: %q", text)
	}
}
