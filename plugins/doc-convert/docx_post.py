"""docx 后处理（conversion.md §15.3）：插分节符 / 修页眉页脚 rId / 设字体字号行距。

只用标准库（zipfile + xml.etree.ElementTree）直接操作 OOXML 包：
pandoc 产出的包结构原样保留，仅改动命中的部件；w:rFonts / w:sz 等底层槽位可精确控制。
（不引入 python-docx —— 它会重排整包，反而掩盖底层槽位。）

关键 OOXML 约定（§15.3 明确点出）：
  - 字体：w:rFonts 的 ascii / hAnsi 走西文，eastAsia 槽位走中文，cs 走复杂文种；
  - 字号：w:sz / w:szCs 的单位是**半磅**（12pt → 24）；
  - 行距：w:spacing 的 w:line 以 1/240 行为单位（单倍 = 240），配 w:lineRule="auto"。
"""

import copy
import os
import re
import zipfile
import xml.etree.ElementTree as ET

from oct_sdk import SDKError

W = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
R = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
CT = "http://schemas.openxmlformats.org/package/2006/content-types"
PKG_REL = "http://schemas.openxmlformats.org/package/2006/relationships"

HDR_CT = "application/vnd.openxmlformats-officedocument.wordprocessingml.header+xml"
FTR_CT = "application/vnd.openxmlformats-officedocument.wordprocessingml.footer+xml"
HDR_REL = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/header"
FTR_REL = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/footer"

DOC = "word/document.xml"
STYLES = "word/styles.xml"
RELS = "word/_rels/document.xml.rels"
CTYPE = "[Content_Types].xml"

_EMPTY_RELS = (
    '<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
    '<Relationships xmlns="%s"/>' % PKG_REL
)
_EMPTY_CT = (
    '<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
    '<Types xmlns="%s"/>' % CT
)

# 从原始 XML 里抓 xmlns:PREFIX="URI"，沿用它注册，避免 ET 把 mc/wp/w14 等前缀改写成 ns0/ns1
# —— 否则 mc:Ignorable="w14 w15" 这类属性会指向不存在的前缀，Word 会报错。
_XMLNS_RE = re.compile(rb'xmlns:([A-Za-z_][\w.\-]*)\s*=\s*"([^"]+)"')


def _q(ns, name):
    return "{%s}%s" % (ns, name)


def _register_ns(raw):
    for m in _XMLNS_RE.finditer(raw):
        prefix = m.group(1).decode("ascii", "ignore")
        uri = m.group(2).decode("utf-8", "ignore")
        try:
            ET.register_namespace(prefix, uri)
        except ValueError:
            pass


def _parse(raw):
    if isinstance(raw, str):
        raw = raw.encode("utf-8")
    _register_ns(raw)
    return ET.fromstring(raw)


def _ser(root):
    return b'<?xml version="1.0" encoding="UTF-8" standalone="yes"?>\r\n' + ET.tostring(root, encoding="utf-8")


def _str(v):
    return str(v).strip() if v not in (None, "") else ""


def _num(v):
    try:
        return float(v)
    except (TypeError, ValueError):
        return 0.0


def _truthy(v):
    if isinstance(v, bool):
        return v
    return str(v).strip().lower() in ("1", "true", "yes", "on")


def _ensure(parent, tag):
    el = parent.find(tag)
    if el is None:
        el = ET.SubElement(parent, tag)
    return el


def _set_fonts(rfonts, ascii_font, ea_font):
    # 先摘掉主题字体槽位：显式 w:ascii / w:eastAsia 在主题槽位存在时会被忽略。
    for attr in ("asciiTheme", "hAnsiTheme", "eastAsiaTheme", "cstheme"):
        rfonts.attrib.pop(_q(W, attr), None)
    if ascii_font:
        rfonts.set(_q(W, "ascii"), ascii_font)
        rfonts.set(_q(W, "hAnsi"), ascii_font)
        rfonts.set(_q(W, "cs"), ascii_font)
    if ea_font:
        rfonts.set(_q(W, "eastAsia"), ea_font)


def _apply_styles(root, opts):
    """在 styles.xml 的 docDefaults 上写字体/字号/行距（全局默认，覆盖全部段落与文本）。"""
    ascii_font = _str(opts.get("font_ascii"))
    ea_font = _str(opts.get("font_eastasia"))
    size_pt = _num(opts.get("size_pt"))
    line = _num(opts.get("line_spacing"))
    if not (ascii_font or ea_font or size_pt or line):
        return False

    dd = _ensure(root, _q(W, "docDefaults"))
    if list(root) and list(root)[0] is not dd:
        root.remove(dd)
        root.insert(0, dd)

    rpr_default = _ensure(dd, _q(W, "rPrDefault"))
    ppr_default = _ensure(dd, _q(W, "pPrDefault"))
    # OOXML 要求 rPrDefault 在 pPrDefault 之前。
    if list(dd).index(rpr_default) > list(dd).index(ppr_default):
        dd.remove(rpr_default)
        dd.insert(list(dd).index(ppr_default), rpr_default)

    if ascii_font or ea_font or size_pt:
        rpr = _ensure(rpr_default, _q(W, "rPr"))
        if ascii_font or ea_font:
            _set_fonts(_ensure(rpr, _q(W, "rFonts")), ascii_font, ea_font)
        if size_pt:
            half = str(int(round(size_pt * 2)))  # §15.3：w:sz 是半磅
            _ensure(rpr, _q(W, "sz")).set(_q(W, "val"), half)
            _ensure(rpr, _q(W, "szCs")).set(_q(W, "val"), half)

    if line:
        ppr = _ensure(ppr_default, _q(W, "pPr"))
        sp = _ensure(ppr, _q(W, "spacing"))
        sp.set(_q(W, "line"), str(int(round(240 * line))))  # 240 = 单倍行距
        sp.set(_q(W, "lineRule"), "auto")
    return True


def _strip_theme_fonts(root, opts):
    """正文里若带主题字体槽位，显式字体不会生效，故一并摘除。"""
    if not (_str(opts.get("font_ascii")) or _str(opts.get("font_eastasia"))):
        return False
    changed = False
    for rfonts in root.iter(_q(W, "rFonts")):
        for attr in ("asciiTheme", "hAnsiTheme", "eastAsiaTheme", "cstheme"):
            if _q(W, attr) in rfonts.attrib:
                del rfonts.attrib[_q(W, attr)]
                changed = True
    return changed


def _insert_section_break(root):
    """在正文末尾（body 级 sectPr 之前）插入一个承载分节符的空段落。"""
    body = root.find(_q(W, "body"))
    if body is None:
        return False
    final = body.find(_q(W, "sectPr"))
    p = ET.Element(_q(W, "p"))
    sect = ET.SubElement(ET.SubElement(p, _q(W, "pPr")), _q(W, "sectPr"))
    if final is not None:
        for tag in ("pgSz", "pgMar", "cols", "docGrid"):  # 新节沿用原页面设置
            child = final.find(_q(W, tag))
            if child is not None:
                sect.append(copy.deepcopy(child))
        body.insert(list(body).index(final), p)
    else:
        body.append(p)
    return True


def _fix_header_footer_rids(root, parts):
    """确保 headerReference/footerReference 引用的 r:id 在 document.xml.rels 中真实存在。

    分节/模板拼接常留下悬空 rId（引用在、关系没了），Word 打开即报「内容有问题」。
    缺失时补一个最小 header/footer 部件 + 关系 + Content_Types 覆盖。
    """
    used = {}
    for tag in ("headerReference", "footerReference"):
        for ref in root.iter(_q(W, tag)):
            rid = ref.get(_q(R, "id"))
            if rid:
                used.setdefault(tag, set()).add(rid)
    if not used:
        return []

    rels_root = _parse(parts.get(RELS) or _EMPTY_RELS)
    existing = {rel.get("Id") for rel in rels_root.findall(_q(PKG_REL, "Relationship"))}
    ct_root = _parse(parts.get(CTYPE) or _EMPTY_CT)

    created = []
    for tag, rids in used.items():
        kind = "header" if tag == "headerReference" else "footer"
        for rid in sorted(rids):
            if rid in existing:
                continue
            n = 1
            while ("word/%s%d.xml" % (kind, n)) in parts:
                n += 1
            name = "%s%d" % (kind, n)
            parts["word/%s.xml" % name] = _ser(ET.Element(_q(W, kind)))

            rel = ET.SubElement(rels_root, _q(PKG_REL, "Relationship"))
            rel.set("Id", rid)
            rel.set("Type", HDR_REL if kind == "header" else FTR_REL)
            rel.set("Target", "%s.xml" % name)

            over = ET.SubElement(ct_root, _q(CT, "Override"))
            over.set("PartName", "/word/%s.xml" % name)
            over.set("ContentType", HDR_CT if kind == "header" else FTR_CT)

            existing.add(rid)
            created.append(name)

    if created:
        parts[RELS] = _ser(rels_root)
        parts[CTYPE] = _ser(ct_root)
    return created


def _write_zip(path, parts):
    tmp = path + ".tmp"
    with zipfile.ZipFile(tmp, "w", zipfile.ZIP_DEFLATED) as zf:
        if CTYPE in parts:  # [Content_Types].xml 惯例放首部
            zf.writestr(CTYPE, parts[CTYPE])
        for name, data in parts.items():
            if name != CTYPE:
                zf.writestr(name, data)
    os.replace(tmp, path)


def apply_docx_post(path, opts, base_dir=None):
    """对 docx 执行 §15.3 后处理；返回实际做了哪些动作（便于调用方/日志核对）。"""
    if not os.path.isfile(path):
        raise SDKError(-32010, "postprocess: docx not found: %s" % path, "E_IO")
    with zipfile.ZipFile(path, "r") as zf:
        parts = {n: zf.read(n) for n in zf.namelist()}
    if DOC not in parts:
        raise SDKError(-32010, "postprocess: not a docx (missing %s)" % DOC, "E_IO")

    done = []
    if STYLES in parts:
        styles = _parse(parts[STYLES])
        if _apply_styles(styles, opts):
            parts[STYLES] = _ser(styles)
            done.append("typography")

    doc = _parse(parts[DOC])
    touched = _strip_theme_fonts(doc, opts)
    if _truthy(opts.get("insert_section_break")):
        touched = _insert_section_break(doc) or touched
        done.append("section-break")
    if touched:
        done.append("theme-fonts")

    if _truthy(opts.get("fix_header_footer_rids")):
        created = _fix_header_footer_rids(doc, parts)
        if created:
            done.append("header-footer-rids:" + ",".join(created))

    parts[DOC] = _ser(doc)
    if done:
        _write_zip(path, parts)
    return done