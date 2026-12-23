// docrapid_cases.go：M4 D 段 doc-convert + rapidocr-onnx 用例（PLAN-M4 D 段判据）——
//   - TestRapidocrOcr：status 自检（dll sha256 + 模型在位）→ png→txt convert
//     （样例图经 basicfont 渲染放大）→ 并发 20 连跑零崩（UAF 面，§16）
//   - TestRapidocrBadDLL：放错 DLL（sha256 不符）→ 加载拒绝 E_TOOL_UNAVAILABLE
//   - TestRapidocrNoModels：权重缺失 → E_MODEL_NOT_READY（-32019）
//   - TestDocConvertFlow：codeDeps 事务化安装（P2 实测）+ status + md→docx
//     （pandoc）+ docx 后处理（setConfig → styles.xml 断言）+ docx→pdf（soffice）
//   - 双并发 soffice 隔离 + pdf→docx（pdf2docx）+ 幂等重启（不重装）
//   - TestDocConvertToolMissing：工具链缺失 → E_TOOL_UNAVAILABLE（status/convert 负例）
//   - TestGraphDocEdges：doc 边 + ocr 边聚合断言 + graph.path md→pdf 多跳路径
//
// 本机资源（非 git）：onnxruntime.dll（旧插件目录）、PP-OCRv6 det/rec onnx
// （D:\AI_Model）、pandoc/soffice（env 探测）——任一缺失 SKIP 对应用例
// （判据口径：本机已装则全量，缺则负例 + 自检，§PLAN-M4 D 段）。
// 例外：TestRapidocrBadDLL 自造 fake DLL、不读任何资产，不设 guard（CI 全量）。
package harness

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

// ---- rapidocr 装配 ----

var rapidocrAssetPaths = struct {
	dll string
	det string
	rec string
}{
	dll: `D:\Project\ElectronProject\OctPlugins\plugins\rapidocr-onnx\onnxruntime.dll`,
	det: `D:\AI_Model\paddle\official_models\PP-OCRv6_tiny_det_onnx\inference.onnx`,
	rec: `D:\AI_Model\paddle\official_models\PP-OCRv6_tiny_rec_onnx\inference.onnx`,
}

// assembleRapidocr 装配 rapidocr-onnx 插件；withModels=true 时复制
// det/rec onnx 到 root/models/paddle/...（bundled 级 models-root，§9.7）。
func assembleRapidocr(t *testing.T, root string, withModels bool) {
	t.Helper()
	dst := filepath.Join(root, "plugins", "rapidocr-onnx")
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	cp := func(src, name string) {
		b, err := os.ReadFile(src)
		if err != nil {
			t.Fatalf("读 %s: %v", src, err)
		}
		if err := os.WriteFile(filepath.Join(dst, name), b, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cp(filepath.Join(repoRoot, "plugins", "rapidocr-onnx", "manifest.json"), "manifest.json")
	cp(rapidocrExe, "rapidocr-onnx.exe")
	cp(filepath.Join(repoRoot, "plugins", "rapidocr-onnx", "dict.txt"), "dict.txt")
	if withModels {
		for _, m := range []struct {
			src string
			sub string
		}{
			{rapidocrAssetPaths.det, "PP-OCRv6_tiny_det_onnx"},
			{rapidocrAssetPaths.rec, "PP-OCRv6_tiny_rec_onnx"},
		} {
			dd := filepath.Join(root, "models", "paddle", m.sub)
			if err := os.MkdirAll(dd, 0o755); err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(m.src)
			if err != nil {
				t.Fatalf("读模型 %s: %v", m.src, err)
			}
			if err := os.WriteFile(filepath.Join(dd, "inference.onnx"), b, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// startRapidocrOctd 起带 rapidocr 的 octd（dll 复制到 root，env 注入
// OCT_ONNXRUNTIME_PATH——透传进插件进程，§5.5 不拦截未知变量）。
func startRapidocrOctd(t *testing.T, withModels bool) *octdInstance {
	t.Helper()
	root := t.TempDir()
	assembleRapidocr(t, root, withModels)
	if err := os.MkdirAll(filepath.Join(root, "state"), 0o755); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(map[string]any{"grants": map[string][]string{
		"rapidocr-onnx": {"file_read", "file_write", "local_model"},
	}})
	if err := os.WriteFile(filepath.Join(root, "state", "perms.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	dllSrc, err := os.ReadFile(rapidocrAssetPaths.dll)
	if err != nil {
		t.Fatalf("读 onnxruntime.dll: %v", err)
	}
	dllPath := filepath.Join(root, "onnxruntime.dll")
	if err := os.WriteFile(dllPath, dllSrc, 0o644); err != nil {
		t.Fatal(err)
	}
	return startOctd(t, root, "normal", map[string]string{
		"OCT_ONNXRUNTIME_PATH": dllPath,
	})
}

// ocrSamplePNG 渲染 "SUPERWARE 2026" 样例图（640×120）。
// 优先系统字体（opentype，字形清晰识别稳）；无字体回退 basicfont 放大 4 倍
// （tiny 模型对 basicfont 锯齿字形有误识风险，仅兜底）。
func ocrSamplePNG(t *testing.T) []byte {
	t.Helper()
	msg := "SUPERWARE 2026"
	img := image.NewRGBA(image.Rect(0, 0, 640, 120))
	for y := 0; y < 120; y++ {
		for x := 0; x < 640; x++ {
			img.Set(x, y, color.White)
		}
	}
	var face font.Face
	if f, err := os.Open(`C:\Windows\Fonts\arial.ttf`); err == nil {
		fb, err := io.ReadAll(f)
		f.Close()
		if err == nil {
			if ff, err := sfnt.Parse(fb); err == nil {
				if nf, err := opentype.NewFace(ff, &opentype.FaceOptions{
					Size: 48, DPI: 72, Hinting: font.HintingFull,
				}); err == nil {
					face = nf
				}
			}
		}
	}
	d := &font.Drawer{Src: image.NewUniform(color.Black), Face: face}
	if face == nil {
		// 回退：basicfont 7x13 渲染小图 → 最近邻放大 4 倍。
		bf := basicfont.Face7x13
		small := image.NewRGBA(image.Rect(0, 0, 160, 30))
		for y := 0; y < 30; y++ {
			for x := 0; x < 160; x++ {
				small.Set(x, y, color.White)
			}
		}
		adv := font.MeasureString(bf, msg)
		sd := &font.Drawer{Dst: small, Src: image.NewUniform(color.Black), Face: bf,
			Dot: fixed.P((160-adv.Ceil())/2, 21)}
		sd.DrawString(msg)
		draw.NearestNeighbor.Scale(img, img.Bounds(), small, small.Bounds(), draw.Over, nil)
	} else {
		adv := font.MeasureString(face, msg)
		d.Dst = img
		d.Dot = fixed.P((640-adv.Ceil())/2, 80)
		d.DrawString(msg)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// callSeq 生成唯一请求 id（并发调用必须唯一，否则 hostClient.inflight
// 同键互相覆盖导致响应错配超时——M4 D 段并发用例实证）。
var callSeq atomic.Int64

// rapidocrConvert 对 rapidocr 发 convert（input.data 直接带图，免 gate 读）。
func rapidocrConvert(t *testing.T, hc *hostClient, pngBytes []byte, timeout time.Duration) (envelope, error) {
	t.Helper()
	resp, err := hc.call(callSeq.Add(1), "plugin.call", map[string]any{
		"pluginId": "rapidocr-onnx", "method": "convert",
		"params": map[string]any{
			"from":  "png",
			"to":    "txt",
			"input": map[string]any{"data": base64.StdEncoding.EncodeToString(pngBytes)},
		},
	}, timeout)
	return resp, err
}

// TestRapidocrOcr：status 自检 + png→txt 识别 + 并发 20 连跑零崩。
func TestRapidocrOcr(t *testing.T) {
	for _, p := range []string{rapidocrAssetPaths.dll, rapidocrAssetPaths.det, rapidocrAssetPaths.rec} {
		if _, err := os.Stat(p); err != nil {
			t.Skipf("本机缺 %s（SKIP，模型/DLL 非 git 产物）", p)
		}
	}
	inst := startRapidocrOctd(t, true)
	hc := inst.client
	if _, err := hc.call(1, "plugin.start", map[string]any{"pluginId": "rapidocr-onnx"}, 10*time.Second); err != nil {
		t.Fatalf("plugin.start: %v", err)
	}
	if !hc.waitPluginState("rapidocr-onnx", "running", 1, 10*time.Second) {
		t.Fatal("rapidocr-onnx 未 running")
	}

	// status：DLL sha256 校验值 + det/rec 在位。
	sr, err := hc.call(2, "plugin.call", map[string]any{
		"pluginId": "rapidocr-onnx", "method": "status", "params": map[string]any{},
	}, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if sr.Error != nil {
		t.Fatalf("status 返回错误: %+v", sr.Error)
	}
	var st struct {
		OK      bool   `json:"ok"`
		Backend string `json:"backend"`
		DLL     struct {
			Sha256 string `json:"sha256"`
		} `json:"dll"`
	}
	if err := json.Unmarshal(sr.Result, &st); err != nil {
		t.Fatal(err)
	}
	if !st.OK || st.Backend != "onnxruntime" ||
		st.DLL.Sha256 != "7f66f939a881baf4f46a2216496798edf4a1429878b646d12674aa62f27d8a25" {
		t.Fatalf("status 自检不符: %+v", st)
	}

	pngBytes := ocrSamplePNG(t)
	resp, err := rapidocrConvert(t, hc, pngBytes, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	out := parseConvertOutput(t, resp)
	got := strings.ToUpper(strings.ReplaceAll(out.Output.Text, " ", ""))
	if !strings.Contains(got, "SUPERWARE2026") {
		t.Fatalf("OCR 文本未含预期内容: %q", out.Output.Text)
	}

	// 并发 20 连跑（§16 UAF 面：session 跨 Run 复用 + tensor 随 Run 释放，
	// 进程内互斥串行）——全部成功且插件仍 running。
	var wg sync.WaitGroup
	errs := make([]string, 0, 20)
	var mu sync.Mutex
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, e := rapidocrConvert(t, hc, pngBytes, 60*time.Second)
			if e != nil {
				mu.Lock()
				errs = append(errs, e.Error())
				mu.Unlock()
				return
			}
			if r.Error != nil {
				mu.Lock()
				errs = append(errs, fmt.Sprintf("code=%d %s", r.Error.Code, r.Error.Msg))
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if len(errs) > 0 {
		t.Fatalf("并发 20 连跑失败 %d 次: %v", len(errs), errs[:min(3, len(errs))])
	}
	if !hc.waitPluginState("rapidocr-onnx", "running", 1, 5*time.Second) {
		t.Fatal("并发推理后插件异常退出")
	}
}

// TestRapidocrBadDLL：放错 DLL（sha256 不符）→ 加载拒绝 E_TOOL_UNAVAILABLE。
// 自造 fake DLL（不读任何本机资产），withModels=false——status 自检先验
// DLL 后验模型（handleStatus: loadORT → acquirePaths），坏 DLL 直接返回
// -32016 与模型无关。不设资产 guard：CI 托管 runner 无 D:\AI_Model 也全量
// 执行（恢复 CI 判据覆盖，非 SKIP）。
func TestRapidocrBadDLL(t *testing.T) {
	root := t.TempDir()
	assembleRapidocr(t, root, false)
	if err := os.MkdirAll(filepath.Join(root, "state"), 0o755); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(map[string]any{"grants": map[string][]string{
		"rapidocr-onnx": {"file_read", "file_write", "local_model"},
	}})
	if err := os.WriteFile(filepath.Join(root, "state", "perms.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(root, "fake-ort.dll")
	if err := os.WriteFile(bad, []byte("this is not onnxruntime"), 0o644); err != nil {
		t.Fatal(err)
	}
	inst := startOctd(t, root, "normal", map[string]string{"OCT_ONNXRUNTIME_PATH": bad})
	hc := inst.client
	if _, err := hc.call(1, "plugin.start", map[string]any{"pluginId": "rapidocr-onnx"}, 10*time.Second); err != nil {
		t.Fatalf("plugin.start: %v", err)
	}
	if !hc.waitPluginState("rapidocr-onnx", "running", 1, 10*time.Second) {
		t.Fatal("rapidocr-onnx 未 running")
	}
	resp, err := hc.call(2, "plugin.call", map[string]any{
		"pluginId": "rapidocr-onnx", "method": "status", "params": map[string]any{},
	}, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Error == nil || resp.Error.Code != -32016 || resp.Error.Data.Diag != "E_TOOL_UNAVAILABLE" {
		t.Fatalf("放错 DLL 应 -32016 E_TOOL_UNAVAILABLE: %+v", resp.Error)
	}
}

// TestRapidocrNoModels：权重缺失 → E_MODEL_NOT_READY（-32019）。
func TestRapidocrNoModels(t *testing.T) {
	if _, err := os.Stat(rapidocrAssetPaths.dll); err != nil {
		t.Skipf("本机缺 %s（SKIP）", rapidocrAssetPaths.dll)
	}
	root := t.TempDir()
	assembleRapidocr(t, root, false) // 不复制模型
	if err := os.MkdirAll(filepath.Join(root, "state"), 0o755); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(map[string]any{"grants": map[string][]string{
		"rapidocr-onnx": {"file_read", "file_write", "local_model"},
	}})
	if err := os.WriteFile(filepath.Join(root, "state", "perms.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	dllSrc, err := os.ReadFile(rapidocrAssetPaths.dll)
	if err != nil {
		t.Fatal(err)
	}
	dllPath := filepath.Join(root, "onnxruntime.dll")
	if err := os.WriteFile(dllPath, dllSrc, 0o644); err != nil {
		t.Fatal(err)
	}
	inst := startOctd(t, root, "normal", map[string]string{"OCT_ONNXRUNTIME_PATH": dllPath})
	hc := inst.client
	if _, err := hc.call(1, "plugin.start", map[string]any{"pluginId": "rapidocr-onnx"}, 10*time.Second); err != nil {
		t.Fatalf("plugin.start: %v", err)
	}
	if !hc.waitPluginState("rapidocr-onnx", "running", 1, 10*time.Second) {
		t.Fatal("rapidocr-onnx 未 running")
	}
	resp, err := hc.call(2, "plugin.call", map[string]any{
		"pluginId": "rapidocr-onnx", "method": "status", "params": map[string]any{},
	}, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Error == nil || resp.Error.Code != -32019 {
		t.Fatalf("权重缺失应 -32019 E_MODEL_NOT_READY: %+v", resp.Error)
	}
}

// ---- doc-convert 装配 ----

// assembleDocConvert 装配 doc-convert（Python：源码 + 锁文件 + oct_sdk 随包）。
func assembleDocConvert(t *testing.T, root string) {
	t.Helper()
	dst := filepath.Join(root, "plugins", "doc-convert")
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	cp := func(src, name string) {
		b, err := os.ReadFile(src)
		if err != nil {
			t.Fatalf("读 %s: %v", src, err)
		}
		if err := os.WriteFile(filepath.Join(dst, name), b, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"manifest.json", "main.py", "convert.py", "docx_post.py", "requirements.txt", "start.lock"} {
		cp(filepath.Join(repoRoot, "plugins", "doc-convert", f), f)
	}
	copyDir(filepath.Join(repoRoot, "sdk", "python", "oct_sdk"), filepath.Join(dst, "oct_sdk"))
}

// findPandocExe / findSofficeExe：测试侧探测本机工具（env → PATH → 常见路径）。
func findPandocExe() string {
	if v := os.Getenv("OCT_PANDOC_PATH"); v != "" {
		if _, err := os.Stat(v); err == nil {
			return v
		}
	}
	if p := lookPathExec("pandoc"); p != "" {
		return p
	}
	for _, cand := range []string{
		`C:\Program Files\Pandoc\pandoc.exe`,
		`C:\Users\zhangyuheng\AppData\Local\Pandoc\pandoc.exe`,
	} {
		if _, err := os.Stat(cand); err == nil {
			return cand
		}
	}
	return ""
}

func findSofficeExe() string {
	if v := os.Getenv("OCT_SOFFICE_PATH"); v != "" {
		if _, err := os.Stat(v); err == nil {
			return v
		}
	}
	if p := lookPathExec("soffice"); p != "" {
		return p
	}
	for _, cand := range []string{
		`D:\APPs\LibreOffice\program\soffice.com`,
		`C:\Program Files\LibreOffice\program\soffice.exe`,
		`C:\Program Files (x86)\LibreOffice\program\soffice.exe`,
	} {
		if _, err := os.Stat(cand); err == nil {
			return cand
		}
	}
	return ""
}

// lookPathExec 是 lookPath 的返回值版（免布尔转换）。
func lookPathExec(name string) string {
	p, err := exec.LookPath(name)
	if err != nil {
		return ""
	}
	return p
}

// startDocOctd 起带 doc-convert 的 octd（全授权 + uv 缓存/工具路径注入）。
func startDocOctd(t *testing.T, envPatch map[string]string) *octdInstance {
	t.Helper()
	root := t.TempDir()
	assembleDocConvert(t, root)
	if err := os.MkdirAll(filepath.Join(root, "state"), 0o755); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(map[string]any{"grants": map[string][]string{
		"doc-convert": {"file_read", "file_write", "execute_command"},
	}})
	if err := os.WriteFile(filepath.Join(root, "state", "perms.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{}
	// 用户偏好：uv 缓存禁写 C 盘（本机 UV_CACHE_DIR 存在时注入）。
	if c := os.Getenv("UV_CACHE_DIR"); c != "" {
		env["UV_CACHE_DIR"] = c
	}
	for k, v := range envPatch {
		env[k] = v
	}
	return startOctd(t, root, "normal", env)
}

// startDocPlugin 拉起 doc-convert 并等 running（首启含依赖安装，§8.3 后台装）。
func startDocPlugin(t *testing.T, hc *hostClient, timeout time.Duration) {
	t.Helper()
	if _, err := hc.call(1, "plugin.start", map[string]any{"pluginId": "doc-convert"}, 10*time.Second); err != nil {
		t.Fatalf("plugin.start: %v", err)
	}
	if !hc.waitPluginState("doc-convert", "running", 1, timeout) {
		t.Fatalf("doc-convert 未 running（依赖安装超时 %v）", timeout)
	}
}

// docConvertCall 统一 convert 调用（file_in → file_out）。
func docConvertCall(t *testing.T, hc *hostClient, from, to, inPath, outPath string, timeout time.Duration) (envelope, error) {
	t.Helper()
	return hc.call(callSeq.Add(1), "plugin.call", map[string]any{
		"pluginId": "doc-convert", "method": "convert",
		"params": map[string]any{
			"from":   from,
			"to":     to,
			"input":  map[string]any{"path": inPath},
			"output": map[string]any{"path": outPath},
		},
	}, timeout)
}

// docxEntry 读 docx（zip）中指定条目文本（后处理断言用）。
func docxEntry(t *testing.T, path, name string) string {
	t.Helper()
	zr, err := zip.OpenReader(path)
	if err != nil {
		t.Fatalf("打开 docx: %v", err)
	}
	defer zr.Close()
	for _, f := range zr.File {
		if f.Name == name {
			rc, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			if _, err := buf.ReadFrom(rc); err != nil {
				t.Fatal(err)
			}
			rc.Close()
			return buf.String()
		}
	}
	return ""
}

// TestDocConvertFlow：P2 依赖安装 + 工具链全流程（判据核心，本机有工具才全量）。
func TestDocConvertFlow(t *testing.T) {
	if !lookPath("python") || !lookPath("uv") {
		t.Skip("本机缺 python/uv 环境（SKIP，§14.2）")
	}
	pandoc := findPandocExe()
	soffice := findSofficeExe()
	if pandoc == "" || soffice == "" {
		t.Skipf("本机缺 pandoc/soffice（pandoc=%q soffice=%q，SKIP 全量；负例见 TestDocConvertToolMissing）", pandoc, soffice)
	}

	// PROBLEMS 217：soffice 走插件默认解析（不注入 OCT_SOFFICE_PATH），
	// 验证 find_soffice() 在 Windows 上优先同目录 soffice.com（控制台版）。
	env := map[string]string{
		"OCT_PANDOC_PATH": pandoc,
	}
	inst := startDocOctd(t, env)
	hc := inst.client
	startDocPlugin(t, hc, 300*time.Second)

	// status：工具定位非空 + python 版本。
	sr, err := hc.call(2, "plugin.call", map[string]any{
		"pluginId": "doc-convert", "method": "status", "params": map[string]any{},
	}, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if sr.Error != nil {
		t.Fatalf("status 返回错误: %+v", sr.Error)
	}
	var st struct {
		Tool   string `json:"tool"`
		Pandoc string `json:"pandoc"`
		Office string `json:"soffice"`
		Python string `json:"python"`
	}
	if err := json.Unmarshal(sr.Result, &st); err != nil {
		t.Fatal(err)
	}
	if st.Pandoc == "" || st.Office == "" || !strings.HasPrefix(st.Python, "3.") {
		t.Fatalf("status 自检不符: %+v", st)
	}
	// PROBLEMS 217：Windows 上同目录同时存在 soffice.com 与 soffice.exe 时，
	// 默认解析必须落到控制台版 soffice.com（GUI launcher 的分离进程时序不稳定）。
	if runtime.GOOS == "windows" {
		if _, err := os.Stat(filepath.Join(filepath.Dir(st.Office), "soffice.com")); err == nil &&
			!strings.EqualFold(filepath.Base(st.Office), "soffice.com") {
			t.Fatalf("默认解析到 %q，同目录有 soffice.com 应优先（PROBLEMS 217）", st.Office)
		}
	}

	// md → docx（pandoc）。
	mdIn := filepath.Join(inst.root, "sample.md")
	if err := os.WriteFile(mdIn, []byte("# SuperWare\n\nHello **doc-convert**.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	docxOut := filepath.Join(inst.root, "sample.docx")
	r, err := docConvertCall(t, hc, "md", "docx", mdIn, docxOut, 120*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	out := parseConvertOutput(t, r)
	if out.Output.Bytes <= 0 {
		t.Fatalf("md→docx 产物空: %+v", out)
	}
	docxRaw, err := os.ReadFile(docxOut)
	if err != nil || !bytes.HasPrefix(docxRaw, []byte("PK")) {
		t.Fatalf("docx 产物非法（无 PK magic）: %v", err)
	}

	// docx 后处理：setConfig size_pt=14 → 再转 → styles.xml 断言 w:sz=28。
	cr, err := hc.call(2, "plugin.call", map[string]any{
		"pluginId": "doc-convert", "method": "setConfig",
		"params": map[string]any{"size_pt": 14, "font_ascii": "Arial"},
	}, 30*time.Second)
	if err != nil || cr.Error != nil {
		t.Fatalf("setConfig 失败: %v %+v", err, cr.Error)
	}
	docxOut2 := filepath.Join(inst.root, "sample2.docx")
	if _, err := docConvertCall(t, hc, "md", "docx", mdIn, docxOut2, 120*time.Second); err != nil {
		t.Fatal(err)
	}
	styles := docxEntry(t, docxOut2, "word/styles.xml")
	if styles == "" || !strings.Contains(styles, `w:val="28"`) {
		t.Fatalf("docx 后处理未生效（styles.xml 无 w:sz=28）: %.300s", styles)
	}

	// docx → pdf（soffice，独立 user profile）。
	pdfOut := filepath.Join(inst.root, "sample.pdf")
	pdfResp, err := docConvertCall(t, hc, "docx", "pdf", docxOut2, pdfOut, 300*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if pdfResp.Error != nil {
		t.Fatalf("docx→pdf 转换报错: code=%d %s (diag=%v)", pdfResp.Error.Code, pdfResp.Error.Msg, pdfResp.Error.Data.Diag)
	}
	pdfRaw, err := os.ReadFile(pdfOut)
	if err != nil || !bytes.HasPrefix(pdfRaw, []byte("%PDF")) {
		t.Fatalf("pdf 产物非法: %v", err)
	}

	// 双并发 soffice（§16：不同 user profile 无串扰）。
	docxIn1 := docxOut
	docxIn2 := docxOut2
	var wg sync.WaitGroup
	fails := make([]string, 0, 2)
	var mu sync.Mutex
	outs := [2]string{
		filepath.Join(inst.root, "conc1.pdf"),
		filepath.Join(inst.root, "conc2.pdf"),
	}
	ins := [2]string{docxIn1, docxIn2}
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r, e := docConvertCall(t, hc, "docx", "pdf", ins[i], outs[i], 300*time.Second)
			if e != nil {
				mu.Lock()
				fails = append(fails, e.Error())
				mu.Unlock()
				return
			}
			if r.Error != nil {
				mu.Lock()
				fails = append(fails, fmt.Sprintf("code=%d %s", r.Error.Code, r.Error.Msg))
				mu.Unlock()
				return
			}
			b, e := os.ReadFile(outs[i])
			if e != nil || !bytes.HasPrefix(b, []byte("%PDF")) {
				mu.Lock()
				fails = append(fails, fmt.Sprintf("产物 %d 非法", i))
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()
	if len(fails) > 0 {
		t.Fatalf("双并发 soffice 失败: %v", fails)
	}

	// pdf → docx（pdf2docx；输入为刚才 soffice 产出的 pdf）。
	docxBack := filepath.Join(inst.root, "back.docx")
	if _, err := docConvertCall(t, hc, "pdf", "docx", pdfOut, docxBack, 300*time.Second); err != nil {
		t.Fatal(err)
	}
	backRaw, err := os.ReadFile(docxBack)
	if err != nil || !bytes.HasPrefix(backRaw, []byte("PK")) {
		t.Fatalf("pdf→docx 产物非法: %v", err)
	}

	// 幂等：重启插件不重装（venv 完整判据，P2 路径实测）。
	if _, err := hc.call(2, "plugin.stop", map[string]any{"pluginId": "doc-convert"}, 10*time.Second); err != nil {
		t.Fatalf("plugin.stop: %v", err)
	}
	if !waitRegistryState(t, inst.root, "doc-convert", "stopped", 15*time.Second) {
		t.Fatal("doc-convert 未 stopped")
	}
	// stop 本身记一条 stopped/graceful 审计，故基线取在 stop 落盘之后。
	auditBefore := len(readRegistry(t, inst.root).Plugins["doc-convert"].Audit)
	start := time.Now()
	startDocPlugin(t, hc, 60*time.Second)
	if d := time.Since(start); d > 40*time.Second {
		t.Fatalf("二次启动耗时 %v（应免装秒起，P2 幂等判据）", d)
	}
	auditAfter := len(readRegistry(t, inst.root).Plugins["doc-convert"].Audit)
	if auditAfter != auditBefore {
		t.Fatalf("二次启动产生新审计条目 %d→%d（应免装无新事件）", auditBefore, auditAfter)
	}
}

// TestDocConvertToolMissing：soffice 缺失 → 工具链负例 E_TOOL_UNAVAILABLE。
// 触发条件：本机 PATH 无 soffice 且未设 OCT_SOFFICE_PATH（常见于 CI runner）。
func TestDocConvertToolMissing(t *testing.T) {
	if !lookPath("python") || !lookPath("uv") {
		t.Skip("本机缺 python/uv 环境（SKIP，§14.2）")
	}
	if findSofficeExe() != "" {
		t.Skip("本机有 soffice（负例仅当工具缺失时跑，§PLAN-M4 D 段口径）")
	}
	pandoc := findPandocExe()
	env := map[string]string{}
	if pandoc != "" {
		env["OCT_PANDOC_PATH"] = pandoc
	}
	inst := startDocOctd(t, env)
	hc := inst.client
	startDocPlugin(t, hc, 300*time.Second)

	// status 自检：soffice 定位为空。
	sr, err := hc.call(2, "plugin.call", map[string]any{
		"pluginId": "doc-convert", "method": "status", "params": map[string]any{},
	}, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var st struct {
		Office string `json:"soffice"`
	}
	if err := json.Unmarshal(sr.Result, &st); err != nil {
		t.Fatal(err)
	}
	if st.Office != "" {
		t.Fatalf("soffice 应定位为空: %q", st.Office)
	}

	// docx→pdf（需要 soffice）→ E_TOOL_UNAVAILABLE。
	docxIn := filepath.Join(inst.root, "x.docx")
	if err := os.WriteFile(docxIn, []byte("PK\x03\x04"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := docConvertCall(t, hc, "docx", "pdf", docxIn,
		filepath.Join(inst.root, "x.pdf"), 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if r.Error == nil || r.Error.Code != -32016 || r.Error.Data.Diag != "E_TOOL_UNAVAILABLE" {
		t.Fatalf("soffice 缺失应 -32016 E_TOOL_UNAVAILABLE: %+v", r.Error)
	}
}

// ---- graph 聚合（doc 边 + ocr 边）----

// TestGraphDocEdges：doc-convert + rapidocr-onnx 登记后 graph.edges 聚合断言
// + graph.path md→pdf 多跳路径存在（多跳端到端 registry.call 属 E 段判据）。
func TestGraphDocEdges(t *testing.T) {
	if !lookPath("python") || !lookPath("uv") {
		t.Skip("本机缺 python/uv 环境（SKIP，§14.2）")
	}
	for _, p := range []string{rapidocrAssetPaths.dll, rapidocrAssetPaths.det, rapidocrAssetPaths.rec} {
		if _, err := os.Stat(p); err != nil {
			t.Skipf("本机缺 %s（SKIP，模型/DLL 非 git 产物）", p)
		}
	}
	root := t.TempDir()
	assembleDocConvert(t, root)
	assembleRapidocr(t, root, true)
	if err := os.MkdirAll(filepath.Join(root, "state"), 0o755); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(map[string]any{"grants": map[string][]string{
		"doc-convert":   {"file_read", "file_write", "execute_command"},
		"rapidocr-onnx": {"file_read", "file_write", "local_model"},
	}})
	if err := os.WriteFile(filepath.Join(root, "state", "perms.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	dllSrc, err := os.ReadFile(rapidocrAssetPaths.dll)
	if err != nil {
		t.Fatal(err)
	}
	dllPath := filepath.Join(root, "onnxruntime.dll")
	if err := os.WriteFile(dllPath, dllSrc, 0o644); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"OCT_ONNXRUNTIME_PATH": dllPath}
	if c := os.Getenv("UV_CACHE_DIR"); c != "" {
		env["UV_CACHE_DIR"] = c
	}
	inst := startOctd(t, root, "normal", env)
	hc := inst.client

	resp, err := hc.call(3, "registry.graph.edges", map[string]any{}, 10*time.Second)
	if err != nil {
		t.Fatalf("graph.edges: %v", err)
	}
	if resp.Error != nil {
		t.Fatalf("graph.edges 返回错误: %+v", resp.Error)
	}
	var ev struct {
		Edges []struct {
			From     string `json:"from"`
			To       string `json:"to"`
			PluginID string `json:"pluginId"`
			Method   string `json:"method"`
		} `json:"edges"`
	}
	if err := json.Unmarshal(resp.Result, &ev); err != nil {
		t.Fatal(err)
	}
	owner := map[string]string{}
	for _, e := range ev.Edges {
		owner[e.From+"→"+e.To] = e.PluginID
	}
	// doc 边（md→docx / docx→pdf / pdf→docx）归 doc-convert。
	for _, key := range []string{"md→docx", "docx→pdf", "pdf→docx"} {
		if owner[key] != "doc-convert" {
			t.Fatalf("缺 doc 边 %s（owner=%q）", key, owner[key])
		}
	}
	// ocr 复合边 png→txt 归 rapidocr-onnx。
	if owner["png→txt"] != "rapidocr-onnx" {
		t.Fatalf("缺 ocr 边 png→txt（owner=%q）", owner["png→txt"])
	}

	// graph.path md→pdf：经 docx 多跳（md→docx→pdf，hop≥2）。
	pr, err := hc.call(4, "registry.graph.path", map[string]any{"from": "md", "to": "pdf"}, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var path graphPathResp
	if err := json.Unmarshal(pr.Result, &path); err != nil {
		t.Fatal(err)
	}
	if !path.Found || len(path.Hops) != 2 {
		t.Fatalf("md→pdf 应两跳（md→docx→pdf）: %+v", path)
	}
	if path.Hops[0].PluginID != "doc-convert" || path.Hops[1].PluginID != "doc-convert" {
		t.Fatalf("md→pdf 两跳均应归 doc-convert: %+v", path)
	}
}
