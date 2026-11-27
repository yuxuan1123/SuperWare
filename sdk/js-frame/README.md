# SuperWare iframe 桥 SDK（§11.5，js-oct-frame）

插件 UI 页**不得**直连内核 WS（§12.3）：所有内核请求经宿主中转，
宿主按「会话子 token + 来源 + manifest 声明」过滤方法白名单并审计。
M1 只落 SDK 侧协议与 `rpc/on` 客户端实现 + 白名单过滤函数 + 审计回调；
宿主侧接入（hello 注入、中转、审计落盘）属 M2（§12.3）。

## 快速上手

```js
const oct = await octFrame.connect();            // 等待宿主 hello（含会话子 token）
const r = await oct.rpc("plugin.call", {
  pluginId: "oct.md-editor", method: "open", params: {}
});
oct.on("event", (e) => console.log(e));
```

## API

| 能力 | 签名 | 说明 |
| --- | --- | --- |
| 连接 | `octFrame.connect({host, origin, helloTimeoutMs})` | 发 hello 帧等宿主回执（token/scope），超时 reject |
| 调用 | `client.rpc(method, params)` | postMessage 请求，按 id 匹配响应（15s 超时） |
| 事件 | `client.on(name, fn)` / `off(name, fn)` | 订阅/取消内核事件广播 |
| 白名单 | `client.setWhitelist(rules)` / `octFrame.compileWhitelist(rules)` | 精确 `plugin.call` + 前缀通配 `plugin.*` |
| 审计 | `octFrame.setAudit(fn)` | rpc 前回调 `{ts, token, method, params}`（宿主落盘） |
| 清理 | `client.close()` | 解除宿主 message 监听 |

## 桥内消息（宿主负责与内核协议换算）

```
请求  {t:"rpc", id, method, params}
响应  {t:"rpc-res", id, result | error}
事件  {t:"evt", name, data}
握手  {t:"hello", token, scope}
```

单测：`node oct-frame.test.js`（白名单过滤 + 审计回调 + 往返/超时/错误透传，7 项）。
