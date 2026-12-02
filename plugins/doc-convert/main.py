# -*- coding: utf-8 -*-
"""doc-convert：文档转换 tool 插件（§16，M4 D 段重写）。

1.0 旧实现只读参考（D:\\Project\\ElectronProject\\OctPlugins\\plugins\\doc-convert），
本实现按新协议重写：统一 convert 契约（M4 C 段三插件口径）+ oct_sdk
新面（register/run/SDKError）+ gate 文件通道（§13.2 强制接线）。

约定：
  - §11.2 stdout 为协议专用流（oct_sdk import 时接管 fd1），日志走 stderr；
  - §15.5 重量级第三方依赖（pdf2docx / PyMuPDF）延迟到调用期 import，
    避免 import 阻塞导致 5s 握手超时；
  - 外部程序（pandoc/soffice）经 gate.execute_command 由内核代生（§13.2
    不经 shell、纳入 Job 树）；soffice 每次调用独立 user profile（§16 并发隔离）；
  - 文件进出经 gate.file_read/file_write（base64 分页，二进制无损过控制面）；
  - 插件自管临时区在 OCT_PLUGIN_DATA/tmp（禁写系统 TEMP，C 盘偏好）。
"""

import json
import os
import sys

from oct_sdk import register, run, RunOpts, SDKError, busy

_DATA_DIR = os.environ.get("OCT_PLUGIN_DATA") or "."
_CONFIG_NAME = "docx-defaults.json"


def _config_path():
    return os.path.join(_DATA_DIR, _CONFIG_NAME)


def _load_config():
    """docx 后处理配置（作者默认 + 用户覆盖），存于插件数据目录 OCT_PLUGIN_DATA。"""
    try:
        with open(_config_path(), "r", encoding="utf-8") as f:
            cfg = json.load(f)
        return cfg if isinstance(cfg, dict) else {}
    except (OSError, ValueError):
        return {}


def _params_err(msg):
    return SDKError(-32602, msg, "E_INVALID_PARAMS")


@register("convert")
def _convert(params, channel):
    """转换入口（统一契约，M4 C 段口径）：
    {"input":{"path":P}, "from":F, "to":T, "output":{"path":O}?}
    → {"from":F,"to":T,"output":{"path":O,"bytes":N}}
    文档产物为二进制文件，input 只接受 path（text/data 不适用 → -32602）。"""
    if not isinstance(params, dict):
        raise _params_err("convert: params must be an object")
    from convert import run_convert  # §15.5：重依赖调用期 import

    # §6.5：转换属长任务（soffice 冷启动可达数十秒），声明 busy 豁免
    # 强探活（与 rapidocr 同款）；退出 busy 由上下文管理器保证。
    with busy(600000):
        res = run_convert(params, _load_config(), channel)
    return res


@register("status")
def _status(_params, _channel):
    """工具链自检：pandoc/soffice 定位结果 + 运行时版本（§16）。"""
    from convert import probe

    return probe()


@register("getConfig")
def _get_config(_params, _channel):
    return _load_config()


@register("setConfig")
def _set_config(params, _channel):
    cfg = params if isinstance(params, dict) else {}
    os.makedirs(_DATA_DIR, exist_ok=True)
    tmp = _config_path() + ".tmp"
    with open(tmp, "w", encoding="utf-8") as f:
        json.dump(cfg, f, ensure_ascii=False, indent=2)
    os.replace(tmp, _config_path())
    return _load_config()


def main(_channel, _args):
    # 握手帧由 oct_sdk.run 发出；只记一条就绪日志（走 stderr）。
    sys.stderr.write("[doc-convert] ready\n")


if __name__ == "__main__":
    run(main, opts=RunOpts())
