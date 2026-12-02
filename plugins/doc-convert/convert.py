# -*- coding: utf-8 -*-
"""doc-convert 转换实现（§16，M4 D 段重写）。

分派规则（与 manifest.conversions 声明一致）：
  - md → docx/html/pptx/txt、docx → md/html/txt、html → md/docx/txt、
    txt → md/docx/html/pptx：pandoc；
  - doc/docx/html/pptx/txt → pdf：soffice（每次调用独立 user profile）；
  - pdf → docx：pdf2docx；pdf → doc：pdf2docx → soffice 两步
    （soffice 直连会把 PDF 当 Draw，导不出 Writer .doc）；
  - pdf → png/jpg：PyMuPDF 按页渲染；
  - 目标为 docx 且配置后处理项时，执行 §15.3 OOXML 后处理。

通道（新架构强制接线，§13.2）：
  - 输入/输出文件经 gate.file_read/gate.file_write（base64 分页，M4 D 段
    Python SDK read_file_bytes/write_file_bytes 内置分页）；
  - pandoc/soffice 经 gate.execute_command 内核代生（不经 shell）；
  - 临时工作区在 OCT_PLUGIN_DATA/tmp（插件自管区，工具链在此读写）。

外部可执行定位：env（OCT_PANDOC_PATH / OCT_SOFFICE_PATH）→ PATH → 常见安装路径。
"""

import os
import random
import shutil
import string
import sys

from oct_sdk import SDKError, busy

# 单次外部程序/库调用的超时（秒）。pandoc 通常秒级，soffice 冷启动较慢。
PANDOC_TIMEOUT_MS = 120000
SOFFICE_TIMEOUT_MS = 300000
PDF2DOCX_TIMEOUT = 600

_ALIAS = {"jpeg": "jpg", "ppt": "pptx", "htm": "html", "yml": "yaml"}

_TMP_ROOT = os.path.join(os.environ.get("OCT_PLUGIN_DATA") or ".", "tmp")


def _io_err(msg):
    return SDKError(-32010, msg, "E_IO")


def _params_err(msg):
    return SDKError(-32602, msg, "E_INVALID_PARAMS")


def _unavailable(msg):
    return SDKError(-32016, msg, "E_TOOL_UNAVAILABLE")


def norm(f):
    """归一化格式标识：去点、小写、trim，并应用别名（.JPG/jpeg/ppt → jpg/pptx）。"""
    s = str(f or "").strip().lstrip(".").lower()
    return _ALIAS.get(s, s)


# ── 临时工作区（插件自管；禁系统 TEMP 以守「依赖/临时禁写 C 盘」偏好）──

def _tmp_path(ext):
    os.makedirs(_TMP_ROOT, exist_ok=True)
    rnd = "".join(random.choices(string.ascii_lowercase + string.digits, k=8))
    return os.path.join(_TMP_ROOT, "doc-%s.%s" % (rnd, ext))


def _stage_input(channel, inp_path):
    """输入文件经 gate 读入临时区（gate 审计 + 二进制无损），返回临时路径。"""
    try:
        data = channel.gate.read_file_bytes(inp_path)
    except SDKError:
        raise
    ext = os.path.splitext(inp_path)[1].lstrip(".").lower() or "bin"
    tmp = _tmp_path(ext)
    with open(tmp, "wb") as f:
        f.write(data)
    return tmp


def _deliver_output(channel, out_path, src_path):
    """产物从临时区经 gate 写回 output.path，返回字节数。"""
    with open(src_path, "rb") as f:
        data = f.read()
    try:
        channel.gate.write_file_bytes(out_path, data)
    except SDKError:
        raise
    return len(data)


def _cleanup(*paths):
    for p in paths:
        try:
            if p and os.path.isfile(p):
                os.remove(p)
        except OSError:
            pass


# ── outtool 定位（env → PATH → 常见路径/注册表；与内核 locateCommon 对齐）──

def find_pandoc():
    for key in ("OCT_PANDOC_PATH", "PYPANDOC_PANDOC"):
        p = os.environ.get(key)
        if p and os.path.isfile(p):
            return p
    p = shutil.which("pandoc")
    if p:
        return p
    for cand in (r"C:\Program Files\Pandoc\pandoc.exe", "/usr/bin/pandoc", "/usr/local/bin/pandoc"):
        if os.path.isfile(cand):
            return cand
    return None


def find_soffice():
    for key in ("OCT_SOFFICE_PATH", "OCT_LIBREOFFICE_PATH"):
        p = os.environ.get(key)
        if p and os.path.isfile(p):
            return p
    for name in ("soffice", "soffice.exe", "soffice.com", "libreoffice"):
        p = shutil.which(name)
        if p:
            return p
    for cand in _registry_soffice_paths() + _well_known_paths():
        if cand and os.path.isfile(cand):
            return cand
    return None


def _registry_soffice_paths():
    """Windows：读 HKLM LibreOffice 登记（含 UNO 兜底）。非 Windows 返回空。"""
    if os.name != "nt":
        return []
    out = []
    try:
        import winreg
    except ImportError:
        return out
    roots = [
        r"SOFTWARE\LibreOffice\LibreOffice",
        r"SOFTWARE\WOW6432Node\LibreOffice\LibreOffice",
    ]
    for root in roots:
        try:
            base = winreg.OpenKey(winreg.HKEY_LOCAL_MACHINE, root)
        except OSError:
            continue
        try:
            for i in range(winreg.QueryInfoKey(base)[0]):
                ver = winreg.EnumKey(base, i)
                try:
                    vk = winreg.OpenKey(base, ver)
                except OSError:
                    continue
                try:
                    val = winreg.QueryValueEx(vk, "Path")[0]
                except OSError:
                    try:
                        val = winreg.QueryValueEx(vk, "InstallPath")[0]
                    except OSError:
                        val = None
                finally:
                    vk.Close()
                if val:
                    out.extend([val, os.path.join(val, "soffice.exe"),
                                os.path.join(val, "program", "soffice.exe"),
                                os.path.join(val, "program", "soffice.com")])
        finally:
            base.Close()
    try:
        k = winreg.OpenKey(winreg.HKEY_LOCAL_MACHINE, r"SOFTWARE\LibreOffice\UNO")
        val = winreg.QueryValueEx(k, "InstallPath")[0]
        k.Close()
        out.extend([val, os.path.join(val, "soffice.exe")])
    except OSError:
        pass
    return out


def _well_known_paths():
    base = [
        r"C:\Program Files\LibreOffice\program\soffice.exe",
        r"C:\Program Files (x86)\LibreOffice\program\soffice.exe",
        "/usr/bin/soffice", "/usr/local/bin/soffice", "/opt/libreoffice/program/soffice",
    ]
    if os.environ.get("LOCALAPPDATA"):
        base.append(os.path.join(os.environ["LOCALAPPDATA"],
                                 r"Programs\LibreOffice\program\soffice.exe"))
    return base


def probe():
    """工具链自检（status 方法）。"""
    return {
        "tool": "doc-convert",
        "pandoc": find_pandoc() or "",
        "soffice": find_soffice() or "",
        "python": "%d.%d.%d" % sys.version_info[:3],
    }


# ── 外部程序执行（gate.execute_command，内核代生）──

def _run_tool(channel, argv, timeout_ms):
    """经 gate 执行外部程序；SDKError（权限拒绝 -32005 等）原样透传，
    非零退出映射 E_IO（工具缺失在 find_* 定位时已报 E_TOOL_UNAVAILABLE）。"""
    res = channel.gate.exec(argv, timeout_ms=timeout_ms) or {}
    code = res.get("exitCode", 0)
    if code != 0:
        err = (res.get("stderr") or "").strip()
        raise _io_err("%s exited %d: %s" % (os.path.basename(str(argv[0])), code, err[-800:]))
    return res


# ── pandoc ────────────────────────────────────────────────────────

# pandoc reader/writer 名（pandoc 不能读 pptx，故 pptx 只作 writer）。
_PANDOC_READER = {"md": "gfm", "docx": "docx", "html": "html", "txt": "markdown"}
_PANDOC_WRITER = {"md": "gfm", "docx": "docx", "html": "html", "pptx": "pptx", "txt": "plain"}


def _pandoc(channel, frm, to, inp, out, cfg):
    exe = find_pandoc()
    if not exe:
        raise _unavailable(
            "pandoc not found（outtool；设置 OCT_PANDOC_PATH 或安装 pandoc）")
    rd, wr = _PANDOC_READER.get(frm), _PANDOC_WRITER.get(to)
    if not rd or not wr:
        raise _params_err("pandoc does not support %s → %s" % (frm, to))

    argv = [exe, "-f", rd, "-t", wr]
    if wr in ("docx", "html", "pptx"):
        argv.append("--standalone")
    if wr == "gfm":
        argv += ["--wrap=none", "--columns=1000"]  # md 输出不硬折行
    ref = str(cfg.get("reference_doc") or "").strip()
    if wr == "docx" and ref and os.path.isfile(ref):
        argv += ["--reference-doc", ref]
    argv += [inp, "-o", out]
    _run_tool(channel, argv, PANDOC_TIMEOUT_MS)
    if not os.path.isfile(out):
        raise _io_err("pandoc produced no output for %s → %s" % (frm, to))


# ── soffice（LibreOffice headless） ───────────────────────────────

_SOFFICE_FILTER = {
    "pdf": "pdf",
    "docx": "docx:MS Word 2007 XML",
    "doc": "doc:MS Word 97",
    "html": "html:HTML",
    "txt": "txt:Text",
}


def _file_url(path):
    """本地路径 → file:/// 形式（soffice 的 -env:UserInstallation 需要 URL）。"""
    p = os.path.abspath(path).replace("\\", "/")
    if not p.startswith("/"):
        p = "/" + p
    return "file://" + p


def _soffice(channel, frm, to, inp, out_dir):
    """soffice 转换到 out_dir；产物名 = 输入基名.目标扩展名。返回产物路径。
    §16：每次调用独立 user profile（-env:UserInstallation），并发不串扰。"""
    exe = find_soffice()
    if not exe:
        raise _unavailable(
            "soffice not found（outtool LibreOffice；安装后或设置 OCT_SOFFICE_PATH）")
    os.makedirs(out_dir, exist_ok=True)
    profile = _tmp_path("profile")
    try:
        argv = [
            exe, "--headless", "--norestore", "--nolockcheck", "--nodefault",
            "-env:UserInstallation=" + _file_url(profile),
            "--convert-to", _SOFFICE_FILTER.get(to, to),
            "--outdir", out_dir,
            inp,
        ]
        _run_tool(channel, argv, SOFFICE_TIMEOUT_MS)
    finally:
        shutil.rmtree(profile, ignore_errors=True)
    produced = os.path.join(out_dir,
                            os.path.splitext(os.path.basename(inp))[0] + "." + to)
    if not os.path.isfile(produced):
        raise _io_err("soffice produced no output for %s → %s" % (frm, to))
    return produced


# ── pdf → docx（pdf2docx） ────────────────────────────────────────

def _pdf_to_docx(inp, out):
    try:
        from pdf2docx import Converter
    except ImportError as e:
        raise _unavailable("pdf2docx not installed: %s" % e)
    cv = Converter(inp)
    try:
        cv.convert(out)
    finally:
        cv.close()
    if not os.path.isfile(out):
        raise _io_err("pdf2docx produced no output at %s" % out)


# ── pdf → doc（两步：pdf2docx → docx，再 soffice → doc） ─────────

def _pdf_to_doc(channel, inp, out):
    base = os.path.splitext(out)[0]
    tmp_docx = base + ".docx"
    try:
        _pdf_to_docx(inp, tmp_docx)
        produced = _soffice(channel, "docx", "doc", tmp_docx,
                            os.path.dirname(os.path.abspath(out)) or ".")
        if os.path.abspath(produced) != os.path.abspath(out):
            os.replace(produced, out)
    finally:
        _cleanup(tmp_docx)
    if not os.path.isfile(out):
        raise _io_err("pdf → doc failed at %s" % out)


# ── pdf 按页 → png/jpg（PyMuPDF） ─────────────────────────────────

PDF_RENDER_DPI = 200


def _pdf_to_images(inp, out, to):
    """按页渲染。单页：写 out；多页：out 作基名，逐页 out-NNN.<to> 落同目录。
    返回产物列表（主产物在首）。"""
    try:
        import pymupdf as fitz  # PyMuPDF ≥1.24 新名
    except ImportError:
        try:
            import fitz  # 旧版兼容名
        except ImportError as e:
            raise _unavailable("PyMuPDF not installed: %s" % e)

    zoom = PDF_RENDER_DPI / 72.0
    matrix = fitz.Matrix(zoom, zoom)
    doc = fitz.open(inp)
    try:
        n = doc.page_count
        if n <= 1:
            targets = [out]
        else:
            d = os.path.dirname(os.path.abspath(out)) or "."
            stem = os.path.splitext(os.path.basename(out))[0] or "page"
            targets = [os.path.join(d, "%s-%03d.%s" % (stem, i + 1, to))
                       for i in range(n)]
        for i in range(n):
            pix = doc.load_page(i).get_pixmap(matrix=matrix, alpha=False)
            pix.save(targets[i])
    finally:
        doc.close()
    if not os.path.isfile(targets[0]):
        raise _io_err("pdf render produced no output at %s" % targets[0])
    return targets


# ── 分派 ─────────────────────────────────────────────────────────

def _want_post(opts):
    """是否需要对 docx 执行 §15.3 后处理（配置里出现任一相关键即执行）。"""
    if not isinstance(opts, dict):
        return False
    keys = ("font_ascii", "font_eastasia", "size_pt", "line_spacing",
            "insert_section_break", "fix_header_footer_rids")
    return any(opts.get(k) not in (None, "", False) for k in keys)


def run_convert(params, cfg, channel):
    """统一 convert 契约（M4 C 段口径）：
    {"input":{"path":P},"from":F,"to":T,"output":{"path":O}?}
    → {"from":F,"to":T,"output":{"path":O,"bytes":N}}。
    doc 产物为二进制文件：input 仅 path；output 缺省 = 输入基名.目标扩展名。"""
    inp_req = params.get("input") or {}
    inp = str(inp_req.get("path") or "").strip()
    if not inp:
        raise _params_err("convert: input.path 必填（文档转换无 text/data 形态）")
    out_req = params.get("output") or {}
    out = str(out_req.get("path") or "").strip()
    frm = norm(params.get("from") or os.path.splitext(inp)[1])
    to = norm(params.get("to"))
    if not to:
        raise _params_err("convert: to 必填")
    if not out:
        out = os.path.splitext(inp)[0] + "." + to

    tmp_in = _stage_input(channel, inp)
    try:
        if frm == to:
            n = _deliver_output(channel, out, tmp_in)
            return {"from": frm, "to": to,
                    "output": {"path": out, "bytes": n}}

        # 转换产物先落临时区，再经 gate 写回（二进制分页无损）。
        tmp_out = _tmp_path(to)
        multi = []
        try:
            if to == "pdf" and frm in ("doc", "docx", "html", "pptx", "txt"):
                produced = _soffice(channel, frm, to, tmp_in,
                                    os.path.dirname(os.path.abspath(tmp_out)) or ".")
                os.replace(produced, tmp_out)
            elif frm == "pdf" and to in ("png", "jpg"):
                multi = _pdf_to_images(tmp_in, tmp_out, to)
            elif frm == "pdf" and to == "docx":
                _pdf_to_docx(tmp_in, tmp_out)
            elif frm == "pdf" and to == "doc":
                _pdf_to_doc(channel, tmp_in, tmp_out)
            else:
                _pandoc(channel, frm, to, tmp_in, tmp_out, cfg or {})

            post = params.get("postprocess")
            opts = post if isinstance(post, dict) else cfg
            if to == "docx" and _want_post(opts):
                from docx_post import apply_docx_post

                apply_docx_post(tmp_out, opts,
                                base_dir=os.path.dirname(os.path.abspath(inp)))

            # 多页渲染：全部产物逐个经 gate 写回。
            if multi:
                bytes_total = 0
                for src in multi:
                    bytes_total += _deliver_output(channel, src, src)
                resp = {"from": frm, "to": to,
                        "output": {"path": multi[0], "bytes": bytes_total}}
                if len(multi) > 1:
                    resp["outputs"] = multi  # 文档外扩展：多页产物清单
                return resp

            n = _deliver_output(channel, out, tmp_out)
            return {"from": frm, "to": to, "output": {"path": out, "bytes": n}}
        finally:
            _cleanup(tmp_out)
    finally:
        _cleanup(tmp_in)
