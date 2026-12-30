// modelplug：M3 C/D 段模型治理 fixture（§9.5/§9.6）——只承载 providesModels
// 声明（宿主登记、宿主加载，插件进程本身不加载权重）+ 一个 ensure 业务方法
//（D 段 gate.model_ensure 端到端：SDK ensure → 内核 mock ensurer 就绪）。
package main

import (
	"context"
	"encoding/json"

	sdk "superware/sdk/go"
)

func main() {
	sdk.Main(map[string]sdk.Handler{
		"ensure": func(params json.RawMessage, ch *sdk.Channel) (any, error) {
			var q struct {
				ModelID string `json:"modelId"`
			}
			if len(params) > 0 {
				_ = json.Unmarshal(params, &q)
			}
			if q.ModelID == "" {
				q.ModelID = "qwen2.5:7b" // 缺省：fixture 作者 default
			}
			res, err := ch.Gate().ModelEnsure(context.Background(), map[string]any{"modelId": q.ModelID})
			if err != nil {
				return nil, err // 内核错误原样透传（code/diag 保真）
			}
			return res, nil
		},
		// acquire（M6 B2/168）：调 gate.model_acquire 并回传内核解析后的路径，
		// 供 env 白名单实时生效用例观测（不加载权重，stub/真实均同路径解析）。
		"acquire": func(params json.RawMessage, ch *sdk.Channel) (any, error) {
			var q struct {
				ModelID string `json:"modelId"`
			}
			if len(params) > 0 {
				_ = json.Unmarshal(params, &q)
			}
			path, err := ch.Gate().ModelAcquire(context.Background(), q.ModelID)
			if err != nil {
				return nil, err
			}
			return map[string]any{"modelId": q.ModelID, "path": path}, nil
		},
	}, sdk.MainOpts{})
}
