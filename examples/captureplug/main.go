// captureplug：M4 F 段 gate.capture_screen 用例的采集 fixture（§13.2 采集
// 通路由宿主执行）——handler "shot" 调 SDK CaptureScreen 并把截图 meta 回传
// 给 harness 断言（字节不重传——大帧场景数据面已承载）。
//
// 全部协议细节由官方 SDK 承担（§11.4）；本文件零协议帧。
package main

import (
	"context"
	"encoding/json"
	"time"

	sdk "superware/sdk/go"
)

func main() {
	sdk.Main(map[string]sdk.Handler{
		"shot": func(_ json.RawMessage, ch *sdk.Channel) (any, error) {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			shot, err := ch.Gate().CaptureScreen(ctx)
			if err != nil {
				return nil, err
			}
			return map[string]any{
				"ok":     true,
				"format": shot.Format,
				"width":  shot.Width,
				"height": shot.Height,
				"size":   shot.Size,
				"len":    len(shot.Bytes),
			}, nil
		},
	}, sdk.MainOpts{})
}
