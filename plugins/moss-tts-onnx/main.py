#!/usr/bin/env python3
"""moss-tts-onnx — MOSS-TTS-Nano 100M ONNX 语音合成 backend 进程（M5 段 G）。

就绪协议（与 hy-mt-server 同口径，NDJSON 行帧 stdin/stdout）：
  ready 首帧: {"v":1,"type":"ready","backend":"moss-tts-onnx","stub":true|false}
  请求帧:     {"id":N,"method":"acquire|release|tts|convert|infer|status","params":{...}}
  响应帧:     {"id":N,"ok":true,"result":{...}} | {"id":N,"ok":false,"error":{"code":...,"message":...}}
  单向通知:   {"method":"shutdown"}

MOSS-TTS-Nano 100M：18 内置音色 + 参考音频零样本克隆，48kHz 立体声输出；
**多块拼接用 padding，禁止 min_len 截断**（PLAN-M5 §8 判据）。主模型与 codec
伴随模型路径均由内核 ensurer acquire 帧交付（params.model/codecModel 可覆盖）；
stub 模式（默认）不加载权重，按分块语义生成确定性样本并落最小 48kHz 立体声
WAV。真实推理依赖 onnxruntime/sentencepiece/soundfile/numpy（懒加载），本机
CPU 无 AVX/AVX2 挂 CPU 指令全机器复验（§8 判据 6）。
"""

import json
import os
import sys

import convert

STUB = os.environ.get("OCT_ENSURER_STUB", "1") != "0"
BACKEND = "moss-tts-onnx"
CODE_NOT_READY = -32019
CODE_METHOD_NOT_FOUND = -32601
CODE_INVALID_PARAMS = -32602

loaded = {}


def _force_utf8():
    """就绪协议 = UTF-8 NDJSON：强制 stdio UTF-8（宿主未设 PYTHONUTF8 时兜底）。"""
    for stream in (sys.stdin, sys.stdout, sys.stderr):
        try:
            stream.reconfigure(encoding="utf-8", errors="replace")
        except Exception:  # noqa: BLE001 —— 非 TextIO 时跳过
            pass


def send(obj):
    sys.stdout.write(json.dumps(obj, ensure_ascii=False) + "\n")
    sys.stdout.flush()


def _err(mid, code, msg):
    send({"id": mid, "ok": False, "error": {"code": code, "message": msg}})


def handle_acquire(mid, params):
    model = str(params.get("model") or "").strip()
    if not model:
        _err(mid, CODE_INVALID_PARAMS, "acquire 缺 model")
        return
    path = str(params.get("path") or "").strip()
    if not STUB and (not path or not os.path.exists(path)):
        _err(mid, CODE_NOT_READY, "权重缺失: %s" % path)
        return
    loaded[model] = {"path": path, "quant": str(params.get("quant") or "")}
    send({"id": mid, "ok": True, "result": {"warmMs": 1 if STUB else 0, "stub": STUB}})


def main():
    _force_utf8()
    send({
        "v": 1, "type": "ready", "backend": BACKEND,
        "models": ["MOSS-TTS-Nano-100M-ONNX", "MOSS-Audio-Tokenizer-Nano-ONNX"],
        "stub": STUB,
    })
    for line in sys.stdin:
        line = line.strip()
        if not line:
            continue
        try:
            req = json.loads(line)
        except json.JSONDecodeError:
            sys.stderr.write("moss-tts-onnx: 非法 JSON 行（前 200 字节）: %s\n" % line[:200])
            continue
        mid = req.get("id")
        method = req.get("method")
        params = req.get("params") or {}
        if method == "shutdown":
            return
        if mid is None:
            sys.stderr.write("moss-tts-onnx: 无 id 请求帧（%s）忽略\n" % method)
            continue
        try:
            if method == "acquire":
                handle_acquire(mid, params)
            elif method == "release":
                loaded.pop(str(params.get("model") or ""), None)
                send({"id": mid, "ok": True, "result": {}})
            elif method == "status":
                send({"id": mid, "ok": True, "result": convert.status(loaded, STUB)})
            elif method in ("tts", "convert", "infer"):
                send({"id": mid, "ok": True, "result": convert.handle_tts(params, loaded, STUB)})
            else:
                _err(mid, CODE_METHOD_NOT_FOUND, "未知方法 %s" % method)
        except convert.BackendError as exc:
            _err(mid, exc.code, exc.message)
        except Exception as exc:  # noqa: BLE001 —— 单请求失败不拖死进程
            sys.stderr.write("moss-tts-onnx: %s 异常: %r\n" % (method, exc))
            _err(mid, CODE_NOT_READY, "%s 失败: %r" % (method, exc))


if __name__ == "__main__":
    try:
        main()
    except BrokenPipeError:
        pass
    except Exception as exc:  # noqa: BLE001 —— 顶层兜底
        sys.stderr.write("moss-tts-onnx: 致命错误: %r\n" % exc)
        sys.exit(1)
