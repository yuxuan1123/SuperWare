#! python3
"""_xlsx_to_json.py —— 把飞书导出的 xlsx 转换成前端能直接用的 JSON payload。

用法: python _xlsx_to_json.py <src.xlsx> <out.json>

只处理两个 sheet: "2楼座位表(新(副本))" 和 "6楼座位图"。
每个 cell 保留: value / fill / fontColor / fontBold / fontSize / valign / halign / wrap。
每个 merge 保留: range + rowMin/Max + colMin/Max (0-based col)。
"""
import json, sys, os
from openpyxl import load_workbook

TARGET_SHEETS = {"2楼座位表（新（副本）": "2楼", "6楼座位图": "6楼"}

def rgb_of(cell):
    if cell.fill is None or cell.fill.start_color is None:
        return None
    rgb = cell.fill.start_color.rgb
    if not rgb or rgb in ("00000000", "FFFFFFFF", "none"):
        return None
    if len(rgb) == 8:  # ARGB
        return "#" + rgb[2:]
    return "#" + rgb

def font_rgb_of(cell):
    if cell.font is None or cell.font.color is None:
        return None
    rgb = cell.font.color.rgb
    if not rgb or rgb in ("00000000", "none"):
        return None
    if len(rgb) == 8:
        return "#" + rgb[2:]
    return "#" + rgb

def col_letter(col0):
    s = ""
    n = col0 + 1
    while n > 0:
        s = chr(65 + (n - 1) % 26) + s
        n = (n - 1) // 26
    return s

def dump_sheet(ws):
    # 合并范围
    merges = []
    merge_covered = set()  # (row, col0) → 是否被某个 merge 覆盖(左上格也算)
    for m in ws.merged_cells.ranges:
        rMin, rMax, cMin, cMax = m.min_row, m.max_row, m.min_col, m.max_col
        merges.append({
            "range": str(m),
            "rowMin": rMin, "rowMax": rMax,
            "colMin": cMin - 1, "colMax": cMax - 1,
        })
        for r in range(rMin, rMax + 1):
            for c in range(cMin - 1, cMax):
                merge_covered.add((r, c))

    max_row = ws.max_row or 1
    max_col = ws.max_column or 1
    # merge 范围兜底
    if merges:
        max_row = max(max_row, max(m["rowMax"] for m in merges))
        max_col = max(max_col, max(m["colMax"] + 1 for m in merges))

    cells = []
    for r in range(1, max_row + 1):
        for c in range(1, max_col + 1):
            col0 = c - 1
            key = (r, col0)
            # 被合并覆盖且非 top-left → 跳过
            if key in merge_covered:
                is_topleft = any(m["rowMin"] == r and m["colMin"] == col0 for m in merges)
                if not is_topleft:
                    continue

            cell = ws.cell(row=r, column=c)
            v = cell.value
            if v is None:
                continue
            if isinstance(v, str) and not v.strip():
                continue

            cells.append({
                "row": r,
                "col": col0,  # 0-based
                "colLetter": col_letter(col0),
                "value": str(v),
                "fill": rgb_of(cell),
                "fontColor": font_rgb_of(cell),
                "fontBold": bool(cell.font.bold) if cell.font else False,
                "fontSize": cell.font.size if cell.font else None,
                "valign": cell.alignment.vertical if cell.alignment else None,
                "halign": cell.alignment.horizontal if cell.alignment else None,
                "wrap": bool(cell.alignment.wrap_text) if cell.alignment else False,
                "a1": f"{col_letter(col0)}{r}",
            })

    # 列宽
    col_widths = []
    for letter, dim in ws.column_dimensions.items():
        w = dim.width
        if w is None or w <= 0:
            continue
        col0 = 0
        for ch in letter.upper():
            col0 = col0 * 26 + (ord(ch) - 64)
        col0 -= 1
        col_widths.append({"col": col0, "colLetter": letter, "width": w})

    # 行高
    row_heights = []
    for r, dim in ws.row_dimensions.items():
        h = dim.height
        if h is None or h <= 0:
            continue
        row_heights.append({"row": r, "height": h})

    return {
        "rowCount": max_row,
        "colCount": max_col,
        "cells": cells,
        "merges": merges,
        "colWidths": col_widths,
        "rowHeights": row_heights,
    }

def main():
    if len(sys.argv) < 3:
        print("usage: python _xlsx_to_json.py <src.xlsx> <out.json>", file=sys.stderr)
        sys.exit(2)
    src, out = sys.argv[1], sys.argv[2]
    wb = load_workbook(src)
    result = {}
    for sheet_name, key in TARGET_SHEETS.items():
        if sheet_name not in wb.sheetnames:
            print(f"[xlsx_to_json] skip missing sheet: {sheet_name}", file=sys.stderr)
            continue
        result[key] = dump_sheet(wb[sheet_name])
        print(f"[xlsx_to_json] {sheet_name} -> {len(result[key]['cells'])} cells, {len(result[key]['merges'])} merges, {result[key]['rowCount']}x{result[key]['colCount']}", file=sys.stderr)

    # 按 key 排序:2楼 先于 6楼
    ordered = {k: result[k] for k in sorted(result.keys())}
    os.makedirs(os.path.dirname(out) or ".", exist_ok=True)
    with open(out, "w", encoding="utf-8") as f:
        json.dump(ordered, f, ensure_ascii=False, indent=2)
    print(f"[xlsx_to_json] -> {out}  ({os.path.getsize(out)/1024:.1f} KB)", file=sys.stderr)

if __name__ == "__main__":
    main()
