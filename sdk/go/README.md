# SuperWare Go SDK（§11.4）

Go 形态插件官方 SDK，包路径 `superware/sdk/go`。接管协议面全部细节：
插件业务侧只注册 handler、调用 Channel/Gate。

## 快速上手

```go
import sdk "superware/sdk/go"

func main() {
    sdk.Main(map[string]sdk.Handler{
        "echo": func(params json.RawMessage, ch *sdk.Channel) (any, error) {
            return map[string]any{"ok": true}, nil
        },
    }, sdk.MainOpts{})
}
```

## API

| 能力 | 签名 | 说明 |
| --- | --- | --- |
| 入口 | `Main(handlers, opts)` | 接管 stdout、握手、读循环、探活快路径（§11.1） |
| 入口 | `Run(ctx, pluginDir, main)` | 启动型插件（无方法注册，业务主循环） |
| 注册 | `Handler`（Main 参数） | 宿主经 plugin.call 调用 |
| 调用 | `ch.Call(ctx, target, params)` | registry.call 跨插件调用 |
| 事件 | `ch.Emit(event, data)` | event.emit 广播 |
| 忙碌 | `ch.Busy(ctx, max) (release, error)` | 声明忙碌，release 释放（§6.5） |
| 路径 | `ch.HomeDir()/DataDir()/CacheDir()` | OCT_* 环境变量路径访问器 |
| 权限 | `ch.Gate().ReadFile/WriteFile/FileExists/Exec/NetRequest/ModelEnsure/Spawn` | 走内核 gate 校验（§13.2） |

## 约定（§11.1 MUST）

- 首行 `log.SetOutput(os.Stderr)`：stdout 专属协议流
- 探活/关闭走读循环快路径；业务 handler 投独立 goroutine
- 写操作 outMu 锁串行化（并发无半帧）
- busy 禁止手工 enter/exit：`release, err := ch.Busy(...)` 后 `defer release()`

## 测试钩子（§14.2，生产插件不感知）

`MainOpts{Silent, Contaminate, Oversize, WrongToken, DisablePing, CrashAfterHandshake, OnReady}`
对应坏帧矩阵七模式注入。

三端 API 对齐（run/register/call/emit/busy/gate/paths），差异仅限语言习惯层（§11.4）。
