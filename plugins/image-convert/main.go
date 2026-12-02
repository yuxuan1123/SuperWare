// image-convert：图片格式转换 tool 插件（§16.2：png/jpg/bmp/gif/webp/avif/
// svg 互转）。M4 C 段迁移重写。
//
// 实现面：
//   - 标准库面：png/jpg/gif（gif 取首帧）+ 自写 BMP 编解码（24/32bit 无压缩）；
//   - ffmpeg 面（outtool，execute_command）：webp/avif 编解码（libwebp/
//     libaom-av1），定位 = 内核 PATH（externalDependencies locate:env）；
//   - svg→png：resvg / rsvg-convert（outtool），均缺失回落纯 Go 光栅化
//     （oksvg + rasterx，覆盖常见形状/路径/渐变，不支持滤镜与动画）。
//
// 错误码（§5.8）：解码失败 → E_INVALID_PARAMS(-32602)（不得混用旧
// codeParse——§16 明示）；outtool 三种定位均失败 → E_TOOL_UNAVAILABLE
// (-32016)；IO → E_IO(-32010)。
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"strings"
	"time"

	sdk "superware/sdk/go"
)

type convertReq struct {
	Input  reqInput   `json:"input"`
	From   string     `json:"from"`
	To     string     `json:"to"`
	Output *reqOutput `json:"output"`
}

type reqInput struct {
	Path string `json:"path"`
	Text string `json:"text"`
	Data string `json:"data"` // base64
}

type reqOutput struct {
	Path string `json:"path"`
}

func main() {
	sdk.Main(map[string]sdk.Handler{"convert": handleConvert}, sdk.MainOpts{})
}

func handleConvert(params json.RawMessage, ch *sdk.Channel) (any, error) {
	var q convertReq
	if err := json.Unmarshal(params, &q); err != nil {
		return nil, paramErr("convert 参数非法: " + err.Error())
	}
	from, to := strings.ToLower(strings.TrimSpace(q.From)), strings.ToLower(strings.TrimSpace(q.To))
	if to == "" {
		return nil, paramErr("to 必填")
	}
	if from == "" && q.Input.Path != "" {
		if i := strings.LastIndexByte(q.Input.Path, '.'); i >= 0 {
			from = strings.ToLower(q.Input.Path[i+1:])
		}
	}
	if from == "" {
		return nil, paramErr("from 必填（或 input.path 带扩展名）")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	in, err := loadInput(ctx, ch, q.Input)
	if err != nil {
		return nil, err
	}
	img, err := decodeImage(ctx, ch, in, from)
	if err != nil {
		return nil, err
	}
	out, err := encodeImage(ctx, ch, img, to)
	if err != nil {
		return nil, err
	}
	return emitOutput(ctx, ch, out, from, to, q.Output)
}

func loadInput(ctx context.Context, ch *sdk.Channel, in reqInput) ([]byte, error) {
	switch {
	case in.Path != "":
		b, err := ch.Gate().ReadFileBytes(ctx, in.Path)
		if err != nil {
			if isPermDenied(err) {
				return nil, err
			}
			return nil, ioErr("读取失败: " + err.Error())
		}
		return b, nil
	case in.Data != "":
		return b64Decode(in.Data)
	}
	return nil, paramErr("input 必填（path/data 二选一；图片为二进制，不支持 text）")
}

// ---- 解码（统一标准化为 image.Image）----

func decodeImage(ctx context.Context, ch *sdk.Channel, in []byte, from string) (image.Image, error) {
	switch from {
	case "png":
		img, err := png.Decode(bytes.NewReader(in))
		if err != nil {
			return nil, paramErr("png 解码失败: " + err.Error())
		}
		return img, nil
	case "jpg", "jpeg":
		img, err := jpeg.Decode(bytes.NewReader(in))
		if err != nil {
			return nil, paramErr("jpg 解码失败: " + err.Error())
		}
		return img, nil
	case "gif":
		img, err := gif.Decode(bytes.NewReader(in))
		if err != nil {
			return nil, paramErr("gif 解码失败: " + err.Error())
		}
		return img, nil // 首帧（§16 旧注）
	case "bmp":
		img, err := decodeBMP(in)
		if err != nil {
			return nil, paramErr("bmp 解码失败: " + err.Error())
		}
		return img, nil
	case "webp", "avif":
		return decodeViaFfmpeg(ctx, ch, in, from)
	case "svg":
		return decodeSvg(ctx, ch, in)
	}
	return nil, paramErr("不支持的输入格式: " + from)
}

// decodeViaFfmpeg：webp/avif → png（ffmpeg）→ 标准库解码。
func decodeViaFfmpeg(ctx context.Context, ch *sdk.Channel, in []byte, from string) (image.Image, error) {
	tmp, err := os.MkdirTemp("", "oct-imgdec-")
	if err != nil {
		return nil, ioErr("临时目录失败: " + err.Error())
	}
	defer os.RemoveAll(tmp)
	inP := filepathJoin(tmp, "in."+from)
	outP := filepathJoin(tmp, "out.png")
	if err := os.WriteFile(inP, in, 0o600); err != nil {
		return nil, ioErr("临时输入失败: " + err.Error())
	}
	if err := runTool(ctx, ch, []string{"ffmpeg", "-y", "-i", inP, outP}, "ffmpeg", unavailable("ffmpeg 不可用（"+from+" 解码需要 outtool）")); err != nil {
		return nil, err
	}
	out, err := os.ReadFile(outP)
	if err != nil {
		return nil, ioErr("读解码产物失败: " + err.Error())
	}
	img, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		return nil, paramErr("解码产物非 png（ffmpeg 异常）: " + err.Error())
	}
	return img, nil
}

// decodeSvg：svg→png（resvg / rsvg-convert 优先，均缺失纯 Go 回落）。
func decodeSvg(ctx context.Context, ch *sdk.Channel, in []byte) (image.Image, error) {
	tmp, err := os.MkdirTemp("", "oct-svg-")
	if err != nil {
		return nil, ioErr("临时目录失败: " + err.Error())
	}
	defer os.RemoveAll(tmp)
	inP := filepathJoin(tmp, "in.svg")
	outP := filepathJoin(tmp, "out.png")
	if err := os.WriteFile(inP, in, 0o600); err != nil {
		return nil, ioErr("临时输入失败: " + err.Error())
	}
	// resvg → rsvg-convert 优先级（§16 旧注）。CLI 形态不同：resvg 位置
	// 参数、rsvg-convert 带 -o。任一级失败静默降级到下一级。
	if err := runTool(ctx, ch, []string{"resvg", inP, outP}, "resvg", nil); err == nil {
		if b, e := os.ReadFile(outP); e == nil {
			if img, de := png.Decode(bytes.NewReader(b)); de == nil {
				return img, nil
			}
		}
	}
	if err := runTool(ctx, ch, []string{"rsvg-convert", inP, "-o", outP}, "rsvg-convert", nil); err == nil {
		if b, e := os.ReadFile(outP); e == nil {
			if img, de := png.Decode(bytes.NewReader(b)); de == nil {
				return img, nil
			}
		}
	}
	// 纯 Go 回落（oksvg + rasterx）。
	return rasterizeSvg(in)
}

// runTool 经 gate.execute_command 跑 outtool（argv 完整传递，不经 shell）。
// 内核 exitCode≠0 也回 ok 帧（§13.2 runProcGate 语义），插件按 exitCode
// 判成败。toolMissing 非 nil 且 outtool 缺失/失败 → 该错误。返回 nil = 成功。
func runTool(ctx context.Context, ch *sdk.Channel, argv []string, tool string, toolMissing *sdk.Error) error {
	res, err := ch.Gate().Exec(ctx, argv, 30000)
	if err != nil {
		var ee *sdk.Error
		// §13.2：权限拒绝（-32005）必须原样透传（禁止伪装成工具缺失）；
		// 其余错误（outtool 缺失/启动失败）才映射 toolMissing。
		if asSdkErr(err, &ee) && ee.Code == -32005 {
			return ee
		}
		if asSdkErr(err, &ee) && toolMissing != nil {
			return toolMissing
		}
		return ioErr(tool + " 执行失败: " + err.Error())
	}
	var out struct {
		ExitCode int    `json:"exitCode"`
		Stderr   string `json:"stderr"`
	}
	if b, e := json.Marshal(res); e == nil {
		_ = json.Unmarshal(b, &out)
	}
	if out.ExitCode != 0 {
		if toolMissing != nil {
			return toolMissing
		}
		return ioErr(fmt.Sprintf("%s 退出码 %d: %.300s", tool, out.ExitCode, out.Stderr))
	}
	return nil
}

// ---- 编码 ----

func encodeImage(ctx context.Context, ch *sdk.Channel, img image.Image, to string) ([]byte, error) {
	switch to {
	case "png":
		return encodeStd(img, to)
	case "jpg", "jpeg":
		return encodeStd(img, to)
	case "bmp":
		return encodeBMP(img)
	case "gif":
		return encodeStd(img, to)
	case "webp", "avif":
		return encodeViaFfmpeg(ctx, ch, img, to)
	}
	return nil, paramErr("不支持的输出格式: " + to)
}

func encodeStd(img image.Image, to string) ([]byte, error) {
	var buf bytes.Buffer
	switch to {
	case "png":
		if err := png.Encode(&buf, img); err != nil {
			return nil, ioErr("png 编码失败: " + err.Error())
		}
	case "jpg", "jpeg":
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
			return nil, ioErr("jpg 编码失败: " + err.Error())
		}
	case "gif":
		if err := gif.Encode(&buf, img, nil); err != nil {
			return nil, ioErr("gif 编码失败: " + err.Error())
		}
	}
	return buf.Bytes(), nil
}

func encodeViaFfmpeg(ctx context.Context, ch *sdk.Channel, img image.Image, to string) ([]byte, error) {
	tmp, err := os.MkdirTemp("", "oct-imgenc-")
	if err != nil {
		return nil, ioErr("临时目录失败: " + err.Error())
	}
	defer os.RemoveAll(tmp)
	inP := filepathJoin(tmp, "in.png")
	outP := filepathJoin(tmp, "out."+to)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, ioErr("png 中间编码失败: " + err.Error())
	}
	if err := os.WriteFile(inP, buf.Bytes(), 0o600); err != nil {
		return nil, ioErr("临时输入失败: " + err.Error())
	}
	if err := runTool(ctx, ch, []string{"ffmpeg", "-y", "-i", inP, outP}, "ffmpeg", unavailable("ffmpeg 不可用（"+to+" 编码需要 outtool）")); err != nil {
		return nil, err
	}
	out, err := os.ReadFile(outP)
	if err != nil {
		return nil, ioErr("读转码产物失败: " + err.Error())
	}
	return out, nil
}

// ---- 输出 ----

func emitOutput(ctx context.Context, ch *sdk.Channel, out []byte, from, to string, o *reqOutput) (any, error) {
	if o != nil && o.Path != "" {
		if len(out) > 256*1024 {
			st, hostPipe, err := ch.OpenStream(ctx, "image-convert.out")
			if err != nil {
				return nil, ioErr("数据面开流失败: " + err.Error())
			}
			defer st.Close()
			_ = ch.Emit("image-convert.stream", map[string]any{
				"streamId": st.ID, "hostPipe": hostPipe, "path": o.Path, "bytes": len(out),
			})
			if err := st.Write(out); err != nil {
				return nil, ioErr("数据面写失败: " + err.Error())
			}
		} else if err := ch.Gate().WriteFileBytes(ctx, o.Path, out); err != nil {
			if isPermDenied(err) {
				return nil, err
			}
			return nil, ioErr("写文件失败: " + err.Error())
		}
		return map[string]any{"from": from, "to": to, "output": map[string]any{"path": o.Path, "bytes": len(out)}}, nil
	}
	return map[string]any{"from": from, "to": to, "output": map[string]any{"data": b64Encode(out), "bytes": len(out)}}, nil
}

func paramErr(msg string) *sdk.Error {
	return &sdk.Error{Code: -32602, Message: msg, Data: &sdk.ErrorData{Diag: "E_INVALID_PARAMS"}}
}

func ioErr(msg string) *sdk.Error {
	return &sdk.Error{Code: -32010, Message: msg, Data: &sdk.ErrorData{Diag: "E_IO"}}
}

func unavailable(msg string) *sdk.Error {
	return &sdk.Error{Code: -32016, Message: msg, Data: &sdk.ErrorData{Diag: "E_TOOL_UNAVAILABLE"}}
}

func asSdkErr(err error, target **sdk.Error) bool {
	for err != nil {
		if e, ok := err.(*sdk.Error); ok {
			*target = e
			return true
		}
		type unwrapper interface{ Unwrap() error }
		u, ok := err.(unwrapper)
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

func filepathJoin(dir, name string) string {
	return dir + string(os.PathSeparator) + name
}
