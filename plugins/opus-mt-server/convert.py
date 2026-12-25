"""opus-mt-server 推理实现（M5 段 G；1.0 convert.py 迁移）。

能力：Helsinki-NLP opus-mt（ctranslate2 int8，CPU），zh↔en 双向降级翻译。
- 双方向模型：opusMT-zh-en / opusMT-en-zh（模型路径由内核 ensurer acquire 帧交付；
  params.model 可显式覆盖目录）；
- **batch>1（禁止逐行推理）**：非空行按 batchSize（默认 8）分组成批，每批一次
  ctranslate2.Translator.translate_batch（stub 模式同样按批计数，便于语义断言）；
- 真实推理依赖 ctranslate2/sentencepiece 延迟 import；本机 CPU 无 AVX/AVX2，
  真实推理挂 CPU 指令全机器复验（PLAN-M5 §8 判据 6）。
"""

import os

MODEL_ZH_EN = "opusMT-zh-en"
MODEL_EN_ZH = "opusMT-en-zh"
DEFAULT_BATCH_SIZE = 8
DEFAULT_THREADS = 4
CODE_INVALID_PARAMS = -32602
CODE_NOT_READY = -32019


class BackendError(Exception):
    """结构化 backend 错误（main.py 转 error 帧）。"""

    def __init__(self, code, message):
        super().__init__(message)
        self.code = int(code)
        self.message = str(message)


def _contains_cjk(text):
    for ch in str(text or ""):
        if "\u4e00" <= ch <= "\u9fff" or "\u3400" <= ch <= "\u4dbf":
            return True
    return False


def auto_direction(text):
    """无显式方向时按中文字符占比判定：zh→en / en→zh。"""
    sample = str(text or "")[:2000]
    zh = sum(1 for ch in sample if _contains_cjk(ch))
    total = max(len(sample), 1)
    return ("zh", "en") if zh / total > 0.05 else ("en", "zh")


def _direction(params, text):
    src = str(params.get("from") or params.get("source") or "").strip().lower()
    tgt = str(params.get("to") or params.get("target") or "").strip().lower()
    if src in ("", "auto") and tgt in ("zh", "en"):
        src = "en" if tgt == "zh" else "zh"
    elif tgt in ("", "auto") and src in ("zh", "en"):
        tgt = "en" if src == "zh" else "zh"
    if src in ("", "auto") or tgt in ("", "auto"):
        src, tgt = auto_direction(text)
    if (src, tgt) not in (("zh", "en"), ("en", "zh")):
        raise BackendError(CODE_INVALID_PARAMS, "opus-mt 仅支持 zh<->en，收到 %s->%s" % (src, tgt))
    return src, tgt


def _model_id_for(src, tgt):
    return MODEL_ZH_EN if (src, tgt) == ("zh", "en") else MODEL_EN_ZH


def _swap_sibling(path, want_id):
    """从已 acquire 的另一方向模型路径推导同目录兄弟模型目录。"""
    base = os.path.basename(path.rstrip("\\/"))
    if want_id == MODEL_EN_ZH and "zh-en" in base:
        return os.path.join(os.path.dirname(path.rstrip("\\/")), base.replace("zh-en", "en-zh"))
    if want_id == MODEL_ZH_EN and "en-zh" in base:
        return os.path.join(os.path.dirname(path.rstrip("\\/")), base.replace("en-zh", "zh-en"))
    return ""


def resolve_model_dir(params, loaded, model_id, stub):
    """模型目录解析：params.model 覆盖 > acquire 路径 > 兄弟方向推导。"""
    override = str(params.get("model") or "").strip()
    if override:
        if not stub and not os.path.isdir(override):
            raise BackendError(CODE_NOT_READY, "params.model 目录不存在: %s" % override)
        return override, "override"
    entry = loaded.get(model_id) or {}
    path = str(entry.get("path") or "").strip()
    if path:
        return path, "acquired"
    for other in (MODEL_ZH_EN, MODEL_EN_ZH):
        opath = str((loaded.get(other) or {}).get("path") or "").strip()
        if opath:
            sib = _swap_sibling(opath, model_id)
            if sib and (stub or os.path.isdir(sib)):
                return sib, "sibling"
    if stub:
        return "", "none"
    raise BackendError(CODE_NOT_READY, "模型目录未就绪: %s（acquire 未交付路径且无 params.model）" % model_id)


def _load_text(params):
    """输入：params.text（内联）优先；否则 params.input（txt 文件路径）。"""
    text = params.get("text")
    if text is None and params.get("lines") is not None:
        lines = params.get("lines") or []
        text = "\n".join(str(x) for x in lines)
    if text is None:
        inp = str(params.get("input") or "").strip()
        if not inp:
            raise BackendError(CODE_INVALID_PARAMS, "translate 缺 text 或 input")
        if not os.path.isfile(inp):
            raise BackendError(CODE_INVALID_PARAMS, "translate: input 不可读: %s" % inp)
        with open(inp, "r", encoding="utf-8") as f:
            text = f.read()
    out = str(params.get("output") or "").strip()
    return str(text), out


def _write_text(out, text):
    os.makedirs(os.path.dirname(os.path.abspath(out)) or ".", exist_ok=True)
    with open(out, "w", encoding="utf-8") as f:
        f.write(text)


def _assert_vocab_match(model_dir, checks):
    """词表/分词器与模型方向配套校验（不配套直接拒绝，避免静默垃圾译文）。"""
    import json

    vocab_path = os.path.join(model_dir, "shared_vocabulary.json")
    if not os.path.isfile(vocab_path):
        return
    try:
        with open(vocab_path, "r", encoding="utf-8") as f:
            vocab = json.load(f)
    except (OSError, ValueError):
        return
    if not isinstance(vocab, list) or not vocab:
        return
    known = set(vocab)
    probes = {
        "zh": "你好，请问附近有地铁站吗？这个功能还不完善。",
        "en": "The weather is nice today, please try again later.",
    }
    for name, sp, lang in checks:
        probe = probes.get(lang or "")
        if probe:
            pieces = sp.encode(probe, out_type=str)
            hit = sum(1 for pc in pieces if pc in known)
            if pieces and hit * 10 < len(pieces) * 8:
                raise BackendError(CODE_NOT_READY,
                                   "词表不匹配：%s 切分 %d 片仅 %d 片在 shared_vocabulary.json 中" % (name, len(pieces), hit))


def _load_stack(model_dir, src, tgt, threads):
    """构造翻译栈（ctranslate2.Translator + 两个 sentencepiece，延迟 import）。"""
    if not os.path.isdir(model_dir):
        raise BackendError(CODE_NOT_READY, "translate model dir not found: %s" % model_dir)
    raw_dir = model_dir[:-4] if model_dir.endswith("-ct2") else model_dir
    spm_dir = model_dir if os.path.isfile(os.path.join(model_dir, "source.spm")) else raw_dir
    src_spm = os.path.join(spm_dir, "source.spm")
    tgt_spm = os.path.join(spm_dir, "target.spm")
    if not os.path.isfile(src_spm) or not os.path.isfile(tgt_spm):
        raise BackendError(CODE_NOT_READY, "source.spm/target.spm not found in %s" % spm_dir)
    try:
        import ctranslate2
        import sentencepiece as spm
    except ImportError as exc:
        raise BackendError(CODE_NOT_READY, "opus-mt 真实推理依赖缺失: %s" % exc) from exc
    src_sp = spm.SentencePieceProcessor(model_file=src_spm)
    tgt_sp = spm.SentencePieceProcessor(model_file=tgt_spm)
    _assert_vocab_match(model_dir, [("source.spm", src_sp, src), ("target.spm", tgt_sp, tgt)])
    return {
        "translator": ctranslate2.Translator(model_dir, device="cpu", intra_threads=int(threads)),
        "src_sp": src_sp,
        "tgt_sp": tgt_sp,
    }


def _batch_lines(nonempty, batch_size):
    """非空行按 batchSize 分批（batch>1，禁止逐行推理）。"""
    return [nonempty[i:i + batch_size] for i in range(0, len(nonempty), batch_size)]


def handle_request(params, loaded, stub):
    text, out_path = _load_text(params)
    raw_lines = text.split("\n")
    nonempty = [(i, ln.rstrip()) for i, ln in enumerate(raw_lines) if ln.strip()]
    if not nonempty:
        raise BackendError(CODE_INVALID_PARAMS, "translate: input text is empty")
    src, tgt = _direction(params, text)
    model_id = _model_id_for(src, tgt)
    try:
        batch_size = int(params.get("batchSize") or params.get("maxBatchSize") or DEFAULT_BATCH_SIZE)
    except (TypeError, ValueError):
        batch_size = DEFAULT_BATCH_SIZE
    batch_size = max(1, min(batch_size, 64))
    batches = _batch_lines(nonempty, batch_size)
    model_dir, model_source = resolve_model_dir(params, loaded, model_id, stub)

    translated = {}
    if stub:
        for batch in batches:
            for idx, line in batch:
                translated[idx] = "OPUS:" + line
    else:
        try:
            threads = int(params.get("numThreads") or DEFAULT_THREADS)
        except (TypeError, ValueError):
            threads = DEFAULT_THREADS
        stack = _load_stack(model_dir, src, tgt, threads)
        for batch in batches:
            pieces = [stack["src_sp"].encode(line, out_type=str) for _, line in batch]
            results = stack["translator"].translate_batch(
                pieces, beam_size=4, max_batch_size=batch_size,
                repetition_penalty=1.3, no_repeat_ngram_size=3,
            )
            for (idx, _), res in zip(batch, results):
                translated[idx] = stack["tgt_sp"].DecodePieces(res.hypotheses[0])

    out_lines = [translated.get(i, "") for i in range(len(raw_lines))]
    out_text = "\n".join(out_lines)
    if out_path:
        _write_text(out_path, out_text)
    return {
        "ok": True,
        "text": out_text,
        "output": out_path,
        "from": src,
        "to": tgt,
        "modelId": model_id,
        "model": model_dir or model_id,
        "modelSource": model_source,
        "lines": len(nonempty),
        "batches": len(batches),
        "batchSize": batch_size,
        "stub": stub,
    }


def status(loaded, stub):
    return {
        "tool": "opus-mt-server",
        "ok": True,
        "stub": stub,
        "models": sorted(loaded.keys()),
    }
