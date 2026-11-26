// Package protocol 实现 §5.1 帧格式的手写基元（NDJSON over stdio）。
//
// 生成常量与类型见 generated.go（由 tools/protogen 从 schema/ 单源生成，勿手改）；
// schema 真源副本与内嵌见 embed.go（生成物，勿手改）。
package protocol

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// JSONRPCVersion 是全部帧信封统一携带的协议版本号（§5.6.1：帧信封统一含 jsonrpc:"2.0"）。
const JSONRPCVersion = "2.0"

// DefaultMaxLineBytes 是控制面单行硬上限（§5.2-7：默认 8MB，硬上限 8MB）。
const DefaultMaxLineBytes = 8 * 1024 * 1024

// ErrLineTooLong 表示读到的行超过 limits.stdout_line_bytes（§5.2-7：
// 超长行截断丢弃 + warn，不终止读循环；E_FRAME_TOO_LARGE 的数据面语义见 §3.5）。
var ErrLineTooLong = errors.New("protocol: line exceeds stdout_line_bytes limit")

// ErrBadFrame 表示帧结构不符合 §5.1/§5.6.1 信封规则（缺 jsonrpc、缺 id 等）。
var ErrBadFrame = errors.New("protocol: malformed frame envelope")

// ID 由调用方生成，字符串或数字皆可；内核原样回显（§5.1）。
// 用 RawMessage 存储保证回显时字节级一致。
type ID = json.RawMessage

// RequestMeta 是请求帧的可选元数据（§5.1：meta.timeoutMs）。
type RequestMeta struct {
	TimeoutMs int64 `json:"timeoutMs,omitempty"`
}

// Request 是请求帧信封（§5.1）。
type Request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
	Meta    *RequestMeta    `json:"meta,omitempty"`
}

// Response 是成功帧信封（§5.1）。
type Response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
}

// ErrorData 是失败帧 error.data（§5.8：诊断码走 error.data.diag；
// 插件错误经 data.pluginCode 自定义子码；多跳编排失败经 data.hop 指明失败跳）。
type ErrorData struct {
	Diag       string          `json:"diag,omitempty"`
	PluginCode json.RawMessage `json:"pluginCode,omitempty"`
	Hop        *int            `json:"hop,omitempty"`
}

// RPCError 是失败帧的 error 段（§5.1）。
type RPCError struct {
	Code    int        `json:"code"`
	Message string     `json:"message"`
	Data    *ErrorData `json:"data,omitempty"`
}

// ErrorFrame 是失败帧信封（§5.1）。
type ErrorFrame struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Error   RPCError        `json:"error"`
}

// Notification 是通知帧信封（§5.1：无 id，无响应）。
type Notification struct {
	JSONRPC string          `json:"jsonrpc"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

// EventParams 是事件帧 params（§5.7：由内核广播给宿主）。
type EventParams struct {
	Source string          `json:"source"`
	Type   string          `json:"type"`
	Data   json.RawMessage `json:"data"`
}

// Envelope 是帧信封的最小判别视图：请求/响应必须有 id 且原样回显，
// 通知/事件无 id（§5.6.1）。
type Envelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// Kind 是帧类别（§5.6.1 四类信封）。
type Kind int

const (
	// KindRequest 请求帧：有 id、有 method、无 result/error。
	KindRequest Kind = iota
	// KindResponse 成功帧：有 id、有 result。
	KindResponse
	// KindError 失败帧：有 id、有 error。
	KindError
	// KindNotification 通知/事件帧：无 id（§5.1/§5.7）。
	KindNotification
)

// String 返回帧类别名。
func (k Kind) String() string {
	switch k {
	case KindRequest:
		return "request"
	case KindResponse:
		return "response"
	case KindError:
		return "error"
	case KindNotification:
		return "notification"
	default:
		return "unknown"
	}
}

// Classify 按 §5.6.1 信封规则判别帧类别。
// jsonrpc 缺失或非 "2.0" 一律返回 ErrBadFrame（§5.6.1：帧信封统一含 jsonrpc:"2.0"）。
func Classify(env *Envelope) (Kind, error) {
	if env == nil || env.JSONRPC != JSONRPCVersion {
		return 0, fmt.Errorf("%w: jsonrpc must be %q", ErrBadFrame, JSONRPCVersion)
	}
	if len(env.ID) == 0 || bytes.Equal(env.ID, []byte("null")) {
		// 无 id：通知（§5.1）。
		if env.Error != nil || len(env.Result) != 0 {
			return 0, fmt.Errorf("%w: response/error frame requires id", ErrBadFrame)
		}
		return KindNotification, nil
	}
	// 有 id：请求 / 成功 / 失败（§5.1）。
	switch {
	case env.Error != nil:
		return KindError, nil
	case len(env.Result) != 0:
		return KindResponse, nil
	case env.Method != "":
		return KindRequest, nil
	default:
		return 0, fmt.Errorf("%w: frame with id has neither method, result nor error", ErrBadFrame)
	}
}

// WriteFrame 按 §5.1 输出一行一条 JSON（'\n' 结尾）。
// json.Marshal 默认无缩进，天然禁止 pretty-print（§5.1）。
func WriteFrame(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	_, err = w.Write(b)
	return err
}

// ReadLine 从 NDJSON 流读取一行（剥离行尾 '\n'，容忍 '\r'）。
// 超过 maxLineBytes 的行：截断丢弃并返回 ErrLineTooLong，不终止读循环（§5.2-7）。
// 首个非空行的 UTF-8 BOM 被容忍（§17 坑 1：PowerShell/子进程输出带 BOM）。
func ReadLine(r *bufio.Reader, maxLineBytes int64) ([]byte, error) {
	if maxLineBytes <= 0 {
		maxLineBytes = DefaultMaxLineBytes
	}
	line, err := readLineRaw(r, maxLineBytes)
	if err != nil {
		return nil, err
	}
	line = bytes.TrimSuffix(line, []byte("\n"))
	line = bytes.TrimSuffix(line, []byte("\r"))
	line = bytes.TrimPrefix(line, []byte("\xef\xbb\xbf")) // UTF-8 BOM
	return line, nil
}

// readLineRaw 逐块读取直到 '\n'；超限返回已读部分 + ErrLineTooLong。
func readLineRaw(r *bufio.Reader, maxLineBytes int64) ([]byte, error) {
	var buf []byte
	for {
		chunk, err := r.ReadSlice('\n')
		buf = append(buf, chunk...)
		if int64(len(buf)) > maxLineBytes {
			// 丢弃该行剩余部分（§5.2-7：截断丢弃 + warn，不终止读循环）。
			if err == bufio.ErrBufferFull {
				continue // 继续吃满当前块
			}
			return buf, ErrLineTooLong
		}
		switch err {
		case nil:
			return buf, nil
		case bufio.ErrBufferFull:
			continue // 行未结束，继续读
		case io.EOF:
			if len(buf) == 0 {
				return nil, io.EOF
			}
			return buf, nil // 末行无换行也返回（调用方决定是否容忍）
		default:
			return buf, err
		}
	}
}

// DecodeEnvelope 解码一行并返回信封判别视图。
func DecodeEnvelope(line []byte) (*Envelope, error) {
	var env Envelope
	if err := json.Unmarshal(line, &env); err != nil {
		return nil, err
	}
	return &env, nil
}
