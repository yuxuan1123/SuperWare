// Package harness 实现 §14.2 契约层坏帧矩阵（表驱动，唯一真源 cases.go）
// 与 §2.5 perf 自检统计。每个用例独立 octd 实例（临时 root），断言只依据：
//   - 宿主连接上的请求响应与事件广播（§5.4/§5.7）
//   - root/state/registry.json 审计（§6.8 唯一真源）
//   - root/state/logs/*.jsonl 结构化日志（§6.1 ②）
//
// M1 起（A 段，Job Object 落地）可断言进程树回收语义（§6.6；
// docs/PROBLEMS.md P1 已关闭，spawntree-go 用例）。
//
// 装配/客户端/断言辅助在 harness.go（非测试文件，可被 go build 覆盖）；
// 本文件只含测试入口（TestMain + 矩阵驱动）。
package harness

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	// 启动自清理：强杀/超时/CI 取消导致 defer 不执行时，上一轮 build 目录
	// 残留在 %TEMP%（每轮 ~100MB；2026-12-02 本机积累 117 个 ≈ 12.3GB，
	// PROBLEMS 登记）。>24h 的 harness-bin-* 一律删除。
	if entries, err := os.ReadDir(os.TempDir()); err == nil {
		cutoff := time.Now().Add(-24 * time.Hour)
		for _, e := range entries {
			if !e.IsDir() || !strings.HasPrefix(e.Name(), "harness-bin-") {
				continue
			}
			info, err := e.Info()
			if err == nil && info.ModTime().Before(cutoff) {
				_ = os.RemoveAll(filepath.Join(os.TempDir(), e.Name()))
			}
		}
	}
	wd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "harness: 取工作目录:", err)
		os.Exit(1)
	}
	repoRoot = filepath.Clean(filepath.Join(wd, "..", ".."))
	tmp, err := os.MkdirTemp("", "harness-bin-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, "harness: 建临时目录:", err)
		os.Exit(1)
	}
	defer os.RemoveAll(tmp)
	octdExe = filepath.Join(tmp, "octd.exe")
	goExe = filepath.Join(tmp, "oct.hello-go.exe")
	// M3 B 段：转化域 graph 三插件（同一源码 graphplug 按 exe 名扮演三角色）。
	graphExeMD2DOCX = filepath.Join(tmp, "graph-md2docx.exe")
	graphExeDOCX2PDF = filepath.Join(tmp, "graph-docx2pdf.exe")
	graphExeDirect = filepath.Join(tmp, "graph-direct.exe")
	// M3 C 段：模型登记 fixture（providesModels 聚合）。
	modelExe = filepath.Join(tmp, "modelplug.exe")
	// M3 E 段：数据面 fixture（dataChannel 声明 + announce 后写 1MB）。
	streamExe = filepath.Join(tmp, "streamplug.exe")
	// M4 C 段：工具插件 batch 1（data/image/media-convert）。
	dataConvertExe = filepath.Join(tmp, "data-convert.exe")
	imageConvertExe = filepath.Join(tmp, "image-convert.exe")
	mediaConvertExe = filepath.Join(tmp, "media-convert.exe")
	// M4 D 段：rapidocr-onnx（doc-convert 为 Python 源码复制，无需构建）。
	rapidocrExe = filepath.Join(tmp, "rapidocr-onnx.exe")
	// M4 E 段：conversion 编排器 + capability-gateway + gwplug 四角色 provider。
	conversionExe = filepath.Join(tmp, "conversion.exe")
	gatewayExe = filepath.Join(tmp, "capability-gateway.exe")
	gwOcrPrimaryExe = filepath.Join(tmp, "gw-ocr-primary.exe")
	gwOcrFallbackExe = filepath.Join(tmp, "gw-ocr-fallback.exe")
	gwTransExe = filepath.Join(tmp, "gw-trans-provider.exe")
	gwIOErrExe = filepath.Join(tmp, "gw-io-err.exe")
	// M4 F 段：translate 插件 + 采集 fixture（SDK CaptureScreen 用例）。
	translateExe = filepath.Join(tmp, "translate.exe")
	captureExe = filepath.Join(tmp, "captureplug.exe")
	octctlExe = filepath.Join(tmp, "octctl.exe")
	// M5 D 段：插件 batch 1（tree/hashcheck/hardware/mdeditor）。
	treeExe = filepath.Join(tmp, "tree.exe")
	hashcheckExe = filepath.Join(tmp, "hashcheck.exe")
	hardwareExe = filepath.Join(tmp, "hardware.exe")
	mdeditorExe = filepath.Join(tmp, "mdeditor.exe")
	// M5 E 段：插件 batch 2（home/colorpicker/seat-query）。
	homeExe = filepath.Join(tmp, "home.exe")
	colorpickerExe = filepath.Join(tmp, "colorpicker.exe")
	seatQueryExe = filepath.Join(tmp, "seat-query.exe")
	// M5 F 段：插件 batch 3（proxy/sync/oim；napi_rs_tool 为 Node 源码复制）
	// + 进程替身（faketool 编译成 reg.exe / mihomo.exe 两角色）。
	proxyExe = filepath.Join(tmp, "proxy.exe")
	syncExe = filepath.Join(tmp, "sync.exe")
	oimExe = filepath.Join(tmp, "oim.exe")
	fakeRegExe = filepath.Join(tmp, "fakereg.exe")
	fakeMihomoExe = filepath.Join(tmp, "mihomo.exe")
	build := func(out, pkg string) {
		cmd := exec.Command("go", "build", "-o", out, pkg)
		cmd.Dir = repoRoot
		if b, err := cmd.CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "harness: 构建 %s 失败: %v\n%s\n", pkg, err, b)
			os.Exit(1)
		}
	}
	build(octdExe, "./kernel/cmd/octd")
	build(goExe, "./examples/hello-go")
	build(graphExeMD2DOCX, "./examples/graphplug")
	build(graphExeDOCX2PDF, "./examples/graphplug")
	build(graphExeDirect, "./examples/graphplug")
	build(modelExe, "./examples/modelplug")
	build(streamExe, "./examples/streamplug")
	build(dataConvertExe, "./plugins/data-convert")
	build(imageConvertExe, "./plugins/image-convert")
	build(mediaConvertExe, "./plugins/media-convert")
	build(rapidocrExe, "./plugins/rapidocr-onnx")
	build(conversionExe, "./plugins/conversion")
	build(gatewayExe, "./plugins/capability-gateway")
	build(gwOcrPrimaryExe, "./examples/gwplug")
	build(gwOcrFallbackExe, "./examples/gwplug")
	build(gwTransExe, "./examples/gwplug")
	build(gwIOErrExe, "./examples/gwplug")
	build(translateExe, "./plugins/translate")
	build(captureExe, "./examples/captureplug")
	build(octctlExe, "./kernel/cmd/octctl")
	build(treeExe, "./plugins/tree")
	build(hashcheckExe, "./plugins/hashcheck")
	build(hardwareExe, "./plugins/hardware")
	build(mdeditorExe, "./plugins/mdeditor")
	build(homeExe, "./plugins/home")
	build(colorpickerExe, "./plugins/colorpicker")
	build(seatQueryExe, "./plugins/seat-query")
	build(proxyExe, "./plugins/proxy")
	build(syncExe, "./plugins/sync")
	build(oimExe, "./plugins/oim")
	build(fakeRegExe, "./examples/faketool")
	build(fakeMihomoExe, "./examples/faketool")
	os.Exit(m.Run())
}

// ---- 用例驱动 ----

// TestContractMatrix 坏帧矩阵：7 模式 × 3 语言 = 21 用例 + T7 RPC 路由正例。
// 用例定义见 cases.go（唯一真源）。缺解释器的语言 SKIP 并标红（§14.2）。
func TestContractMatrix(t *testing.T) {
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			// M1 D 段起 hello-py 带 codeDeps（§8.3）：py 用例需要真实 uv
			// 装依赖（uvProvider e2e 主路径，PLAN 调整 ②）。CI runner 缺
			// uv/python 时 SKIP 并标红（§14.2）。
			// deps-missing-py 例外：它用 PATH 污染模拟「无 uv 环境」负例，
			// 不依赖真实 uv/python（§8.3 失败路径）。
			if c.lang == langPy && c.name != "deps-missing-py" &&
				(!lookPath("python") || !lookPath("uv")) {
				t.Skip("本机缺 python/uv 环境（SKIP，§14.2：CI runner 必须预装）")
			}
			if c.lang == langNode && !lookPath("node") {
				t.Skip("本机缺 node 解释器（SKIP，§14.2：CI runner 必须预装）")
			}
			runCase(t, c)
		})
	}
}

func runCase(t *testing.T, c testCase) {
	root := t.TempDir()
	pluginID := assemblePlugin(t, root, c.lang)
	if c.setup != nil {
		c.setup(t, root)
	}
	start := time.Now()
	inst := startOctd(t, root, c.mode, c.envPatch)
	t.Logf("cold-start %.0fms", float64(time.Since(start).Microseconds())/1000)

	hc := inst.client
	// 公共驱动：plugin.start（lazy 插件不随 StartAll 拉起，§7.3）。
	// skipAutoStart（P1 lazy 按需拉起用例）：保持未运行，直接 plugin.call。
	if !c.skipAutoStart {
		if _, err := hc.call(1, "plugin.start", map[string]any{"pluginId": pluginID}, 10*time.Second); err != nil {
			t.Fatalf("plugin.start: %v", err)
		}
	}
	c.assert(t, inst, pluginID)
}

// TestKernelStatsEmpty 空 root 的 kernel.stats（§5.6 表，M1 P8）：
// 无插件目录 → {plugins:0,running:0}。
func TestKernelStatsEmpty(t *testing.T) {
	root := t.TempDir()
	inst := startOctd(t, root, "normal", nil)
	hc := inst.client
	resp, err := hc.call(1, "kernel.stats", map[string]any{}, 10*time.Second)
	if err != nil {
		t.Fatalf("kernel.stats: %v", err)
	}
	if resp.Error != nil {
		t.Fatalf("kernel.stats 返回错误: %+v", resp.Error)
	}
	var st struct {
		Plugins    int   `json:"plugins"`
		Running    int   `json:"running"`
		Crashes24h int   `json:"crashes24h"`
		MemBytes   int64 `json:"memBytes"`
	}
	if err := json.Unmarshal(resp.Result, &st); err != nil {
		t.Fatalf("stats result 解析: %v", err)
	}
	if st.Plugins != 0 || st.Running != 0 {
		t.Fatalf("空 root 应 {plugins:0,running:0}，实际 %+v", st)
	}
}
