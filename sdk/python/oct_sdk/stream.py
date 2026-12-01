"""oct_sdk.stream：数据面流封装（§3.5 ADR-5，E 段最小面）。

帧格式与内核 datach 一致：4 字节小端 uint32 长度前缀 + 原始字节。
Windows 命名管道经 ctypes（kernel32 CreateFileW/ReadFile/WriteFile，
零外部依赖——pywin32 不引入，§11.1-5 重依赖延迟导入）；Unix 走
AF_UNIX socket。
"""

import socket
import struct
import sys
from typing import Optional

_HEAD = struct.Struct("<I")


class Stream:
    """插件侧数据面流（announce 到达后由 SDK 自动建连并回调 on_stream）。"""

    def __init__(self, stream_id: str, pipe_name: str, kind: str,
                 max_frame_bytes: int, conn):
        self.id = stream_id
        self.pipe_name = pipe_name
        self.kind = kind
        self.max_frame_bytes = max_frame_bytes
        self._conn = conn
        self._closed = False

    def write(self, payload: bytes) -> int:
        """写一帧（本地超限预检，§3.5 上限执行）。"""
        if self._closed:
            raise RuntimeError(f"oct-sdk: 流 {self.id} 已关闭")
        if len(payload) > self.max_frame_bytes:
            raise ValueError(
                f"oct-sdk: 帧 {len(payload)} 超 maxFrameBytes "
                f"{self.max_frame_bytes}（§3.5）")
        data = _HEAD.pack(len(payload)) + payload
        return _write_all(self._conn, data)

    def read(self) -> bytes:
        """读一帧（插件侧读宿主写来的帧）。"""
        head = _read_exact(self._conn, 4)
        n = _HEAD.unpack(head)[0]
        if n > self.max_frame_bytes:
            raise ValueError(
                f"oct-sdk: 帧 {n} 超 maxFrameBytes {self.max_frame_bytes}（§3.5）")
        return _read_exact(self._conn, n)

    def close(self) -> None:
        """关闭本地连接（内核侧收到 EOF 后关整条流）。"""
        if self._closed:
            return
        self._closed = True
        _close(self._conn)


# ---- 平台连接/IO（Windows ctypes / Unix socket）----

def _dial(pipe_name: str):
    if sys.platform == "win32":
        return _WinPipe.connect(pipe_name)
    sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    sock.connect(pipe_name)
    return sock


def _write_all(conn, data: bytes) -> int:
    if isinstance(conn, _WinPipe):
        return conn.write(data)
    conn.sendall(data)
    return len(data)


def _read_exact(conn, n: int) -> bytes:
    if isinstance(conn, _WinPipe):
        return conn.read(n)
    buf = bytearray()
    while len(buf) < n:
        chunk = conn.recv(n - len(buf))
        if not chunk:
            raise ConnectionError("oct-sdk: 数据面流对端关闭")
        buf += chunk
    return bytes(buf)


def _close(conn) -> None:
    try:
        if isinstance(conn, _WinPipe):
            conn.close()
        else:
            conn.close()
    except Exception:
        pass


class _WinPipe:
    """ctypes 命名管道客户端（kernel32 原生调用）。"""

    GENERIC_READ = 0x80000000
    GENERIC_WRITE = 0x40000000
    OPEN_EXISTING = 3
    INVALID_HANDLE = 0xFFFFFFFFFFFFFFFF

    def __init__(self, handle):
        self._h = handle

    @classmethod
    def connect(cls, name: str) -> "_WinPipe":
        import ctypes
        from ctypes import wintypes
        k32 = ctypes.WinDLL("kernel32", use_last_error=True)
        h = k32.CreateFileW(
            name, cls.GENERIC_READ | cls.GENERIC_WRITE, 0, None,
            cls.OPEN_EXISTING, 0, None)
        if h in (0xFFFFFFFFFFFFFFFF, -1):
            raise OSError(ctypes.get_last_error(), "CreateFileW 失败: " + name)
        return cls(h)

    def write(self, data: bytes) -> int:
        import ctypes
        from ctypes import wintypes
        k32 = ctypes.WinDLL("kernel32", use_last_error=True)
        written = wintypes.DWORD()
        ok = k32.WriteFile(self._h, data, len(data),
                           ctypes.byref(written), None)
        if not ok:
            raise OSError(ctypes.get_last_error(), "WriteFile 失败")
        return written.value

    def read(self, n: int) -> bytes:
        import ctypes
        from ctypes import wintypes
        k32 = ctypes.WinDLL("kernel32", use_last_error=True)
        buf = bytearray()
        while len(buf) < n:
            chunk = ctypes.create_string_buffer(n - len(buf))
            got = wintypes.DWORD()
            ok = k32.ReadFile(self._h, chunk, n - len(buf),
                              ctypes.byref(got), None)
            if not ok:
                raise OSError(ctypes.get_last_error(), "ReadFile 失败")
            if got.value == 0:
                raise ConnectionError("oct-sdk: 数据面流对端关闭")
            buf += chunk.raw[:got.value]
        return bytes(buf)

    def close(self) -> None:
        import ctypes
        ctypes.WinDLL("kernel32", use_last_error=True).CloseHandle(self._h)
