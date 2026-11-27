"""hello-py：M0 示例插件（§14.2 sample 插件，§7.1 python 形态）。

手写最小协议客户端（SDK 属 M1 §11）：stdin/stdout NDJSON 行循环。
读 HELLO_MODE 切换行为（与 hello-go/hello-node 同构，坏帧矩阵 §14.2）。
"""

import json
import os
import sys
import time

import charset_normalizer  # codeDeps 依赖（§8.3：安装缺失即 ImportError → 用例失败）

# §5.2-5：第一行代码接管语言默认输出，显式 UTF-8（MUST NOT 依赖 PYTHONUTF8 等外部变量）
sys.stdin.reconfigure(encoding="utf-8")
sys.stdout.reconfigure(encoding="utf-8")
sys.stderr.reconfigure(encoding="utf-8")

MODE = (os.environ.get("HELLO_MODE") or "normal").strip().lower()
TOKEN = os.environ.get("OCT_CHANNEL_TOKEN", "")
DATA = os.environ.get("OCT_PLUGIN_DATA") or "."
MARKER = os.path.join(DATA, "hello-crashed.marker")


def send(obj):
    """写一行 JSON（§5.1 NDJSON；一切协议输出经此串行化，§5.2-9）。"""
    sys.stdout.write(json.dumps(obj, ensure_ascii=False) + "\n")
    sys.stdout.flush()


def respond(id_, result):
    """成功帧（§5.1：id 原样回显）。"""
    send({"jsonrpc": "2.0", "id": id_, "result": result})


def handshake(token):
    """§5.3 握手帧。"""
    send({
        "jsonrpc": "2.0",
        "method": "$/handshake",
        "params": {
            "protocolVersion": 2,
            "token": token,
            "capabilities": [],
            "pluginVersion": "0.1.0",
        },
    })


def serve(respond_ping=True):
    """读循环：应答 ping/echo，shutdown 优雅退出（§5.6.2）。"""
    for line in sys.stdin:
        try:
            env = json.loads(line)
        except Exception:
            continue
        method = env.get("method")
        if method == "ping" and respond_ping:
            respond(env.get("id"), {"pong": True})
        elif method == "echo":
            params = env.get("params") or {}
            respond(env.get("id"), {"text": params.get("text", "")})
        elif method == "shutdown":
            respond(env.get("id"), {})
            return


if MODE == "silent":
    # 不发首帧，等内核 5s 超时（§5.3）。
    time.sleep(30)
elif MODE == "contaminate":
    # §5.2-8 违规：先打一行非 JSON（内核立即终止）。
    print("LOG: hello-py banner（stdout 误用演示）")
    handshake(TOKEN)
    time.sleep(30)
elif MODE == "oversize":
    # §5.2-7：>8MB 行；内核截断丢弃 + warn，不终止。
    sys.stdout.buffer.write(b"x" * (9 * 1024 * 1024) + b"\n")
    sys.stdout.buffer.flush()
    handshake(TOKEN)
    serve()
elif MODE == "wrongtoken":
    # §5.3：token 不符 → E_HANDSHAKE_REJECTED。
    handshake("0" * 48)
    time.sleep(30)
elif MODE == "busyexceed":
    # §6.5：声明 busy 1500ms；超时后不回 ping → 强 ping 无响应被 Kill。
    handshake(TOKEN)
    send({"jsonrpc": "2.0", "id": 1, "method": "sdk.busy", "params": {"maxBusyMs": 1500}})
    serve(respond_ping=False)
elif MODE == "crash":
    # 第一次启动：握手成功后 exit(1)（§6.4 → 退避重启）；
    # 重启后（marker 存在）转 normal：二次握手成功证明 evExit→backoff 路径。
    if os.path.exists(MARKER):
        handshake(TOKEN)
        serve()
    else:
        try:
            os.makedirs(DATA, exist_ok=True)
            with open(MARKER, "w", encoding="utf-8") as f:
                f.write("crashed-once")
        except OSError:
            pass
        handshake(TOKEN)
        sys.exit(1)
else:  # normal
    handshake(TOKEN)
    serve()
