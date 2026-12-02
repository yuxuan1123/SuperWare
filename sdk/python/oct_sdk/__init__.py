"""oct_sdk：SuperWare 官方 Python 插件 SDK（§11.2）。

约定（§11.1 MUST）：
  1. 导入即接管 stdout（win32 显式 utf-8 reconfigure，§5.2-5）
  2. 探活/关闭走读循环快路径，业务 handler 投独立线程
  3. 写操作加锁串行化（多线程输出无半帧，§5.2-9）
  4. busy 用上下文管理器（§6.5-4 禁止手工 enter/exit）
  5. 测试钩子经 RunOpts 注入（生产插件不感知，§14.2 坏帧矩阵）

用法：:

    from oct_sdk import register, run, busy, home_dir, data_dir

    @register("convert")
    def convert(params, ctx):
        with busy(max_ms=60000):
            out = ctx.call("oct.other.do_x", {"k": 1})
            ctx.emit("progress", {"p": 50})
            txt = ctx.gate.read_file("/path")
        return {"ok": True}

    def main(channel, args):
        pass  # 启动型主逻辑

    run(main)
"""

import json
import os
import sys
import threading
from dataclasses import dataclass, field
from typing import Any, Callable, Dict, Optional

# §11.1-1：导入即接管语言默认输出，显式 UTF-8（MUST NOT 依赖外部变量）。
try:
    sys.stdin.reconfigure(encoding="utf-8")
    sys.stdout.reconfigure(encoding="utf-8")
    sys.stderr.reconfigure(encoding="utf-8")
except (AttributeError, ValueError):
    pass  # 无 reconfigure（Python < 3.7）或流不可重配置时降级

__all__ = [
    "run", "register", "busy", "home_dir", "data_dir", "cache_dir",
    "Channel", "GateClient", "RunOpts", "SDKError", "Stream",
]

from .stream import Stream  # noqa: E402  # §3.5 数据面流（类型导出）

_out_lock = threading.Lock()
_seq = 0
_seq_lock = threading.Lock()
_handlers: Dict[str, Callable] = {}
_current: Optional["Channel"] = None


class SDKError(Exception):
    """插件侧错误（回 JSON-RPC error 帧；diag 为诊断码）。"""

    def __init__(self, code: int, message: str, diag: str = ""):
        super().__init__(message)
        self.code = code
        self.message = message
        self.diag = diag


@dataclass
class RunOpts:
    """run() 的可选项（测试钩子为主，生产插件通常零值，§14.2）。"""

    silent: bool = False                    # 不发握手首帧（E_HANDSHAKE_TIMEOUT）
    contaminate: str = ""                   # 握手前 stdout 写一行非 JSON
    oversize: bool = False                  # 握手前写 9MB 超长行
    wrong_token: bool = False               # 握手 token 用 48 个 '0'
    disable_ping: bool = False              # 探活不应答（busyexceed 模式）
    crash_after_handshake: bool = False     # 握手后 exit(1)
    on_ready: Optional[Callable[["Channel"], None]] = None  # 握手后回调
    on_stream: Optional[Callable[["Stream"], None]] = None  # 数据面流回调（§3.5）


def _next_id() -> int:
    global _seq
    with _seq_lock:
        _seq += 1
        return _seq


def _send(obj: Any) -> None:
    """写一行 JSON（§5.1 NDJSON；写锁串行化，§11.1-4）。"""
    line = json.dumps(obj, ensure_ascii=False) + "\n"
    with _out_lock:
        sys.stdout.write(line)
        sys.stdout.flush()


class _Runner:
    """SDK 运行时：发送/响应路由/读循环。"""

    def __init__(self, opts: RunOpts):
        self.opts = opts
        self.channel = Channel(self)
        self.pending: Dict[str, tuple] = {}
        self.pending_lock = threading.Lock()

    def respond(self, id_, result: Any) -> None:
        _send({"jsonrpc": "2.0", "id": id_, "result": result})

    def respond_err(self, id_, code: int, message: str, diag: str = "") -> None:
        env: Dict[str, Any] = {"jsonrpc": "2.0", "id": id_,
                               "error": {"code": code, "message": message}}
        if diag:
            # M4 D 段：错误帧带 data.diag（对齐 Go SDK 口径，§5.8 诊断码）。
            env["error"]["data"] = {"diag": diag}
        _send(env)

    def request(self, method: str, params: Any, timeout_s: float):
        """发请求并同步等响应（id 匹配投递）。"""
        rid = _next_id()
        ev = threading.Event()
        holder: Dict[str, Any] = {}
        with self.pending_lock:
            self.pending[str(rid)] = (ev, holder)
        _send({"jsonrpc": "2.0", "id": rid, "method": method, "params": params})
        if not ev.wait(timeout_s):
            with self.pending_lock:
                self.pending.pop(str(rid), None)
            raise TimeoutError(method)
        env = holder.get("env", {})
        if "error" in env:
            err = env["error"]
            data = err.get("data") or {}
            raise SDKError(err.get("code", -1), err.get("message", ""),
                           data.get("diag", ""))
        return env.get("result")

    def deliver(self, env: Dict[str, Any]) -> None:
        rid = str(env.get("id"))
        with self.pending_lock:
            waiter = self.pending.pop(rid, None)
        if waiter is not None:
            ev, holder = waiter
            holder["env"] = env
            ev.set()

    def read_loop(self) -> None:
        """读 stdin 循环：探活/关闭快路径直接应答（§11.1-2），
        业务方法投独立线程（§11.1-3）。"""
        for line in sys.stdin:
            try:
                env = json.loads(line)
            except Exception:
                continue
            method = env.get("method")
            if not method:
                self.deliver(env)
                continue
            if method == "ping":
                if not self.opts.disable_ping:
                    self.respond(env.get("id"), {"pong": True})
            elif method == "shutdown":
                self.respond(env.get("id"), {})
                return
            elif method == "$/stream.announce":
                # 数据面开流通知（§3.5）：自动连管道 → 应答 → on_stream。
                self._on_announce(env)
            else:
                handler = _handlers.get(method)
                if handler is None:
                    self.respond_err(env.get("id"), -32601,
                                     "method not found: " + method)
                    continue
                threading.Thread(
                    target=self._invoke, args=(handler, env), daemon=True,
                ).start()

    def _on_announce(self, env: Dict[str, Any]) -> None:
        """$/stream.announce：连管道 → 应答 → on_stream 回调（§3.5）。"""
        from .stream import Stream, _dial  # §11.1-5 重依赖延迟导入
        params = env.get("params") or {}
        try:
            conn = _dial(params.get("pipeName", ""))
        except Exception as e:
            self.respond_err(env.get("id"), -32603, "数据面连接失败: " + str(e))
            return
        self.respond(env.get("id"), {"ok": True})
        if self.opts.on_stream is not None:
            threading.Thread(
                target=self.opts.on_stream,
                args=(Stream(
                    params.get("streamId", ""),
                    params.get("pipeName", ""),
                    params.get("kind", ""),
                    params.get("maxFrameBytes", 0) or 1 << 20,
                    conn),),
                daemon=True,
            ).start()

    def _invoke(self, handler: Callable, env: Dict[str, Any]) -> None:
        try:
            result = handler(env.get("params") or {}, self.channel)
            self.respond(env.get("id"), result)
        except SDKError as e:
            self.respond_err(env.get("id"), e.code, e.message, e.diag)
        except Exception as e:  # 业务异常兜底 -32603
            self.respond_err(env.get("id"), -32603, str(e))


class Channel:
    """插件通信句柄（§11.2：call/emit/busy/gate/paths）。"""

    def __init__(self, runner: _Runner):
        self._runner = runner
        self.gate = GateClient(self)

    def call(self, target: str, params: Any = None, timeout_s: float = 30):
        """跨插件调用 registry.call（§11.2）。"""
        return self._runner.request(
            "registry.call", {"name": target, "params": params}, timeout_s)

    def emit(self, event: str, data: Any = None, timeout_s: float = 30) -> None:
        """广播自定义事件 event.emit（§5.7）。"""
        self._runner.request(
            "event.emit", {"type": event, "data": data or {}}, timeout_s)

    def busy(self, max_ms: int, timeout_s: float = 30) -> None:
        """声明忙碌（sdk.busy，§6.5；声明后不自动退出，
        退出用 busy() 上下文管理器或再次 busy(0)）。"""
        self._runner.request("sdk.busy", {"maxBusyMs": max_ms}, timeout_s)

    def home_dir(self) -> str:
        return os.environ.get("OCT_PLUGIN_HOME") or "."

    def data_dir(self) -> str:
        return os.environ.get("OCT_PLUGIN_DATA") or "."

    def cache_dir(self) -> str:
        return os.environ.get("OCT_PLUGIN_CACHE") or os.path.join(
            self.data_dir(), "cache")


class GateClient:
    """gate.* 客户端（§13.2 权限接线，内核强制 Check）。"""

    # 控制面单次承载上限（§5.2-7 8MB 行；base64 膨胀 4/3 → 原文 6MB）。
    PAGE_BYTES = 6 * 1024 * 1024

    def __init__(self, channel: Channel):
        self._ch = channel

    def read_file(self, path: str, timeout_s: float = 30) -> str:
        res = self._ch._runner.request("gate.file_read", {"path": path}, timeout_s)
        return (res or {}).get("content", "")

    def read_file_bytes(self, path: str, timeout_s: float = 60) -> bytes:
        """二进制读（encoding=base64，M4 D 段扩展）：分页循环读满全文件
        （每页 6MB 原文，base64 后 8MB 行内）。"""
        import base64
        chunks = []
        offset = 0
        while True:
            res = self._ch._runner.request(
                "gate.file_read",
                {"path": path, "offset": offset, "limit": self.PAGE_BYTES,
                 "encoding": "base64"},
                timeout_s)
            content = (res or {}).get("content") or ""
            if not content:
                break
            chunks.append(base64.b64decode(content))
            offset += len(chunks[-1])
            if len(chunks[-1]) < self.PAGE_BYTES:
                break  # 短页 = EOF（§13.2 分页语义）
        return b"".join(chunks)

    def write_file(self, path: str, content: str, timeout_s: float = 30):
        return self._ch._runner.request(
            "gate.file_write", {"path": path, "content": content}, timeout_s)

    def write_file_bytes(self, path: str, data: bytes, timeout_s: float = 120):
        """二进制写（encoding=base64，M4 D 段扩展）：分页顺序追加
        （首页 offset 0 截断，续页 offset=累计大小；内核只接受顺序追加）。"""
        import base64
        last = None
        offset = 0
        for i in range(0, len(data), self.PAGE_BYTES):
            chunk = data[i:i + self.PAGE_BYTES]
            params = {
                "path": path,
                "content": base64.b64encode(chunk).decode("ascii"),
                "encoding": "base64",
            }
            if offset > 0:
                params["offset"] = offset
            last = self._ch._runner.request("gate.file_write", params, timeout_s)
            offset += len(chunk)
        return last

    def file_exists(self, path: str, timeout_s: float = 30) -> bool:
        res = self._ch._runner.request("gate.file_exists", {"path": path}, timeout_s)
        return bool((res or {}).get("exists"))

    def exec(self, argv: list, timeout_ms: int = 15000, timeout_s: float = 60):
        """执行外部命令（gate.execute_command，§13.2 不经 shell）。
        M4 D 段对齐内核契约 {command,args,timeout_ms}：argv[0]=command，
        其余为 args；返回 {exitCode, stdout, stderr}。"""
        if not argv:
            raise SDKError(-32602, "argv 不能为空（§13.2 不经 shell）",
                           "E_INVALID_PARAMS")
        params: Dict[str, Any] = {"command": argv[0], "args": list(argv[1:])}
        if timeout_ms > 0:
            params["timeout_ms"] = timeout_ms
        return self._ch._runner.request("gate.execute_command", params, timeout_s)

    def model_ensure(self, params: dict, timeout_s: float = 60):
        return self._ch._runner.request("gate.model_ensure", params, timeout_s)

    def net_request(self, params: dict, timeout_s: float = 30):
        return self._ch._runner.request("gate.net_request", params, timeout_s)

    def spawn(self, params: dict, timeout_s: float = 30):
        return self._ch._runner.request("gate.spawn", params, timeout_s)

    def capture_screen(self, timeout_s: float = 30) -> dict:
        """截图（gate.capture_screen，§13.2 OS 采集由宿主执行，M4 F 段）。

        返回 {"format","width","height","size","bytes"}；bytes 恒为 PNG
        原始字节：小帧经 base64 解码，大帧（>256KB）自动连数据面 A 端
        逐帧读毕（内核写完关流 → 对端关闭判结束，§3.5 拓扑）。
        """
        import base64
        res = self._ch._runner.request("gate.capture_screen", {}, timeout_s) or {}
        if res.get("bytes"):
            out = dict(res)
            out["bytes"] = base64.b64decode(res["bytes"])
            return out
        sid = res.get("streamId")
        if not sid:
            raise SDKError(-32603,
                           "capture 响应既无 bytes 也无 streamId（内核响应形态非法）",
                           "E_IO")
        from .stream import Stream, _dial  # §11.1-5 重依赖延迟导入
        pipe_name = res.get("pipeName", "")
        conn = _dial(pipe_name)
        st = Stream(sid, pipe_name, "capture",
                    res.get("maxFrameBytes", 0) or 1 << 20, conn)
        chunks = []
        try:
            while True:
                try:
                    chunks.append(st.read())
                except ConnectionError:
                    break  # EOF：内核写完关流（§3.5 拓扑）
        finally:
            st.close()
        data = b"".join(chunks)
        size = res.get("size", 0)
        if size and len(data) != size:
            raise SDKError(-32603,
                           "截图字节校验失败（size=%d 实读=%d）" % (size, len(data)),
                           "E_IO")
        return {"format": res.get("format", "png"),
                "width": res.get("width", 0),
                "height": res.get("height", 0),
                "size": size or len(data),
                "bytes": data}

    def model_acquire(self, model_id: str, timeout_s: float = 60):
        """获取模型（gate.model_acquire，§9.5 用后即还）。"""
        return self._ch._runner.request(
            "gate.model_acquire", {"modelId": model_id}, timeout_s)

    def model_release(self, model_id: str, timeout_s: float = 30):
        """释放模型引用（gate.model_release，§9.5）。"""
        return self._ch._runner.request(
            "gate.model_release", {"modelId": model_id}, timeout_s)

    def model_list(self, timeout_s: float = 30) -> list:
        """模型视图（gate.model_list，§9.5）。"""
        res = self._ch._runner.request("gate.model_list", {}, timeout_s) or {}
        return res.get("models", [])


class _BusyContext:
    """busy 上下文管理器（§6.5-4：配对进出，禁止手工 enter/exit）。"""

    def __init__(self, channel: Channel, max_ms: int):
        self._ch = channel
        self._max = max_ms

    def __enter__(self):
        self._ch.busy(self._max)
        return self

    def __exit__(self, *exc):
        self._ch.busy(0)
        return False


def busy(max_ms: int) -> _BusyContext:
    """模块级 busy 上下文管理器（§11.2）：进入声明、退出清零。"""
    if _current is None:
        raise RuntimeError("busy() 必须在 run() 之后使用")
    return _BusyContext(_current, max_ms)


def register(method: str) -> Callable:
    """注册业务方法（经 <functions[].method> 路由，§5.6.2）。"""
    def deco(fn: Callable) -> Callable:
        _handlers[method] = fn
        return fn
    return deco


def run(main: Optional[Callable[["Channel", Any], None]] = None,
        args: Any = None, opts: Optional[RunOpts] = None) -> None:
    """启动 SDK 主循环（§11.2）：接管 stdout、握手、读循环、
    探活快路径、业务 handler 投线程。阻塞至关闭请求。"""
    global _current
    opts = opts or RunOpts()

    # 测试钩子（§14.2）：坏帧注入必须在握手之前。
    if opts.contaminate:
        sys.stdout.write(opts.contaminate + "\n")
        sys.stdout.flush()
    if opts.oversize:
        sys.stdout.buffer.write(b"x" * (9 * 1024 * 1024) + b"\n")
        sys.stdout.buffer.flush()

    r = _Runner(opts)
    _current = r.channel
    if not opts.silent:
        token = "0" * 48 if opts.wrong_token else os.environ.get(
            "OCT_CHANNEL_TOKEN", "")
        _send({
            "jsonrpc": "2.0",
            "method": "$/handshake",
            "params": {
                "protocolVersion": 2,
                "token": token,
                "capabilities": ["dataChannel", "busyV2"],
            },
        })
    if opts.crash_after_handshake:
        sys.exit(1)
    if opts.on_ready is not None:
        opts.on_ready(r.channel)
    if main is not None:
        main(r.channel, args)
    r.read_loop()


# ---- 路径访问器（§5.5 注入清单；模块级函数形态，§11.2）----

def home_dir() -> str:
    """只读插件目录 OCT_PLUGIN_HOME（§5.5）。"""
    return os.environ.get("OCT_PLUGIN_HOME") or "."


def data_dir() -> str:
    """可写数据目录 OCT_PLUGIN_DATA（§5.5）。"""
    return os.environ.get("OCT_PLUGIN_DATA") or "."


def cache_dir() -> str:
    """缓存目录 OCT_PLUGIN_CACHE；未注入回退 data/cache（§5.5）。"""
    return os.environ.get("OCT_PLUGIN_CACHE") or os.path.join(data_dir(), "cache")
