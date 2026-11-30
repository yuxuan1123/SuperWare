# fontgen：霞鹜文楷子集化（G4 资源工具）

一次性重建用，**不随 `just gen` 跑**（依赖外部 python 环境）。

## 依赖（用户规则：一律 D:\language，禁 C 盘）

- `D:\language\venvs\fonttools`（`uv venv --python 3.12` + `uv pip install "fonttools[woff]" brotli`）
- `D:\language\fonts\LXGWWenKai-Regular.ttf`（v1.530，来源 github lxgw/LxgwWenKai releases；
  备选代理前缀 ghfast.top / mirror.ghproxy.com）

## 用法

```
& D:\language\venvs\fonttools\Scripts\python.exe tools\fontgen\subset.py
```

## 口径（PLAN-M2 §G4，用户确认）

latin basic（U+0020-007E）+ GB2312 一级汉字区（B0A1-D7F9，3755 常用字，覆盖现代汉语
常用字 3500）+ 中文常用标点/全角标点 → `resources/fonts/LXGWWenKai-subset.woff2`，
目标 ≤ 2MB（实测 ~0.85MB）。

## 接线

- 插件页：tokengen 生成的 `resources/theme/plugin.css` 内 @font-face 用
  `url('/res/fonts/LXGWWenKai-subset.woff2')`（§12.12：插件页经 /res/*）。
- 宿主：`ui/src/design/theme.css` 内 @font-face 用 `url('@res/fonts/...')`
  （§12.1：宿主经 electron-vite 别名，勿写 /res/ 相对路径）。
- 字体栈：`schema/ui-tokens.json` primitive.fontSerif 首位 'LXGW WenKai'，
  回落楷体/宋体（缺失不阻塞）。
