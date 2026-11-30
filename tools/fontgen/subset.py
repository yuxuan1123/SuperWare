# -*- coding: utf-8 -*-
"""霞鹜文楷子集化（G4 资源工具，一次性重建用，不随 just gen 跑）。

口径（PLAN-M2 §G4，用户确认）：
  latin basic（U+0020-007E）+ GB2312 一级汉字区（B0A1-D7F9，3755 常用字，
  覆盖现代汉语常用字 3500）+ 中文常用标点/全角标点。
输出 resources/fonts/LXGWWenKai-subset.woff2，目标 ≤ 2MB。

依赖（用户规则：一律 D:\\language，禁 C 盘）：
  D:\\language\\venvs\\fonttools（uv venv，fonttools+brotli）
  D:\\language\\fonts\\LXGWWenKai-Regular.ttf（v1.530，
  github/lxgw/LxgwWenKai releases，备选 ghfast.top / mirror.ghproxy.com 前缀）
用法：
  & D:\\language\\venvs\\fonttools\\Scripts\\python.exe tools\\fontgen\\subset.py
"""
import io
import pathlib
import subprocess
import sys

REPO = pathlib.Path(__file__).resolve().parents[2]
SRC = pathlib.Path(r"D:\language\fonts\LXGWWenKai-Regular.ttf")
OUT = REPO / "resources" / "fonts" / "LXGWWenKai-subset.woff2"
PYTHON = pathlib.Path(r"D:\language\venvs\fonttools\Scripts\python.exe")


def gb2312_level1() -> str:
    """GB2312 一级汉字区 B0A1–D7F9（3755 常用字）。"""
    chars = []
    for b1 in range(0xB0, 0xD8):
        for b2 in range(0xA1, 0xFF):
            try:
                chars.append(bytes([b1, b2]).decode("gb2312"))
            except UnicodeDecodeError:
                pass  # 区末空位
    return "".join(chars)


PUNCT = (
    "，。、；：？！""''（）【】《》〈〉·—…～￥"
    "—―…‰′″℃℉№"
)

def charset() -> str:
    ascii_printable = "".join(chr(c) for c in range(0x20, 0x7F))  # U+0020-007E
    fullwidth = "".join(chr(c) for c in range(0xFF01, 0xFF5F))  # 全角 ASCII 标点
    cjk_punct = "".join(chr(c) for c in range(0x3000, 0x3040))
    extra = "\u00a0\u00b7\u2014\u2018\u2019\u201c\u201d\u2026"
    return ascii_printable + fullwidth + cjk_punct + extra + PUNCT + gb2312_level1()


def main() -> int:
    if not SRC.exists():
        print(f"缺源字体：{SRC}", file=sys.stderr)
        return 2
    text = charset()
    with io.open(REPO / "tools" / "fontgen" / "chars.txt", "w", encoding="utf-8") as f:
        f.write(text)
    OUT.parent.mkdir(parents=True, exist_ok=True)
    cmd = [
        str(PYTHON), "-m", "fontTools.subset",
        str(SRC),
        "--text-file=" + str(REPO / "tools" / "fontgen" / "chars.txt"),
        "--output-file=" + str(OUT),
        "--flavor=woff2",
        "--no-hinting",
        "--layout-features=*",
    ]
    r = subprocess.run(cmd, cwd=str(REPO))
    if r.returncode != 0:
        return r.returncode
    size = OUT.stat().st_size
    print(f"chars={len(set(text))}  out={size / 1024 / 1024:.2f}MB")
    if size > 2 * 1024 * 1024:
        print("超 2MB 预算，需收窄字符集", file=sys.stderr)
        return 3
    return 0


if __name__ == "__main__":
    sys.exit(main())
