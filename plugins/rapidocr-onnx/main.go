// rapidocr-onnx：OCR tool 插件（§16）。M4 D 段迁移重写：Go purego ORT
// v1.28.2 绑定 + PP-OCRv6 tiny det/rec（权重经 models-root 本地文件，
// gate.model_acquire 取路径——废弃旧版硬编码 D:\AI_Model 绝对路径，坑 11）。
//
// convert 契约（M4 C 段三插件统一口径 + D 段 OCR 扩展）：
//
//	{"input":{"path":P} | {"data":"<base64>"}, "from":"png", "to":"txt"}
//	→ {"from":"png","to":"txt","output":{"text":T}}
//
// 语义口径：
//   - 输入解码失败/坏格式 → E_INVALID_PARAMS(-32602)；
//   - onnxruntime.dll 缺失/sha256 不符/版本不符 → E_TOOL_UNAVAILABLE(-32016)；
//   - det/rec 权重缺失（models-root 无文件）→ E_MODEL_NOT_READY(-32019)；
//   - 每次 convert 用 gate.model_acquire 取模型路径（用后即还，路径缓存
//     复用 session；handover 换路径时重建会话）；
//   - 推理串行（进程内互斥），20 连跑零 UAF（session 跨 Run 复用，tensor
//     随 Run 释放）。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"time"

	sdk "superware/sdk/go"
)

// ortDLLSHA256 是本机随包 onnxruntime.dll（ORT v1.28.2）的发布期校验值，
// 与 manifest.json nativeLibs[0].sha256 同值（单一来源声明，§7.4）。
const ortDLLSHA256 = "7f66f939a881baf4f46a2216496798edf4a1429878b646d12674aa62f27d8a25"

const (
	detModelID = "rapidocr"
	recModelID = "rapidocr-rec"
)

type convertReq struct {
	Input reqInput `json:"input"`
	From  string   `json:"from"`
	To    string   `json:"to"`
}

type reqInput struct {
	Path string `json:"path"`
	Data string `json:"data"` // base64
}

func main() {
	sdk.Main(map[string]sdk.Handler{
		"convert": handleConvert,
		"status":  handleStatus,
	}, sdk.MainOpts{})
}

// acquirePath 经 gate.model_acquire 拿模型文件路径（§9.5 用后即还）。
func acquirePath(ctx context.Context, ch *sdk.Channel, modelID string) (string, error) {
	path, err := ch.Gate().ModelAcquire(ctx, modelID)
	if err != nil {
		return "", err
	}
	_ = ch.Gate().ModelRelease(ctx, modelID)
	return path, nil
}

// modelPathsOnce 缓存模型路径：进程内一次 acquire（resident 策略下模型
// 常驻，无卸载语义；并发 20 连跑时避免逐个排队 acquire 触发信号量
// 排队超时）。文档外扩展（PROBLEMS 登记）：进程退出时未显式 release，
// 依赖 resident 策略资源层回收（H 段验收核查）。
var (
	modelPathMu sync.Mutex
	modelPath   struct {
		det, rec string
		ok       bool
	}
)

// acquirePaths 取 det/rec 权重路径（首次经 gate，之后进程内缓存）。
func acquirePaths(ctx context.Context, ch *sdk.Channel) (det, rec string, err error) {
	modelPathMu.Lock()
	defer modelPathMu.Unlock()
	if modelPath.ok {
		return modelPath.det, modelPath.rec, nil
	}
	det, err = acquirePath(ctx, ch, detModelID)
	if err != nil {
		return "", "", err
	}
	rec, err = acquirePath(ctx, ch, recModelID)
	if err != nil {
		return "", "", err
	}
	modelPath.det, modelPath.rec, modelPath.ok = det, rec, true
	return det, rec, nil
}

func handleConvert(params json.RawMessage, ch *sdk.Channel) (any, error) {
	var q convertReq
	if err := json.Unmarshal(params, &q); err != nil {
		return nil, paramErr("convert 参数非法: " + err.Error())
	}
	from := strings.ToLower(strings.TrimSpace(q.From))
	if from == "" {
		from = "png"
	}
	switch from {
	case "png", "jpg", "jpeg", "bmp", "gif":
	default:
		return nil, paramErr("不支持的输入格式: " + from + "（png/jpg/jpeg/bmp/gif）")
	}
	if to := strings.ToLower(strings.TrimSpace(q.To)); to != "" && to != "txt" {
		return nil, paramErr("rapidocr 仅支持 txt 输出")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// §6.5：OCR 推理属长任务（并发排队时在途可能超 request_timeout_ms 一半），
	// 声明 busy 豁免强探活（§6.5-4）；结束释放。
	release, err := ch.Busy(ctx, 120*time.Second)
	if err != nil {
		return nil, ioErr("busy 声明失败: " + err.Error())
	}
	defer release()

	// 输入：data base64 优先，其次 path 经 gate 读（base64 无损）。
	var raw []byte
	if q.Input.Data != "" {
		b, err := decodeB64Input(q.Input.Data)
		if err != nil {
			return nil, paramErr("input.data base64 非法: " + err.Error())
		}
		raw = b
	} else if q.Input.Path != "" {
		b64, err := ch.Gate().ReadFileBytes(ctx, q.Input.Path)
		if err != nil {
			return nil, ioErr("读输入图片失败: " + err.Error())
		}
		raw = b64
	} else {
		return nil, paramErr("input 必填（path 或 data 二选一）")
	}

	bgr, err := decodeImageBGR(raw, from)
	if err != nil {
		return nil, paramErr("图片解码失败: " + err.Error())
	}

	// 模型路径：acquire（state 校验 + 路径解析；进程内缓存，handover 换
	// 路径的场景随 M4 E 段 capability-gateway 落地时加失效逻辑）。
	detPath, recPath, err := acquirePaths(ctx, ch)
	if err != nil {
		if isModelNotReady(err) {
			return nil, modelNotReady("det/rec 模型不可用: " + err.Error())
		}
		return nil, err
	}
	e, err := ensureOCREngine(ch.HomeDir(), detPath, recPath)
	if err != nil {
		return nil, unavailable(err.Error())
	}

	ocrMu.Lock()
	text, err := runOCR(e, bgr)
	ocrMu.Unlock()
	if err != nil {
		return nil, ioErr(err.Error())
	}
	return map[string]any{
		"from": from,
		"to":   "txt",
		"output": map[string]any{
			"text": text,
		},
	}, nil
}

// handleStatus：自检 DLL（定位 + sha256 + 版本）+ det/rec 权重在位性。
// 任一缺位 → 对应错误码（E_TOOL_UNAVAILABLE / E_MODEL_NOT_READY，§5.8）。
func handleStatus(params json.RawMessage, ch *sdk.Channel) (any, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	eng, err := loadORT(ch.HomeDir())
	if err != nil {
		return nil, err // E_TOOL_UNAVAILABLE
	}
	detPath, recPath, err := acquirePaths(ctx, ch)
	if err != nil {
		return nil, err // 权重缺失 → E_MODEL_NOT_READY 原样透传
	}
	// 文件存在性复核（acquire 已校验 state）。
	for _, p := range []string{detPath, recPath} {
		if _, err := os.Stat(p); err != nil {
			return nil, modelNotReady("权重文件不可读: " + p)
		}
	}
	return map[string]any{
		"ok":      true,
		"backend": "onnxruntime",
		"dll": map[string]any{
			"sha256": eng.dllSum,
		},
		"models": map[string]any{
			"det": detPath,
			"rec": recPath,
		},
	}, nil
}

// 错误构造（§5.8 标准码：-32602 参数、-32010 IO、-32016 工具缺失、
// -32019 模型未就绪；-32005 权限拒绝由内核原样透传，插件不包装）。
// 带 data.diag（M4 C 段口径：SDK 错误帧携带诊断码）。
func paramErr(msg string) error {
	return &sdk.Error{Code: -32602, Message: msg, Data: &sdk.ErrorData{Diag: "E_INVALID_PARAMS"}}
}

func ioErr(msg string) error {
	return &sdk.Error{Code: -32010, Message: msg, Data: &sdk.ErrorData{Diag: "E_IO"}}
}

func unavailable(msg string) error {
	return &sdk.Error{Code: -32016, Message: msg, Data: &sdk.ErrorData{Diag: "E_TOOL_UNAVAILABLE"}}
}

func modelNotReady(msg string) error {
	return &sdk.Error{Code: -32019, Message: msg, Data: &sdk.ErrorData{Diag: "E_MODEL_NOT_READY"}}
}

func isModelNotReady(err error) bool {
	var ee *sdk.Error
	return errors.As(err, &ee) && ee.Code == -32019
}
