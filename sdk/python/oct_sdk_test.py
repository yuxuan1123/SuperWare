# oct_sdk（Python 端）单测（§11.2 / M1 H 段判据）：
#   - 导入即接管 stdout（win32 utf-8 reconfigure，§5.2-5）
#   - busy(max_ms) 上下文管理器自动配对（§6.5-4）
#   - register 装饰器注册方法
#   - gate 七方法存在（§13.2）
# 运行：python oct_sdk_test.py（仅标准库）。
import io
import json
import sys
import unittest

import oct_sdk


class TestOctSdk(unittest.TestCase):
    def test_stdout_reconfigured(self):
        # §5.2-5：导入即显式 utf-8（不依赖 PYTHONUTF8）。
        self.assertEqual(sys.stdout.encoding.lower(), "utf-8")
        self.assertEqual(sys.stderr.encoding.lower(), "utf-8")

    def test_busy_context_manager(self):
        # §6.5-4：上下文管理器进声明/退清零自动配对（禁止手工配对）。
        calls = []
        ch = oct_sdk.Channel(oct_sdk._Runner(oct_sdk.RunOpts()))
        ch.busy = lambda max_ms, timeout_s=30: calls.append(max_ms) or None
        ctx = oct_sdk._BusyContext(ch, 1500)
        self.assertTrue(hasattr(ctx, "__enter__"))
        self.assertTrue(hasattr(ctx, "__exit__"))
        with ctx:
            self.assertEqual(calls, [1500])
        self.assertEqual(calls, [1500, 0], "退出应清零")
        # busy() 必须在 run() 之后使用（§11.2）。
        oct_sdk._current = None
        with self.assertRaises(RuntimeError):
            oct_sdk.busy(100)

    def test_register_decorator(self):
        called = []

        @oct_sdk.register("oct.test.method")
        def handler(params, ctx):
            called.append(params)
            return {"ok": True}

        self.assertTrue(callable(handler))
        self.assertIn("oct.test.method", oct_sdk._handlers)
        oct_sdk._handlers["oct.test.method"]({"k": 1}, None)
        self.assertEqual(called, [{"k": 1}])

    def test_gate_methods_exist(self):
        ch = oct_sdk.Channel(oct_sdk._Runner(oct_sdk.RunOpts()))
        gate = ch.gate
        for m in (
            "read_file", "write_file", "file_exists",
            "exec", "model_ensure", "net_request", "spawn",
        ):
            self.assertTrue(callable(getattr(gate, m)), f"gate.{m} 应存在")

    def test_channel_methods_exist(self):
        ch = oct_sdk.Channel(oct_sdk._Runner(oct_sdk.RunOpts()))
        for m in ("call", "emit", "busy", "home_dir", "data_dir", "cache_dir"):
            self.assertTrue(callable(getattr(ch, m)), f"channel.{m} 应存在")

    def test_runopts_hooks(self):
        # §14.2 测试钩子字段存在（生产插件不感知）。
        opts = oct_sdk.RunOpts(
            silent=True, contaminate="x", oversize=True,
            wrong_token=True, disable_ping=True,
            crash_after_handshake=True, on_ready=lambda ch: None,
            on_stream=lambda st: None,
        )
        self.assertTrue(opts.silent)
        self.assertTrue(opts.oversize)

    def test_stream_module(self):
        # §3.5/E 段：stream 模块最小面（帧编解码经 socketpair 回环验证——
        # 平台无关路径；Windows NamedPipe 连接由 harness 端到端覆盖）。
        import socket
        import threading
        from oct_sdk.stream import Stream

        a, b = socket.socketpair()

        def echo():
            st = Stream("s1", "", "blob", 1 << 20, a)
            data = st.read()
            st.write(data)
            st.close()

        t = threading.Thread(target=echo)
        t.start()
        st = Stream("s2", "", "blob", 1 << 20, b)
        payload = b"x" * 300 * 1024  # >256KB 回环
        st.write(payload)
        self.assertEqual(st.read(), payload)
        # 超限本地预检。
        st2 = Stream("s3", "", "blob", 100, b)
        with self.assertRaises(ValueError):
            st2.write(b"y" * 101)
        st.close()
        t.join(timeout=5)


if __name__ == "__main__":
    unittest.main(verbosity=1)
