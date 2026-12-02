// conversion：转化域编排器客户端（§16.1 app/Go）——格式转换入口、
// 参数补全、批量转换。图数据来自内核 registry.graph.*（§10.1 硬约束：
// 本插件不带图数据）；多跳编排经内核 registry.call graph:"shortest"
// （§10.1）；原地能力经 capability-gateway.invoke 路由（§10.2 能力边
// 不进 BFS）；spawn 声明 [pandoc,soffice,ffmpeg,resvg]（§16.1，编排器
// 自身不 spawn，声明为下游工具边服务）。
//
// 全部协议细节由官方 SDK 承担（§11.4）；本文件零协议帧。
package main

import (
	sdk "superware/sdk/go"
)

func main() {
	sdk.Main(map[string]sdk.Handler{
		"graph":     handleGraph,
		"reachable": handleReachable,
		"path":      handlePath,
		"convert":   handleConvert,
	}, sdk.MainOpts{})
}
