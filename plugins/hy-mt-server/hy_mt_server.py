#!/usr/bin/env python3
"""hy_mt_server.py — Hy-MT 翻译模型 backend 进程（M4 B 段占位推理路径）。

就绪协议（NDJSON 行帧，stdin/stdout；文档外扩展，PROBLEMS 登记）：
  ready 首帧: {"v":1,"type":"ready","backend":"hy-mt-server","stub":true|false}
  请求帧:     {"id":N,"method":"acquire|release|infer|convert","params":{...}}
  响应帧:     {"id":N,"ok":true,"result":{...}} | {"id":N,"ok":false,"error":{"code":...,"message":...}}
  单向通知:   {"method":"shutdown"}

infer（M4 收口 D 方案）：内核 registry.call 隧道把 provider 方法调用转发到
本 backend（method 即 registry.call name 的后缀，capability-gateway 走
"convert"）。stub 模式返回 {"text":"TR:<原文>","stub":true}；真实模式留
TODO（M5：CPU 指令全机器复验），不加载权重。

占位推理开关（拍板）：OCT_ENSURER_STUB 默认占位（未设或非 "0"）。
  - stub 模式：acquire 立即 ok（warmMs=1），不读路径、不校验权重在位性；
  - 真实模式（OCT_ENSURER_STUB=0）：校验 path 存在性（仅文件系统检查，
    严禁本机加载 gguf 推理——本机 CPU 指令集不完整）；缺失回
    E_MODEL_NOT_READY(-32019)。
release = 请求-响应（RefCount 归零释放）；shutdown = 单向通知后退出。

本文件为标准库纯实现（json/sys/os），无第三方依赖，由内核 ensurer
经 uv 托管解释器拉起。
"""

import json
import os
import sys

STUB = os.environ.get("OCT_ENSURER_STUB", "1") != "0"
BACKEND = "hy-mt-server"
CODE_NOT_READY = -32019
CODE_METHOD_NOT_FOUND = -32601
CODE_INVALID_PARAMS = -32602

# 镜像 RefCount（内核 Entry.refCount 是唯一真相，此处仅卸载镜像）。
loaded = {}


def send(obj):
    sys.stdout.write(json.dumps(obj, ensure_ascii=False) + "\n")
    sys.stdout.flush()


def main():
    # 就绪握手首帧（spawn 后内核独立预算内必须到达）。
    # M6 B2/167：ready.models 与 manifest providesModels（hy_mt-v2）保持一致。
    send({"v": 1, "type": "ready", "backend": BACKEND, "models": ["hy_mt-v2"], "stub": STUB})
    for line in sys.stdin:
        line = line.strip()
        if not line:
            continue
        try:
            req = json.loads(line)
        except json.JSONDecodeError as exc:
            sys.stderr.write("hy-mt-server: 非法 JSON 行（前 200 字节）: %s\n" % line[:200])
            continue
        mid = req.get("id")
        method = req.get("method")
        params = req.get("params") or {}
        if method == "shutdown":
            return  # 单向通知：退出
        if mid is None:
            sys.stderr.write("hy-mt-server: 无 id 请求帧（%s）忽略\n" % method)
            continue
        if method == "acquire":
            model = params.get("model", "")
            if not model:
                send({"id": mid, "ok": False, "error": {"code": CODE_INVALID_PARAMS, "message": "acquire 缺 model"}})
                continue
            if not STUB:
                # 真实模式：仅文件系统存在性校验，不加载权重（本机 CPU 指令集
                # 不完整，真实推理挂 CPU 指令全机器复验）。
                path = params.get("path", "")
                if not path or not os.path.exists(path):
                    send({"id": mid, "ok": False,
                          "error": {"code": CODE_NOT_READY, "message": "权重缺失: %s" % path}})
                    continue
            loaded[model] = True
            send({"id": mid, "ok": True, "result": {"warmMs": 1 if STUB else 0, "stub": STUB}})
        elif method == "release":
            model = params.get("model", "")
            loaded.pop(model, None)  # RefCount 归零 → 卸载（进程常驻）
            send({"id": mid, "ok": True, "result": {}})
        elif method in ("infer", "convert"):
            # 推理调用面（M4 收口 D 方案）：内核 infer 隧道转发的 provider 方法。
            if not STUB:
                # 真实推理：本机 CPU 指令集不完整，严禁加载权重（M5 迁
                # CPU 指令全机器后实现，TODO）。
                send({"id": mid, "ok": False,
                      "error": {"code": CODE_NOT_READY,
                                "message": "真实推理未实现（M5/CPU 指令全机器）"}})
                continue
            text = params.get("text")
            if text is None:
                nested = params.get("params") or {}
                text = nested.get("text")
            if text is None:
                send({"id": mid, "ok": False,
                      "error": {"code": CODE_INVALID_PARAMS,
                                "message": "%s 缺 text" % method}})
                continue
            send({"id": mid, "ok": True, "result": {
                "text": "TR:" + str(text),
                "stub": True,
                "from": params.get("from", ""),
                "to": params.get("to", ""),
            }})
        else:
            send({"id": mid, "ok": False,
                  "error": {"code": CODE_METHOD_NOT_FOUND, "message": "未知方法 %s" % method}})


if __name__ == "__main__":
    try:
        main()
    except BrokenPipeError:
        pass  # 内核回收进程（Kill/关管道）：静默退出
    except Exception as exc:  # noqa: BLE001 —— 顶层兜底，防 backend 静默死亡
        sys.stderr.write("hy-mt-server: 致命错误: %r\n" % exc)
        sys.exit(1)
