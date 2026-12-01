// modelplug：M3 C 段模型登记 fixture（§9.5）——空 handler 插件，只承载
// providesModels 声明（宿主登记、宿主加载，插件进程本身不加载权重）。
// 登记后 registry.models.list 聚合其声明；不接任何业务调用。
package main

import (
	sdk "superware/sdk/go"
)

func main() {
	sdk.Main(map[string]sdk.Handler{}, sdk.MainOpts{})
}
