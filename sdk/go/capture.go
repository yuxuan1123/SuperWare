package sdk

// capture.go：gate.capture_screen 客户端封装（M4 F 段，§13.2 OS 采集由
// 宿主执行）。内核响应两种形态（分流阈值 256KB，内核 gates.go）：
//   - 小帧：{format,width,height,size,bytes(base64 PNG)}；
//   - 大帧：{format,width,height,size,streamId,pipeName,hostPipe,maxFrameBytes}，
//     SDK 自连 A 端管道按帧读毕（内核写完关流 → EOF 判结束）。

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
)

// Capture 是截图的 SDK 结果（Bytes 恒为 PNG 原始字节，与分流形态无关）。
type Capture struct {
	Format string
	Width  int
	Height int
	Size   int
	Bytes  []byte
}

// CaptureScreen 截图（gate.capture_screen，§13.2 强制 Check screen）。
// 大帧自动走数据面：连 pipeName → 逐帧读 → EOF（内核写完关流）→ 拼字节。
func (g *GateClient) CaptureScreen(ctx context.Context) (*Capture, error) {
	res, err := g.request(ctx, "gate.capture_screen", map[string]any{})
	if err != nil {
		return nil, err
	}
	var out struct {
		Format         string `json:"format"`
		Width          int    `json:"width"`
		Height         int    `json:"height"`
		Size           int    `json:"size"`
		Bytes          string `json:"bytes"`
		StreamID       string `json:"streamId"`
		PipeName       string `json:"pipeName"`
		MaxFrameBytes  int64  `json:"maxFrameBytes"`
	}
	if err := json.Unmarshal(res, &out); err != nil {
		return nil, err
	}
	c := &Capture{Format: out.Format, Width: out.Width, Height: out.Height, Size: out.Size}
	if out.Bytes != "" {
		b, err := base64.StdEncoding.DecodeString(out.Bytes)
		if err != nil {
			return nil, fmt.Errorf("oct-sdk: 截图 base64 解码失败: %w", err)
		}
		c.Bytes = b
		return c, nil
	}
	if out.StreamID == "" {
		return nil, fmt.Errorf("oct-sdk: capture 响应既无 bytes 也无 streamId（内核响应形态非法）")
	}
	conn, err := dialStream(out.PipeName)
	if err != nil {
		return nil, fmt.Errorf("oct-sdk: 截图数据面连接失败 pipeName=%q: %w", out.PipeName, err)
	}
	st := &Stream{ID: out.StreamID, Kind: "capture", PipeName: out.PipeName,
		MaxFrameBytes: out.MaxFrameBytes, conn: conn}
	defer st.Close()
	for {
		chunk, err := st.Read()
		if err == io.EOF {
			break // 内核写完关流：EOF 判结束（§3.5 拓扑）
		}
		if err != nil {
			return nil, fmt.Errorf("oct-sdk: 截图数据面读取失败: %w", err)
		}
		c.Bytes = append(c.Bytes, chunk...)
	}
	if out.Size > 0 && len(c.Bytes) != out.Size {
		return nil, fmt.Errorf("oct-sdk: 截图字节校验失败（size=%d 实读=%d）", out.Size, len(c.Bytes))
	}
	return c, nil
}

// ModelEntry 是 gate.model_list 的模型条目（§9.5 视图）。
type ModelEntry struct {
	ModelID string `json:"modelId"`
	State   string `json:"state"`
}

// ModelList 模型视图（gate.model_list，§13.2 强制 Check local_model）。
func (g *GateClient) ModelList(ctx context.Context) ([]ModelEntry, error) {
	res, err := g.request(ctx, "gate.model_list", map[string]any{})
	if err != nil {
		return nil, err
	}
	var out struct {
		Models []ModelEntry `json:"models"`
	}
	if err := json.Unmarshal(res, &out); err != nil {
		return nil, err
	}
	return out.Models, nil
}
