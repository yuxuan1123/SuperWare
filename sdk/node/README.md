# SuperWare Node SDK（§11.3）

Node 形态插件官方 SDK，目录 `oct-sdk`（随插件装配，相对路径 require）。
模块加载即接管 stdout（console 全量改道 stderr），协议面全部细节由 SDK 承担。

## 快速上手

```js
const oct = require("./oct-sdk");

oct.register("echo", (params) => ({ text: (params || {}).text }));

oct.run({}, () => {});
```

## API

| 能力 | 签名 | 说明 |
| --- | --- | --- |
| 入口 | `run(runOpts, main)` | 接管 stdout、握手、读循环、探活快路径 |
| 注册 | `register(method, fn)` | 宿主经 plugin.call 调用（async fn 支持） |
| 调用 | `channel.call(target, params)` | registry.call 跨插件调用（Promise） |
| 事件 | `channel.emit(event, data)` | event.emit 广播 |
| 忙碌 | `busy(maxMs, fn)` async 自动配对 | 进声明/最终清零（§6.5-4） |
| 路径 | `channel.homeDir/dataDir/cacheDir` | OCT_* 环境变量路径访问器 |
| 权限 | `channel.gate.readFile/writeFile/fileExists/exec/netRequest/modelEnsure/spawn` | 走内核 gate 校验（§13.2） |

## 约定（§11.1 MUST）

- **console 七方法全量改道 stderr**：log/info/debug/warn/error/dir/table/trace
  （只改 log 会漏 info/debug，§11.3/§17-3）
- 发送队列 + stdout.write 回调串行化（无半帧）
- 探活/关闭走读循环快路径；业务 handler 用 Promise 异步投递
- 请求带超时定时器，响应按 id 匹配

## 测试钩子（§14.2，生产插件不感知）

`runOpts = {silent, contaminate, oversize, wrongToken, disablePing, crashAfterHandshake, onReady}`。

三端 API 对齐（run/register/call/emit/busy/gate/paths），差异仅限语言习惯层（§11.4）。
