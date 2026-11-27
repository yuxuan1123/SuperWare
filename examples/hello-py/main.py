"""hello-py：SuperWare 示例插件（§14.2 sample 插件，§7.1 python 形态）。

全部协议细节由官方 SDK 承担（M1 §11.2）；本文件零协议帧
（CI 静态检查：协议帧字面量 0 命中）。读 HELLO_MODE 切换行为
（与 hello-go/hello-node 同构，坏帧矩阵 §14.2）。
"""

import os
import time

import charset_normalizer  # codeDeps 依赖（§8.3：安装缺失即 ImportError → 用例失败）

from oct_sdk import register, run, RunOpts, SDKError

MODE = (os.environ.get("HELLO_MODE") or "normal").strip().lower()
DATA = os.environ.get("OCT_PLUGIN_DATA") or "."
MARKER = os.path.join(DATA, "hello-crashed.marker")

_echo_slow = {"used": False}


@register("echo")
def echo(params, channel):
    """回显业务方法（§5.6.2 <functions[].method> 路由）。"""
    text = (params or {}).get("text", "")
    if MODE.startswith("echo-slow") and not _echo_slow["used"]:
        # 长任务模拟（§6.5-3 合规巡检靶子；仅第一次慢，供存活断言）。
        _echo_slow["used"] = True
        time.sleep(5)
    return {"text": text}


def _declare_busy(max_ms):
    """握手后声明忙碌（§6.5）：busyexceed/echo-slow-busy 模式用。"""
    def ready(ch):
        ch.busy(max_ms)
    return ready


def _gate_read(channel):
    """M1 P4 权限引擎用例：经 SDK gate 读文件（§13.2 声明-授权分离），
    结果经事件报告给宿主。"""
    path = os.path.join(DATA, "hello-data.txt")
    try:
        content = channel.gate.read_file(path)
    except SDKError as e:
        channel.emit("gate-file-read-denied", {"diag": e.diag})
        return
    channel.emit("gate-file-read-ok", {"content": content})


def main(channel, args):
    """启动型主逻辑（本例无额外逻辑）。"""
    pass


opts = RunOpts()
if MODE == "silent":
    # 不发首帧，等内核 5s 超时（§5.3）。
    opts.silent = True
elif MODE == "contaminate":
    # §5.2-8 违规：先打一行非 JSON（内核立即终止）。
    opts.contaminate = "LOG: hello-py banner（stdout 误用演示）"
elif MODE == "oversize":
    # §5.2-7：>8MB 行；内核截断丢弃 + warn，不终止。
    opts.oversize = True
elif MODE == "wrongtoken":
    # §5.3：token 不符 → E_HANDSHAKE_REJECTED。
    opts.wrong_token = True
elif MODE == "busyexceed":
    # §6.5：声明忙碌 1500ms；超时后不回探活 → 强探活无响应被 Kill。
    opts.disable_ping = True
    opts.on_ready = _declare_busy(1500)
elif MODE == "crash":
    # 第一次启动：写 marker 后握手成功即退出（§6.4 → 退避重启）；
    # 重启后（marker 存在）转 normal。
    if not os.path.exists(MARKER):
        try:
            os.makedirs(DATA, exist_ok=True)
            with open(MARKER, "w", encoding="utf-8") as f:
                f.write("crashed-once")
        except OSError:
            pass
        opts.crash_after_handshake = True
elif MODE == "gatefile":
    opts.on_ready = _gate_read
elif MODE == "echo-slow":
    # §6.5-3 合规巡检靶子：长任务不声明忙碌（echo handler 内挂 5s）。
    pass
elif MODE == "echo-slow-busy":
    # §6.5-3 对照：先声明忙碌再长任务 → 豁免。
    opts.on_ready = _declare_busy(10000)

run(main, opts=opts)
