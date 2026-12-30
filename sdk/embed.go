// Package sdk 嵌入官方 SDK 源文件（M6 C5 / PROBLEMS 227）：供 octctl init 在
// 仓库外（无 sdk/ 目录可读）生成插件脚手架；磁盘存在时仍优先读磁盘（源码直读）。
package sdk

import "embed"

// Embedded 嵌入 node/python 官方 SDK（go:embed 不允许 .. 越级，故置于 sdk 包）。
//
//go:embed all:node/oct-sdk all:python/oct_sdk
var Embedded embed.FS
