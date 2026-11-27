# SuperWare Python SDK（§11.2）

Python 形态插件官方 SDK，包 `oct_sdk`（随插件装配，本地开发由 harness
复制到插件目录）。导入即接管 stdout 并显式 utf-8 reconfigure（§5.2-5），
协议面全部细节由 SDK 承担。

## 快速上手

```python
from oct_sdk import register, run, busy, data_dir

@register("convert")
def convert(params, ctx):
    with busy(max_ms=60000):          # 上下文管理器，禁止手工 enter/exit
        txt = ctx.gate.read_file(params["path"])
        ctx.emit("progress", {"p": 50})
    return {"ok": True}

def main(channel, args):
    ...

run(main, args)
```

## API

| 能力 | 签名 | 说明 |
| --- | --- | --- |
| 入口 | `run(main, args, opts)` | 接管 stdout、握手、读循环、独立线程应答探活 |
| 注册 | `@register(method)` | 宿主经 plugin.call 调用 |
| 调用 | `channel.call(target, params, timeout_s)` | registry.call 跨插件调用 |
| 事件 | `channel.emit(event, data)` | event.emit 广播 |
| 忙碌 | `busy(max_ms)` 上下文管理器 / `channel.busy(max_ms)` | §6.5-4 |
| 路径 | `channel.home_dir()/data_dir()/cache_dir()` | OCT_* 环境变量路径访问器 |
| 权限 | `channel.gate.read_file/write_file/file_exists/exec/model_ensure/net_request/spawn` | 走内核 gate 校验（§13.2） |

## 约定（§11.1 MUST）

- 导入即 `reconfigure(encoding="utf-8")`（win32 显式，不依赖 PYTHONUTF8）
- 探活/关闭走读循环快路径；业务 handler 投独立线程
- 写操作 `_out_lock` 串行化
- 重依赖延迟到首次调用再 import

## 测试钩子（§14.2，生产插件不感知）

`RunOpts(silent/contaminate/oversize/wrong_token/disable_ping/crash_after_handshake/on_ready)`。

三端 API 对齐（run/register/call/emit/busy/gate/paths），差异仅限语言习惯层（§11.4）。
