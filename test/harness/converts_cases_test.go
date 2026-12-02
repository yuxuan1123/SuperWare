// converts_cases.go：M4 C 段工具插件 batch 1 用例（PLAN-M4 C 段判据）——
//   - TestDataConvertRoundtrip：json/yaml/csv/txt/xlsx 互转往返（语义一致）
//     + output.path 写文件通道
//   - TestDataConvertNegatives：yaml 坏输入 → E_INVALID_PARAMS（非成功帧）；
//     写 xls → E_TOOL_UNAVAILABLE；读不存在文件 → E_IO
//   - TestImageConvertFormats：png/jpg/gif/bmp/svg/webp 采样子集互转 +
//     解码失败 → E_INVALID_PARAMS（§16 不得混用旧 codeParse）
//   - TestMediaConvertGifPng：gif↔png 纯 Go（不依赖 ffmpeg）
//   - TestMediaConvertFfmpeg：wav→mp3→wav 小样本（ffmpeg 缺失 SKIP）
//   - TestMediaConvertM3u8Denied：default 离线 profile URL 输入 → -32005
//   - TestMediaConvertM3u8LocalHTTP：m3u8 profile + gate.net_request 拉流
//     （本地 HTTP 服务器）→ 转码成功
//   - TestGraphConvertEdges：三插件登记后 graph.edges 增边断言 + graph.path
//     单跳 + registry.call graph 单跳端到端
//   - TestConvertLargeStream：>256KB 产物写侧数据面（插件主动开流 → 宿主
//     经事件 hostPipe 连 B 收帧，字节一致）
//
// 口径说明（commit 时如实自述）：C 段三域边集均单跳直达、图内无天然多跳，
// PLAN-M4 C 段判据「registry.call graph 多跳端到端」顺延 D 段 doc 边
// （md→docx→pdf）验证（M3 B 段 graph 多跳机制用例已覆盖）；大文件读侧
// （host→plugin）由 F 段截图链路覆盖，C 段大文件用例聚焦写侧。
package harness

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/csv"
	"encoding/json"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ---- 装配 ----

var convertPluginSpecs = []struct {
	id    string
	exe   string
	entry string
}{
	{"data-convert", "", "data-convert.exe"},
	{"image-convert", "", "image-convert.exe"},
	{"media-convert", "", "media-convert.exe"},
}

// assembleConvertPlugins 把三工具插件装配进临时 root（§4.2 布局）；
// exe 源由 TestMain 构建产物注入（避免包初始化顺序依赖）。
func assembleConvertPlugins(t *testing.T, root string, exes [3]string) {
	t.Helper()
	for i, spec := range convertPluginSpecs {
		spec.exe = exes[i]
		dst := filepath.Join(root, "plugins", spec.id)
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
		cp(filepath.Join(repoRoot, "plugins", spec.id, "manifest.json"), "manifest.json")
		cp(spec.exe, spec.entry)
	}
}

// startConvertOctd 起带三工具插件的 octd，并预写 perms.json 授权三插件
// 各自声明权限（§13.2 声明-授权分离：宿主 UI 二次确认后落 perms.json；
// harness 模拟宿主已授权——正例断言到真实 IO/转码，负例见
// startConvertOctdBare + TestConvertPermDenied）。
func startConvertOctd(t *testing.T) *octdInstance {
	t.Helper()
	return startConvertOctdPerms(t, map[string][]string{
		"data-convert":  {"file_read", "file_write"},
		"image-convert": {"file_read", "file_write", "execute_command"},
		"media-convert": {"file_read", "file_write", "execute_command", "network"},
	})
}

// startConvertOctdBare 不写 perms.json（未授权装配，权限负例用）。
func startConvertOctdBare(t *testing.T) *octdInstance {
	t.Helper()
	root := t.TempDir()
	assembleConvertPlugins(t, root, [3]string{dataConvertExe, imageConvertExe, mediaConvertExe})
	return startOctd(t, root, "normal", nil)
}

// startConvertOctdPerms 通用装配：指定 grants 后预写 root/state/perms.json。
func startConvertOctdPerms(t *testing.T, grants map[string][]string) *octdInstance {
	t.Helper()
	root := t.TempDir()
	assembleConvertPlugins(t, root, [3]string{dataConvertExe, imageConvertExe, mediaConvertExe})
	if err := os.MkdirAll(filepath.Join(root, "state"), 0o755); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(map[string]any{"grants": grants})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "state", "perms.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	return startOctd(t, root, "normal", nil)
}

// convertCall 统一调用面：plugin.start（lazy 拉起）→ plugin.call convert。
func convertCall(t *testing.T, hc *hostClient, pluginID string, params map[string]any, timeout time.Duration) envelope {
	t.Helper()
	if _, err := hc.call(1, "plugin.start", map[string]any{"pluginId": pluginID}, 10*time.Second); err != nil {
		t.Fatalf("plugin.start %s: %v", pluginID, err)
	}
	if !hc.waitPluginState(pluginID, "running", 1, 10*time.Second) {
		t.Fatalf("插件 %s 未 running", pluginID)
	}
	resp, err := hc.call(2, "plugin.call", map[string]any{
		"pluginId": pluginID, "method": "convert", "params": params,
	}, timeout)
	if err != nil {
		t.Fatalf("plugin.call %s.convert: %v", pluginID, err)
	}
	return resp
}

// convertOutput 解析统一转换响应 {from,to,output:{path|text|data,bytes}}。
type convertOutput struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Output struct {
		Path  string `json:"path"`
		Text  string `json:"text"`
		Data  string `json:"data"`
		Bytes int    `json:"bytes"`
	} `json:"output"`
}

func parseConvertOutput(t *testing.T, resp envelope) convertOutput {
	t.Helper()
	if resp.Error != nil {
		t.Fatalf("convert 返回错误: %+v", resp.Error)
	}
	var o convertOutput
	if err := json.Unmarshal(resp.Result, &o); err != nil {
		t.Fatalf("convert 响应解析: %v（%s）", err, resp.Result)
	}
	return o
}

// waitCustomEvent 等待指定类型的事件广播并返回 data（§5.7；宿主经
// hostPipe 收大文件流的事件通知链路）。
func (hc *hostClient) waitCustomEvent(evtType string, timeout time.Duration) (map[string]any, bool) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		hc.seenMu.Lock()
		for _, e := range hc.seen {
			var p struct {
				Type string         `json:"type"`
				Data map[string]any `json:"data"`
			}
			if json.Unmarshal(e.Params, &p) == nil && p.Type == evtType {
				hc.seenMu.Unlock()
				return p.Data, true
			}
		}
		hc.seenMu.Unlock()
		time.Sleep(20 * time.Millisecond)
	}
	return nil, false
}

// waitCustomEventCh 事件轮询通道版（select 可用）。
func waitCustomEventCh(hc *hostClient, evtType string, timeout time.Duration) <-chan map[string]any {
	ch := make(chan map[string]any, 1)
	go func() {
		d, ok := hc.waitCustomEvent(evtType, timeout)
		if !ok {
			close(ch)
			return
		}
		ch <- d
	}()
	return ch
}

// ---- data-convert ----

// TestDataConvertRoundtrip：五格式（json/yaml/csv/txt/xlsx）互转往返
// 语义一致（PLAN-M4 C 段判据「往返字节/语义一致」）。
func TestDataConvertRoundtrip(t *testing.T) {
	inst := startConvertOctd(t)
	hc := inst.client

	// json→yaml→json 语义往返。
	y := parseConvertOutput(t, convertCall(t, hc, "data-convert", map[string]any{
		"from": "json", "to": "yaml",
		"input": map[string]any{"text": `{"a":1,"b":[2,3]}`},
	}, 15*time.Second))
	if !strings.Contains(y.Output.Text, "a: 1") {
		t.Fatalf("json→yaml 输出应含 a: 1: %q", y.Output.Text)
	}
	j := parseConvertOutput(t, convertCall(t, hc, "data-convert", map[string]any{
		"from": "yaml", "to": "json",
		"input": map[string]any{"text": y.Output.Text},
	}, 15*time.Second))
	var back map[string]any
	if err := json.Unmarshal([]byte(j.Output.Text), &back); err != nil {
		t.Fatalf("yaml→json 产物非 json: %v（%q）", err, j.Output.Text)
	}
	if back["a"] != float64(1) {
		t.Fatalf("往返语义不一致: %+v", back)
	}

	// csv→json→csv 表往返（首行表头二维表映射）。
	jj := parseConvertOutput(t, convertCall(t, hc, "data-convert", map[string]any{
		"from": "csv", "to": "json",
		"input": map[string]any{"text": "name,age\nalice,20\nbob,30\n"},
	}, 15*time.Second))
	var rows []map[string]any
	if err := json.Unmarshal([]byte(jj.Output.Text), &rows); err != nil || len(rows) != 2 {
		t.Fatalf("csv→json 失败: %v（%q）", err, jj.Output.Text)
	}
	if rows[0]["name"] != "alice" || rows[1]["age"] != "30" {
		t.Fatalf("csv→json 映射错误: %+v", rows)
	}
	cc := parseConvertOutput(t, convertCall(t, hc, "data-convert", map[string]any{
		"from": "json", "to": "csv",
		"input": map[string]any{"text": jj.Output.Text},
	}, 15*time.Second))
	r := csv.NewReader(strings.NewReader(cc.Output.Text))
	recs, err := r.ReadAll()
	if err != nil || len(recs) != 3 {
		t.Fatalf("json→csv 往返失败: %v（%q）", err, cc.Output.Text)
	}
	col := map[string]int{}
	for j, h := range recs[0] {
		col[h] = j
	}
	if recs[2][col["name"]] != "bob" || recs[1][col["age"]] != "20" {
		t.Fatalf("json→csv 往返映射错误（%q）", cc.Output.Text)
	}

	// txt 原样往返。
	tx := parseConvertOutput(t, convertCall(t, hc, "data-convert", map[string]any{
		"from": "txt", "to": "txt",
		"input": map[string]any{"text": "你好,SuperWare\n"},
	}, 15*time.Second))
	if tx.Output.Text != "你好,SuperWare\n" {
		t.Fatalf("txt→txt 应原样: %q", tx.Output.Text)
	}

	// xlsx 二进制（inline base64）往返。
	x := parseConvertOutput(t, convertCall(t, hc, "data-convert", map[string]any{
		"from": "json", "to": "xlsx",
		"input": map[string]any{"text": `[{"name":"alice","age":"20"}]`},
	}, 15*time.Second))
	if x.Output.Data == "" {
		t.Fatal("json→xlsx 应返回 inline data")
	}
	xb := parseConvertOutput(t, convertCall(t, hc, "data-convert", map[string]any{
		"from": "xlsx", "to": "json",
		"input": map[string]any{"data": x.Output.Data},
	}, 15*time.Second))
	var xrows []map[string]any
	if err := json.Unmarshal([]byte(xb.Output.Text), &xrows); err != nil || len(xrows) != 1 {
		t.Fatalf("xlsx→json 失败: %v（%q）", err, xb.Output.Text)
	}
	if xrows[0]["name"] != "alice" {
		t.Fatalf("xlsx 表映射错误: %+v", xrows)
	}

	// output.path 写文件通道（gate.file_write）。
	outPath := filepath.Join(inst.root, "out.csv")
	pc := parseConvertOutput(t, convertCall(t, hc, "data-convert", map[string]any{
		"from": "json", "to": "csv",
		"input":   map[string]any{"text": `[{"name":"alice","age":"20"}]`},
		"output":  map[string]any{"path": outPath},
	}, 15*time.Second))
	if pc.Output.Path != outPath {
		t.Fatalf("output.path 应回显: %+v", pc.Output)
	}
	got, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("读产物文件: %v", err)
	}
	if !strings.Contains(string(got), "alice") {
		t.Fatalf("产物文件内容错误: %q", got)
	}
}

// TestDataConvertNegatives：yaml 坏输入报错（禁止伪装成功）→ -32602；
// 写 xls → -32016；读不存在文件 → -32010。
func TestDataConvertNegatives(t *testing.T) {
	inst := startConvertOctd(t)
	hc := inst.client

	resp := convertCall(t, hc, "data-convert", map[string]any{
		"from": "yaml", "to": "json",
		"input": map[string]any{"text": "a: [unclosed\n"},
	}, 15*time.Second)
	if resp.Error == nil {
		t.Fatal("yaml 坏输入应报错（禁止伪装成功）")
	}
	if resp.Error.Code != -32602 || resp.Error.Data.Diag != "E_INVALID_PARAMS" {
		t.Fatalf("yaml 坏输入应 -32602 E_INVALID_PARAMS: %+v", resp.Error)
	}

	resp = convertCall(t, hc, "data-convert", map[string]any{
		"from": "json", "to": "xls",
		"input": map[string]any{"text": `{"a":1}`},
	}, 15*time.Second)
	if resp.Error == nil || resp.Error.Code != -32016 {
		t.Fatalf("写 xls 应 -32016 E_TOOL_UNAVAILABLE: %+v", resp.Error)
	}

	resp = convertCall(t, hc, "data-convert", map[string]any{
		"from": "json", "to": "yaml",
		"input": map[string]any{"path": filepath.Join(inst.root, "不存在.json")},
	}, 15*time.Second)
	if resp.Error == nil || resp.Error.Code != -32010 {
		t.Fatalf("读不存在文件应 -32010 E_IO: %+v", resp.Error)
	}
}

// TestConvertPermDenied：未授权装配下权限拒绝原样透传 -32005
// （§13.2 声明-授权分离 + C 段错误码口径：越权 → E_PERMISSION_DENIED，
// 禁止被插件包装成 E_IO / E_TOOL_UNAVAILABLE 伪装）。
func TestConvertPermDenied(t *testing.T) {
	inst := startConvertOctdBare(t)
	hc := inst.client

	// file_read 未授权：data-convert path 输入 → -32005（而非 -32010）。
	resp := convertCall(t, hc, "data-convert", map[string]any{
		"from": "json", "to": "yaml",
		"input": map[string]any{"path": filepath.Join(inst.root, "a.json")},
	}, 15*time.Second)
	if resp.Error == nil || resp.Error.Code != -32005 || resp.Error.Data.Diag != "E_PERMISSION_DENIED" {
		t.Fatalf("未授权 file_read 应 -32005 E_PERMISSION_DENIED: %+v", resp.Error)
	}

	// execute_command 未授权：image-convert png→webp（outtool 路径）
	// → -32005（而非 -32016 工具不可用）。
	resp = convertCall(t, hc, "image-convert", map[string]any{
		"from": "png", "to": "webp",
		"input": map[string]any{"data": base64.StdEncoding.EncodeToString(synthPNG(t, 7))},
	}, 15*time.Second)
	if resp.Error == nil || resp.Error.Code != -32005 || resp.Error.Data.Diag != "E_PERMISSION_DENIED" {
		t.Fatalf("未授权 execute_command 应 -32005 E_PERMISSION_DENIED: %+v", resp.Error)
	}

	// network 未授权：media-convert m3u8 profile URL 输入 → gate.net_request
	// 内核拒绝 -32005（§13.2 network 位是最终执行闸）。
	resp = convertCall(t, hc, "media-convert", map[string]any{
		"from": "wav", "to": "mp3", "profile": "m3u8",
		"input": map[string]any{"text": "http://127.0.0.1:1/x.wav"},
	}, 15*time.Second)
	if resp.Error == nil || resp.Error.Code != -32005 || resp.Error.Data.Diag != "E_PERMISSION_DENIED" {
		t.Fatalf("未授权 network 应 -32005 E_PERMISSION_DENIED: %+v", resp.Error)
	}
}

// ---- image-convert ----

// synthPNG 生成 4×4 纯色 png（测试样例）。
func synthPNG(t *testing.T, c uint8) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			img.SetRGBA(x, y, color.RGBA{R: c, G: c, B: c, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestImageConvertFormats：七格式采样子集（png/jpg/gif/bmp/svg/webp）
// 互转 + svg 纯 Go 回落（PLAN-M4 C 段判据）。
func TestImageConvertFormats(t *testing.T) {
	inst := startConvertOctd(t)
	hc := inst.client
	conv := func(params map[string]any) convertOutput {
		t.Helper()
		return parseConvertOutput(t, convertCall(t, hc, "image-convert", params, 30*time.Second))
	}

	pngBytes := synthPNG(t, 0)
	b64 := base64.StdEncoding.EncodeToString(pngBytes)
	// png→jpg→png→gif→bmp→png 链（每步 inline data）。
	jpgOut := conv(map[string]any{"from": "png", "to": "jpg", "input": map[string]any{"data": b64}})
	img, err := jpeg.Decode(bytes.NewReader(mustB64(t, jpgOut.Output.Data)))
	if err != nil || img.Bounds().Dx() != 4 {
		t.Fatalf("jpg 产物解码失败: %v", err)
	}
	png2 := conv(map[string]any{"from": "jpg", "to": "png", "input": map[string]any{"data": jpgOut.Output.Data}})
	if img2, err := png.Decode(bytes.NewReader(mustB64(t, png2.Output.Data))); err != nil || img2.Bounds().Dx() != 4 {
		t.Fatalf("jpg→png 解码失败: %v", err)
	}
	gifOut := conv(map[string]any{"from": "png", "to": "gif", "input": map[string]any{"data": png2.Output.Data}})
	if _, err := gif.Decode(bytes.NewReader(mustB64(t, gifOut.Output.Data))); err != nil {
		t.Fatalf("gif 产物解码失败: %v", err)
	}
	bmpOut := conv(map[string]any{"from": "gif", "to": "bmp", "input": map[string]any{"data": gifOut.Output.Data}})
	png3 := conv(map[string]any{"from": "bmp", "to": "png", "input": map[string]any{"data": bmpOut.Output.Data}})
	if img3, err := png.Decode(bytes.NewReader(mustB64(t, png3.Output.Data))); err != nil || img3.Bounds().Dx() != 4 {
		t.Fatalf("bmp 往返解码失败: %v", err)
	}

	// svg→png：resvg/rsvg-convert 或纯 Go 回落（512 视口）。
	svgDoc := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><rect width="8" height="8" fill="#c00"/></svg>`
	svgOut := conv(map[string]any{"from": "svg", "to": "png",
		"input": map[string]any{"data": base64.StdEncoding.EncodeToString([]byte(svgDoc))}})
	sim, err := png.Decode(bytes.NewReader(mustB64(t, svgOut.Output.Data)))
	if err != nil || sim.Bounds().Dx() != 512 {
		t.Fatalf("svg→png 应 512 视口: %v（%+v）", err, sim.Bounds())
	}

	// webp（ffmpeg outtool）：缺失 SKIP 该子项（externalDependencies optional）。
	if lookPath("ffmpeg") {
		webpOut := conv(map[string]any{"from": "png", "to": "webp", "input": map[string]any{"data": png2.Output.Data}})
		back := conv(map[string]any{"from": "webp", "to": "png", "input": map[string]any{"data": webpOut.Output.Data}})
		if _, err := png.Decode(bytes.NewReader(mustB64(t, back.Output.Data))); err != nil {
			t.Fatalf("webp 往返解码失败: %v", err)
		}
	} else {
		t.Log("本机缺 ffmpeg：webp/avif 子项 SKIP")
	}

	// 解码失败 → -32602 E_INVALID_PARAMS（§16：不得混用旧 codeParse）。
	resp := convertCall(t, hc, "image-convert", map[string]any{
		"from": "png", "to": "jpg",
		"input": map[string]any{"data": base64.StdEncoding.EncodeToString([]byte("不是png"))},
	}, 15*time.Second)
	if resp.Error == nil || resp.Error.Code != -32602 {
		t.Fatalf("png 解码失败应 -32602: %+v", resp.Error)
	}
}

func mustB64(t *testing.T, s string) []byte {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		t.Fatalf("base64 解码: %v", err)
	}
	return b
}

// ---- media-convert ----

// synthWav 生成 0.5s 8kHz 16bit 单声道正弦 wav（测试小样本）。
func synthWav() []byte {
	const (
		sampleRate = 8000
		seconds    = 0.5
	)
	n := int(sampleRate * seconds)
	var buf bytes.Buffer
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(36+n*2))
	buf.WriteString("WAVEfmt ")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate*2))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(2))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(16))
	buf.WriteString("data")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(n*2))
	for i := 0; i < n; i++ {
		v := int16(math.Sin(2*math.Pi*440*float64(i)/sampleRate) * 12000)
		_ = binary.Write(&buf, binary.LittleEndian, v)
	}
	return buf.Bytes()
}

// TestMediaConvertGifPng：gif↔png 纯 Go（不依赖 ffmpeg）。
func TestMediaConvertGifPng(t *testing.T) {
	inst := startConvertOctd(t)
	hc := inst.client

	// png→gif。
	g := parseConvertOutput(t, convertCall(t, hc, "media-convert", map[string]any{
		"from": "png", "to": "gif",
		"input": map[string]any{"data": base64.StdEncoding.EncodeToString(synthPNG(t, 0))},
	}, 15*time.Second))
	if _, err := gif.Decode(bytes.NewReader(mustB64(t, g.Output.Data))); err != nil {
		t.Fatalf("png→gif 产物解码失败: %v", err)
	}
	// gif→png（取首帧）。
	p := parseConvertOutput(t, convertCall(t, hc, "media-convert", map[string]any{
		"from": "gif", "to": "png",
		"input": map[string]any{"data": g.Output.Data},
	}, 15*time.Second))
	if img, err := png.Decode(bytes.NewReader(mustB64(t, p.Output.Data))); err != nil || img.Bounds().Dx() != 4 {
		t.Fatalf("gif→png 解码失败: %v", err)
	}
}

// assertMP3Frame：mp3 帧同步字断言（跳过 ffmpeg 可能写入的 ID3v2 标签头）。
func assertMP3Frame(t *testing.T, b []byte) {
	t.Helper()
	i := 0
	if len(b) >= 10 && string(b[:3]) == "ID3" {
		// ID3v2 头：10 字节定长 + syncsafe 大小。
		size := int(b[6])<<21 | int(b[7])<<14 | int(b[8])<<7 | int(b[9])
		i = 10 + size
	}
	if len(b) < i+2 || b[i] != 0xFF || b[i+1]&0xE0 != 0xE0 {
		t.Fatalf("mp3 产物非 mp3 帧: % x", b[:min(len(b), 12)])
	}
}

// TestMediaConvertFfmpeg：wav→mp3→wav 小样本互转（ffmpeg 缺失 SKIP，
// externalDependencies optional）。
func TestMediaConvertFfmpeg(t *testing.T) {
	if !lookPath("ffmpeg") {
		t.Skip("本机缺 ffmpeg（SKIP，externalDependencies optional）")
	}
	inst := startConvertOctd(t)
	hc := inst.client

	mp3 := parseConvertOutput(t, convertCall(t, hc, "media-convert", map[string]any{
		"from": "wav", "to": "mp3",
		"input": map[string]any{"data": base64.StdEncoding.EncodeToString(synthWav())},
	}, 30*time.Second))
	mb := mustB64(t, mp3.Output.Data)
	assertMP3Frame(t, mb)
	wav := parseConvertOutput(t, convertCall(t, hc, "media-convert", map[string]any{
		"from": "mp3", "to": "wav",
		"input": map[string]any{"data": mp3.Output.Data},
	}, 30*time.Second))
	wb := mustB64(t, wav.Output.Data)
	if len(wb) < 44 || string(wb[:4]) != "RIFF" || string(wb[8:12]) != "WAVE" {
		t.Fatalf("mp3→wav 产物非 wav: % x", wb[:min(12, len(wb))])
	}
}

// TestMediaConvertM3u8Denied：default 离线 profile 下 URL 输入 → -32005
// （§10.4：net:false 是执行不是纸面）。
func TestMediaConvertM3u8Denied(t *testing.T) {
	inst := startConvertOctd(t)
	hc := inst.client
	resp := convertCall(t, hc, "media-convert", map[string]any{
		"from": "m3u8", "to": "mp3",
		"input": map[string]any{"text": "https://example.com/live.m3u8"},
	}, 15*time.Second)
	if resp.Error == nil || resp.Error.Code != -32005 {
		t.Fatalf("default 离线 URL 输入应 -32005 E_PERMISSION_DENIED: %+v", resp.Error)
	}
}

// TestMediaConvertM3u8LocalHTTP：m3u8 profile（显式联网）经 gate.net_request
// 拉流（本地 HTTP 服务器）→ 本地 ffmpeg 转码成功（network 已授权）。
func TestMediaConvertM3u8LocalHTTP(t *testing.T) {
	if !lookPath("ffmpeg") {
		t.Skip("本机缺 ffmpeg（SKIP，externalDependencies optional）")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(synthWav())
	}))
	defer srv.Close()

	inst := startConvertOctd(t)
	hc := inst.client
	mp3 := parseConvertOutput(t, convertCall(t, hc, "media-convert", map[string]any{
		"from": "wav", "to": "mp3", "profile": "m3u8",
		"input": map[string]any{"text": srv.URL + "/sample.wav"},
	}, 30*time.Second))
	mb := mustB64(t, mp3.Output.Data)
	assertMP3Frame(t, mb)
}

// ---- graph 回归 ----

// TestGraphConvertEdges：三插件登记后 graph.edges 增边断言 + graph.path
// 单跳 + registry.call graph 单跳端到端（PLAN-M4 C 段判据；多跳端到端
// 口径：C 段图内无天然多跳，顺延 D 段 doc 边验证）。
func TestGraphConvertEdges(t *testing.T) {
	inst := startConvertOctd(t)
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
			CostMs   int64  `json:"costMs"`
		} `json:"edges"`
	}
	if err := json.Unmarshal(resp.Result, &ev); err != nil {
		t.Fatal(err)
	}
	wantEdges := [][2]string{
		{"json", "yaml"}, {"csv", "json"}, {"json", "xlsx"}, // data-convert（三条不重叠边）
		{"png", "jpg"}, {"bmp", "png"}, {"svg", "png"}, // image-convert 样例（gif 起止边归 media）
		{"gif", "png"}, {"png", "gif"}, {"wav", "mp3"}, // media-convert 样例
	}
	byKey := map[string]bool{}
	for _, e := range ev.Edges {
		byKey[e.From+"→"+e.To] = true
	}
	for _, we := range wantEdges {
		if !byKey[we[0]+"→"+we[1]] {
			t.Fatalf("graph.edges 缺边 %s→%s（全部 %d 条）", we[0], we[1], len(ev.Edges))
		}
	}
	// 边归属断言：json→yaml 归 data-convert、png→jpg 归 image-convert、
	// gif→png 归 media-convert（§10.1 conversions 聚合）。
	owner := map[string]string{}
	for _, e := range ev.Edges {
		owner[e.From+"→"+e.To] = e.PluginID
		if e.Method != "convert" {
			t.Fatalf("边 %s→%s method 应 convert: %+v", e.From, e.To, e)
		}
		if e.CostMs <= 0 {
			t.Fatalf("边 %s→%s costMs 应 >0: %+v", e.From, e.To, e)
		}
	}
	if owner["json→yaml"] != "data-convert" || owner["png→jpg"] != "image-convert" || owner["gif→png"] != "media-convert" {
		t.Fatalf("边归属错误: %+v", owner)
	}

	// graph.path 单跳。
	pr, err := hc.call(4, "registry.graph.path", map[string]any{"from": "json", "to": "yaml"}, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var path graphPathResp
	if err := json.Unmarshal(pr.Result, &path); err != nil {
		t.Fatal(err)
	}
	if !path.Found || path.InPlace || len(path.Hops) != 1 || path.Hops[0].PluginID != "data-convert" {
		t.Fatalf("json→yaml 应单跳 data-convert: %+v", path)
	}

	// registry.call graph 单跳端到端（params 透传统一 convert 契约）。
	cr, err := hc.call(5, "registry.call", map[string]any{
		"graph": "shortest", "from": "json", "to": "yaml",
		"params": map[string]any{
			"from": "json", "to": "yaml",
			"input": map[string]any{"text": `{"a":1}`},
		},
	}, 20*time.Second)
	if err != nil {
		t.Fatalf("registry.call: %v", err)
	}
	if cr.Error != nil {
		t.Fatalf("registry.call 返回错误: %+v", cr.Error)
	}
	var cg callGraphResp
	if err := json.Unmarshal(cr.Result, &cg); err != nil {
		t.Fatal(err)
	}
	var out struct {
		Output struct {
			Text string `json:"text"`
		} `json:"output"`
	}
	if err := json.Unmarshal(cg.Result, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Output.Text, "a: 1") {
		t.Fatalf("graph 单跳产物错误: %q", out.Output.Text)
	}
	if len(cg.Path) != 1 || cg.Path[0].PluginID != "data-convert" {
		t.Fatalf("path = %+v（应单跳 data-convert）", cg.Path)
	}
}

// ---- 大文件数据面（写侧）----

// TestConvertLargeStream：>256KB 产物走数据面（插件主动开流 → Emit 事件
// → 宿主经 hostPipe 连 B 收帧，字节一致；PLAN-M4 C 段「大文件用例」）。
func TestConvertLargeStream(t *testing.T) {
	inst := startConvertOctd(t)
	hc := inst.client

	// 构造 >256KB 输出：8000 行 × 3 列 json → csv（产物 ≈ 400KB，
	// 请求 ≈ 550KB，均低于控制面 6MB 帧上限）。
	var sb strings.Builder
	sb.WriteString("[")
	for i := 0; i < 8000; i++ {
		if i > 0 {
			sb.WriteString(",")
		}
		sb.WriteString(`{"n":`)
		sb.WriteString(jsonNum(i))
		sb.WriteString(`,"name":"superware-fixture-row-number-`)
		sb.WriteString(jsonNum(i))
		sb.WriteString(`","val":`)
		sb.WriteString(jsonNum(i))
		sb.WriteString("}")
	}
	sb.WriteString("]")

	outPath := filepath.Join(inst.root, "big.csv")
	// 插件开流后立即 Emit + Write 单帧；事件先到宿主再写帧（datach 双端
	// 10s 连接窗口内自洽，listener 排队不丢连接）。
	done := make(chan envelope, 1)
	go func() {
		resp, err := hc.call(6, "plugin.start", map[string]any{"pluginId": "data-convert"}, 10*time.Second)
		if err != nil {
			t.Errorf("plugin.start: %v", err)
			done <- envelope{}
			return
		}
		_ = resp
		// 插件已 running 由事件断言兜底（开流响应会等插件调用完成）。
		r, err := hc.call(7, "plugin.call", map[string]any{
			"pluginId": "data-convert", "method": "convert",
			"params": map[string]any{
				"from": "json", "to": "csv",
				"input":  map[string]any{"text": sb.String()},
				"output": map[string]any{"path": outPath},
			},
		}, 30*time.Second)
		if err != nil {
			t.Errorf("plugin.call: %v", err)
		}
		done <- r
	}()

	// 宿主侧等事件 → 连 hostPipe → 读帧（4B LE length + payload）；
	// 事件与插件响应双路监听（响应先到说明流链失败，立即定位）。
	var data map[string]any
	select {
	case resp := <-done:
		t.Fatalf("convert 在事件前返回: err=%+v", resp.Error)
	case data = <-waitCustomEventCh(hc, "data-convert.stream", 20*time.Second):
		if data == nil {
			t.Fatal("未收到 data-convert.stream 事件")
		}
	}
	hostPipe, _ := data["hostPipe"].(string)
	if hostPipe == "" {
		t.Fatalf("事件缺 hostPipe: %+v", data)
	}
	conn, err := dialHostPipe(hostPipe)
	if err != nil {
		t.Fatalf("宿主连 B 端: %v", err)
	}
	payload, err := readFrame(conn)
	if err != nil {
		t.Fatalf("宿主读帧: %v", err)
	}
	_ = conn.Close()

	if len(payload) <= 256*1024 {
		t.Fatalf("大产物应走数据面（>256KB），帧长 %d", len(payload))
	}
	if int64(len(payload)) != int64(data["bytes"].(float64)) {
		t.Fatalf("帧长与事件 bytes 不一致: %d vs %v", len(payload), data["bytes"])
	}
	// 帧字节可解析：csv 行数 = 表头 + 8000。
	r := csv.NewReader(bytes.NewReader(payload))
	recs, err := r.ReadAll()
	if err != nil || len(recs) != 8001 {
		t.Fatalf("大帧 csv 解析失败: %v（%d 行）", err, len(recs))
	}
	// 宿主落盘（大文件写侧的宿主职责）。
	if err := os.WriteFile(outPath, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	// 插件响应：output.path 回显 + bytes 与帧一致。
	resp := <-done
	if resp.Error != nil {
		t.Fatalf("convert 返回错误: %+v", resp.Error)
	}
	var co convertOutput
	if err := json.Unmarshal(resp.Result, &co); err != nil {
		t.Fatal(err)
	}
	if co.Output.Path != outPath || co.Output.Bytes != len(payload) {
		t.Fatalf("响应 output 与数据面不一致: %+v（帧长 %d）", co.Output, len(payload))
	}
}

func jsonNum(i int) string {
	b, _ := json.Marshal(i)
	return string(b)
}
