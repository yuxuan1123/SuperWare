// media-convert：音视频转换 tool 插件（§16.2：ffmpeg 音视频互转、抽音频、
// HLS 分片、gif↔png）。M4 C 段迁移重写。
//
// 联网隔离（§10.4）：profiles default 离线（URL 输入拒绝）、m3u8 显式联网
// （用户显式选择才进入；拉流经 gate.net_request——插件不得自建 socket，
// §13.2 network 位是最终执行闸）。「net:false 是执行不是纸面」= 插件侧
// profile 执行 + 内核权限位双保险（PROBLEMS 登记口径）。
//
// outtool：ffmpeg/ffprobe（externalDependencies locate:env optional）；
// 执行经 gate.execute_command（不经 shell，timeout 可调）。
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image/gif"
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
	Profile string    `json:"profile"` // default | m3u8（缺省 default，§10.4）
	Output *reqOutput `json:"output"`
}

type reqInput struct {
	Path string `json:"path"` // 本地文件
	Text string `json:"text"` // http(s) URL（m3u8 拉流输入）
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
	profile := strings.ToLower(strings.TrimSpace(q.Profile))
	if profile == "" {
		profile = "default"
	}
	if profile != "default" && profile != "m3u8" {
		return nil, paramErr("profile 仅支持 default/m3u8（§10.4）")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	// gif↔png 纯 Go（不依赖 ffmpeg）。
	if (from == "gif" && to == "png") || (from == "png" && to == "gif") {
		return convertGifPng(ctx, ch, q, from, to)
	}

	inPath, cleanup, err := resolveInput(ctx, ch, q.Input, from, profile)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	outPath, outCleanup, err := runFfmpeg(ctx, ch, inPath, from, to)
	if err != nil {
		return nil, err
	}
	defer outCleanup()

	out, err := os.ReadFile(outPath)
	if err != nil {
		return nil, ioErr("读转码产物失败: " + err.Error())
	}
	return emitOutput(ctx, ch, out, from, to, q.Output)
}

// resolveInput 输入归一化为本地文件路径：本地 path 直用；URL 走 m3u8
// profile 联网拉流（default 拒绝——§10.4 离线 profile 是执行不是纸面）。
func resolveInput(ctx context.Context, ch *sdk.Channel, in reqInput, from, profile string) (string, func(), error) {
	if in.Path != "" {
		return in.Path, func() {}, nil
	}
	if in.Data != "" {
		// inline base64 输入（C 段统一契约 input.data）：落临时文件后本地 ffmpeg。
		b, err := b64Decode(in.Data)
		if err != nil {
			return "", nil, paramErr("input.data 非 base64: " + err.Error())
		}
		tmp, err := os.MkdirTemp("", "oct-media-in-")
		if err != nil {
			return "", nil, ioErr("临时目录失败: " + err.Error())
		}
		cleanup := func() { os.RemoveAll(tmp) }
		dst := tmp + string(os.PathSeparator) + "in." + from
		if err := os.WriteFile(dst, b, 0o600); err != nil {
			cleanup()
			return "", nil, ioErr("input.data 落盘失败: " + err.Error())
		}
		return dst, cleanup, nil
	}
	if in.Text != "" {
		if !strings.HasPrefix(in.Text, "http://") && !strings.HasPrefix(in.Text, "https://") {
			return "", nil, paramErr("input.text 须为 http(s) URL（m3u8 拉流）")
		}
		if profile != "m3u8" {
			// §10.4：default 离线，URL 输入拒绝（net:false 是执行）。
			return "", nil, &sdk.Error{Code: -32005, Message: "default profile 离线：URL 输入须显式选择 m3u8 profile（§10.4）",
				Data: &sdk.ErrorData{Diag: "E_PERMISSION_DENIED"}}
		}
		tmp, err := os.MkdirTemp("", "oct-m3u8-")
		if err != nil {
			return "", nil, ioErr("临时目录失败: " + err.Error())
		}
		cleanup := func() { os.RemoveAll(tmp) }
		// §13.2：gate.net_request 唯一联网通道（network 位最终执行闸；
		// 未授权 → 内核 E_PERMISSION_DENIED，负例断言）。响应体请求
		// base64 承载（二进制媒体无损过控制面，M4 C 段）。
		res, err := ch.Gate().NetRequest(ctx, map[string]any{
			"url": in.Text, "method": "GET", "encoding": "base64", "timeout_ms": 30000,
		})
		if err != nil {
			cleanup()
			return "", nil, err
		}
		var out struct {
			Status   int    `json:"status"`
			Body     string `json:"body"`
			Encoding string `json:"encoding"`
		}
		if b, e := json.Marshal(res); e == nil {
			_ = json.Unmarshal(b, &out)
		}
		if out.Status < 200 || out.Status >= 300 {
			cleanup()
			return "", nil, ioErr(fmt.Sprintf("m3u8 拉取失败: HTTP %d", out.Status))
		}
		var body []byte
		if out.Encoding == "base64" {
			var e error
			body, e = b64Decode(out.Body)
			if e != nil {
				cleanup()
				return "", nil, ioErr("拉流响应 base64 解码失败: " + e.Error())
			}
		} else {
			body = []byte(out.Body)
		}
		dst := tmp + string(os.PathSeparator) + "stream." + from
		if err := os.WriteFile(dst, body, 0o600); err != nil {
			cleanup()
			return "", nil, ioErr("m3u8 落盘失败: " + err.Error())
		}
		return dst, cleanup, nil
	}
	return "", nil, paramErr("input 必填（path/text/data 三选一）")
}

// runFfmpeg 执行 ffmpeg 转码：抽音频/互转/HLS 分片。产物按 to 的容器语义：
// m3u8 → HLS 分片目录（响应返回 .m3u8 清单路径）。返回产物路径 + 清理函数。
func runFfmpeg(ctx context.Context, ch *sdk.Channel, inPath, from, to string) (string, func(), error) {
	tmp, err := os.MkdirTemp("", "oct-media-")
	if err != nil {
		return "", nil, ioErr("临时目录失败: " + err.Error())
	}
	cleanup := func() { os.RemoveAll(tmp) }
	var argv []string
	outPath := tmp + string(os.PathSeparator) + "out." + to
	switch {
	case to == "mp3" || to == "aac" || to == "opus" || to == "wav" || to == "flac":
		// 视频抽音频 / 音频互转（§16：TTS wav→mp3/aac 接力同链路）。
		argv = []string{"ffmpeg", "-y", "-i", inPath, outPath}
	case to == "m3u8":
		// HLS 分片（含 .ts 分片）。
		outPath = tmp + string(os.PathSeparator) + "index.m3u8"
		argv = []string{"ffmpeg", "-y", "-i", inPath,
			"-c:v", "h264", "-c:a", "aac", "-hls_time", "6",
			"-hls_list_size", "0", outPath}
	case to == "alac":
		// ALAC 无独立容器：.m4a 容器（§16 旧注）。
		outPath = tmp + string(os.PathSeparator) + "out.m4a"
		argv = []string{"ffmpeg", "-y", "-i", inPath, "-c:a", "alac", outPath}
	default:
		// 视频容器互转 h264/aac。
		argv = []string{"ffmpeg", "-y", "-i", inPath, "-c:v", "h264", "-c:a", "aac", outPath}
	}
	res, err := ch.Gate().Exec(ctx, argv, 120000)
	if err != nil {
		var ee *sdk.Error
		if asSdkErr(err, &ee) && ee.Code == -32005 {
			cleanup()
			return "", nil, ee
		}
		cleanup()
		return "", nil, unavailable("ffmpeg 不可用（outtool 缺失）: " + err.Error())
	}
	var out struct {
		ExitCode int    `json:"exitCode"`
		Stderr   string `json:"stderr"`
	}
	if b, e := json.Marshal(res); e == nil {
		_ = json.Unmarshal(b, &out)
	}
	if out.ExitCode != 0 {
		cleanup()
		return "", nil, paramErr(fmt.Sprintf("ffmpeg 转码失败（exit=%d）: %.300s", out.ExitCode, out.Stderr))
	}
	return outPath, cleanup, nil
}

// convertGifPng gif↔png 纯 Go（gif 取首帧 / png 单帧 gif）。
func convertGifPng(ctx context.Context, ch *sdk.Channel, q convertReq, from, to string) (any, error) {
	var in []byte
	if q.Input.Path != "" {
		b, err := ch.Gate().ReadFileBytes(ctx, q.Input.Path)
		if err != nil {
			if isPermDenied(err) {
				return nil, err
			}
			return nil, ioErr("读取失败: " + err.Error())
		}
		in = b
	} else if q.Input.Data != "" {
		var err error
		in, err = b64Decode(q.Input.Data)
		if err != nil {
			return nil, paramErr("input.data 非 base64: " + err.Error())
		}
	} else {
		return nil, paramErr("input 必填（path/data 二选一）")
	}
	var out []byte
	if from == "gif" {
		img, err := gif.Decode(bytes.NewReader(in))
		if err != nil {
			return nil, paramErr("gif 解码失败: " + err.Error())
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			return nil, ioErr("png 编码失败: " + err.Error())
		}
		out = buf.Bytes()
	} else {
		img, err := png.Decode(bytes.NewReader(in))
		if err != nil {
			return nil, paramErr("png 解码失败: " + err.Error())
		}
		var buf bytes.Buffer
		if err := gif.Encode(&buf, img, nil); err != nil {
			return nil, ioErr("gif 编码失败: " + err.Error())
		}
		out = buf.Bytes()
	}
	return emitOutput(ctx, ch, out, from, to, q.Output)
}

func emitOutput(ctx context.Context, ch *sdk.Channel, out []byte, from, to string, o *reqOutput) (any, error) {
	if o != nil && o.Path != "" {
		if len(out) > 256*1024 {
			st, hostPipe, err := ch.OpenStream(ctx, "media-convert.out")
			if err != nil {
				return nil, ioErr("数据面开流失败: " + err.Error())
			}
			defer st.Close()
			_ = ch.Emit("media-convert.stream", map[string]any{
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
