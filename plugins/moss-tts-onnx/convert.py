"""moss-tts-onnx 推理实现（M5 段 G；1.0 convert.py 迁移）。

能力：文本转语音（MOSS-TTS-Nano 100M，48kHz 立体声，18 内置音色 + 参考音频克隆）。
架构（真实模式）：纯 onnxruntime 推理，无 torch 依赖。
  - 文本编码：sentencepiece（tokenizer.model）；
  - 自回归：prefill → 16 通道 codebook 帧循环 → decode_step 推进 global hidden；
  - 音频重建：codec decode_full 还原 48kHz 双声道波形。

模型定位：params.model / params.codecModel 显式覆盖 > 内核 acquire 交付路径；
不内置任何绝对路径（§7.4/§9.7 归属语义）。

**多块拼接用 padding，禁止 min_len 截断**（PLAN-M5 §8 判据）：短块尾部补零对齐到
最长块后再按块序拼接，避免 1.0 里 ``a[:, :min_len]`` 直接截掉长块尾部音频。
stub 模式不加载权重，按分块语义生成确定性 48kHz 立体声 PCM 并回传
``chunks / chunkFrames / padFrames`` 供 harness 断言拼接语义；真实推理依赖
onnxruntime/sentencepiece/soundfile/numpy（懒加载），本机 CPU 无 AVX/AVX2 挂
CPU 指令全机器复验（§8 判据 6）。
"""

import os
import wave

MODEL_ID = "MOSS-TTS-Nano-100M-ONNX"
CODEC_MODEL_ID = "MOSS-Audio-Tokenizer-Nano-ONNX"
SAMPLE_RATE = 48000
CHANNELS = 2
DEFAULT_VOICE = "Junhao"
VOICES = [
    "Junhao", "Zhiming", "Weiguo", "Xiaoyu", "Yuewen", "Lingyu",
    "Trump", "Ava", "Bella", "Adam", "Nathan",
    "Soyo", "Saki", "Mortis", "Umiri", "Mei", "Anon", "Arisa",
]
_CHUNK_MAX_TOKENS = 75
_INTER_CHUNK_PAUSE_SECONDS = 0.24
_STUB_BASE_FRAMES = 2400  # stub 每块基础帧数（50ms@48kHz；块 i 为 (i+1) 倍，制造块长差异）
_SENTENCE_END = set(".!?。！？；;")
CODE_INVALID_PARAMS = -32602
CODE_NOT_READY = -32019

_MANIFEST_NAME = "browser_poc_manifest.json"
_TTS_META_NAME = "tts_browser_onnx_meta.json"
_CODEC_META_NAME = "codec_browser_onnx_meta.json"
_TOKENIZER_NAME = "tokenizer.model"


class BackendError(Exception):
    def __init__(self, code, message):
        super().__init__(message)
        self.code = int(code)
        self.message = str(message)


# ---------------------------------------------------------------- 文本处理


def _contains_cjk(text):
    for ch in str(text or ""):
        if "\u4e00" <= ch <= "\u9fff" or "\u3400" <= ch <= "\u4dbf" or "\u3040" <= ch <= "\u30ff" or "\uac00" <= ch <= "\ud7af":
            return True
    return False


def _prepare_text(text):
    t = str(text or "").strip()
    if not t:
        raise BackendError(CODE_INVALID_PARAMS, "tts: input text is empty")
    t = t.replace("\r", " ").replace("\n", " ")
    while "  " in t:
        t = t.replace("  ", " ")
    if _contains_cjk(t):
        if t[-1] not in _SENTENCE_END:
            t += "。"
        return t
    if t[:1].islower():
        t = t[:1].upper() + t[1:]
    if t[-1].isalnum():
        t += "."
    if len([w for w in t.split() if w]) < 5:
        t = "        " + t
    return t


def _split_sentences(text):
    sentences, buf = [], []
    i = 0
    while i < len(text):
        ch = text[i]
        buf.append(ch)
        if ch in _SENTENCE_END:
            j = i + 1
            while j < len(text) and text[j] in "\"'”’)]}）】》」』":
                buf.append(text[j])
                j += 1
            s = "".join(buf).strip()
            if s:
                sentences.append(s)
            buf = []
            while j < len(text) and text[j].isspace():
                j += 1
            i = j
            continue
        i += 1
    tail = "".join(buf).strip()
    if tail:
        sentences.append(tail)
    return sentences


def _join_parts(left, right):
    if not left:
        return right
    if not right:
        return left
    if _contains_cjk(left) or _contains_cjk(right):
        return left + right
    return left + " " + right


def split_text_chunks(text, max_tokens=_CHUNK_MAX_TOKENS, count_tokens=None):
    """按 token 预算分块（stub 用字符数近似，真实模式用 sentencepiece）。"""
    counter = count_tokens or (lambda s: len(s))
    prepared = _prepare_text(text)
    sentences = _split_sentences(prepared) or [prepared]
    chunks, cur = [], ""
    for s in sentences:
        s = s.strip()
        if not s:
            continue
        if not cur:
            cur = s
            continue
        if counter(cur) + counter(s) <= max_tokens:
            cur = _join_parts(cur, s)
        else:
            chunks.append(cur)
            cur = s
    if cur:
        chunks.append(cur)
    return chunks if len(chunks) > 1 else [prepared]


# ---------------------------------------------------------------- 模型定位


def _resolve_dirs(params, loaded, stub):
    """tts/codec 目录解析：params 覆盖 > acquire 交付路径；无绝对路径默认值。"""
    tts_override = str(params.get("model") or "").strip()
    codec_override = str(params.get("codecModel") or "").strip()
    tts_dir = tts_override or str((loaded.get(MODEL_ID) or {}).get("path") or "").strip()
    codec_dir = codec_override or str((loaded.get(CODEC_MODEL_ID) or {}).get("path") or "").strip()
    tts_source = "override" if tts_override else ("acquired" if tts_dir else "none")
    codec_source = "override" if codec_override else ("acquired" if codec_dir else "none")
    if not stub:
        if not tts_dir or not os.path.isdir(tts_dir):
            raise BackendError(CODE_NOT_READY, "moss tts 模型目录未就绪: %s" % tts_dir)
        if not codec_dir or not os.path.isdir(codec_dir):
            raise BackendError(CODE_NOT_READY, "moss codec 模型目录未就绪: %s" % codec_dir)
    return tts_dir, tts_source, codec_dir, codec_source


def _read_tts_text(params):
    text = params.get("text")
    if text is None:
        inp = str(params.get("input") or "").strip()
        if not inp:
            raise BackendError(CODE_INVALID_PARAMS, "tts: text or input required")
        if not os.path.isfile(inp):
            raise BackendError(CODE_INVALID_PARAMS, "tts: input text file not readable: %s" % inp)
        try:
            with open(inp, "r", encoding="utf-8") as f:
                text = f.read()
        except OSError as exc:
            raise BackendError(CODE_INVALID_PARAMS, "tts: cannot read %s: %s" % (inp, exc)) from exc
    text = str(text or "").strip()
    if not text:
        raise BackendError(CODE_INVALID_PARAMS, "tts: input text is empty")
    return text


def _resolve_voice(params, stub):
    voice = str(params.get("voice") or "").strip() or DEFAULT_VOICE
    prompt_audio = str(params.get("promptAudio") or "").strip()
    if prompt_audio:
        if not stub and not os.path.isfile(prompt_audio):
            raise BackendError(CODE_INVALID_PARAMS, "tts: 参考音频不可读: %s" % prompt_audio)
        return voice, prompt_audio, True
    if voice not in VOICES:
        raise BackendError(
            CODE_INVALID_PARAMS,
            "tts: builtin voice not found: %s（可选：%s）" % (voice, ", ".join(VOICES)),
        )
    return voice, "", False


def _max_chunk_tokens(params):
    try:
        n = int(params.get("maxChunkTokens", _CHUNK_MAX_TOKENS))
    except (TypeError, ValueError):
        n = _CHUNK_MAX_TOKENS
    return n if n > 0 else _CHUNK_MAX_TOKENS


# ---------------------------------------------------------------- 拼接（padding）


def _concat_padded(chunks, pause_frames):
    """多块拼接：短块尾部 padding 到最长块长度后再拼接（禁止 min_len 截断）。

    返回 (flat_samples, pad_frames_total, chunk_frames)。
    """
    if not chunks:
        return [], 0, []
    chunk_frames = [len(c) for c in chunks]
    max_len = max(chunk_frames)
    out = []
    pad_total = 0
    for i, c in enumerate(chunks):
        out.extend(c)
        pad = max_len - len(c)
        if pad > 0:
            out.extend([0] * pad)
            pad_total += pad
        if i < len(chunks) - 1 and pause_frames > 0:
            out.extend([0] * pause_frames)
    return out, pad_total, chunk_frames


def _stub_chunk(index):
    """stub 分块样本（int16 单声道值列表）：块长随索引递增，尾部带非静音标记。"""
    frames = _STUB_BASE_FRAMES * (index + 1)
    amp = min(24000, 4000 + 2000 * index)
    samples = [amp] * frames
    tail = min(16, frames)
    for i in range(frames - tail, frames):
        samples[i] = 30000  # 尾部标记：若按 min_len 截断会丢
    return samples


def _write_stereo_wav(out, flat, sample_rate=SAMPLE_RATE, channels=CHANNELS):
    """标准库写 16-bit PCM 立体声 WAV（无 numpy 依赖）。"""
    import array

    os.makedirs(os.path.dirname(os.path.abspath(out)) or ".", exist_ok=True)
    buf = array.array("h")
    for v in flat:
        for _ in range(channels):
            buf.append(int(v))
    with wave.open(out, "wb") as wf:
        wf.setnchannels(channels)
        wf.setsampwidth(2)
        wf.setframerate(sample_rate)
        wf.writeframes(buf.tobytes())


# ---------------------------------------------------------------- stub 路径


def _stub_tts(text, out, max_tokens):
    chunks = split_text_chunks(text, max_tokens, count_tokens=lambda s: max(1, len(s)))
    pause_frames = int(round(SAMPLE_RATE * _INTER_CHUNK_PAUSE_SECONDS))
    raw = [_stub_chunk(i) for i in range(len(chunks))]
    flat, pad_total, chunk_frames = _concat_padded(raw, pause_frames)
    if not flat:
        raise BackendError(CODE_NOT_READY, "tts: no audio generated")
    if out:
        _write_stereo_wav(out, flat)
    return {
        "chunks": len(chunks),
        "chunkFrames": chunk_frames,
        "padFrames": pad_total,
        "pauseFrames": pause_frames,
        "frames": len(flat),
    }


# ---------------------------------------------------------------- 真实推理运行时


class _MossTtsRuntime:
    """MOSS-TTS-Nano ONNX CPU 推理运行时（fixed 采样模式）。"""

    def __init__(self, tts_dir, codec_dir, threads=4):
        import onnxruntime as ort  # 懒加载
        import numpy as np
        import sentencepiece as spm

        self.ort = ort
        self.np = np
        self.tts_dir = tts_dir
        self.codec_dir = codec_dir
        self.rng = np.random.default_rng(1234)

        manifest_path = os.path.join(tts_dir, _MANIFEST_NAME)
        if not os.path.isfile(manifest_path):
            raise BackendError(CODE_NOT_READY, "browser_poc_manifest.json not found in %s" % tts_dir)
        import json

        with open(manifest_path, "r", encoding="utf-8") as f:
            self.manifest = json.load(f)

        self.tts_config = self.manifest["tts_config"]
        self.prompt_templates = self.manifest["prompt_templates"]
        self.gen_defaults = self.manifest["generation_defaults"]
        self.n_vq = int(self.tts_config["n_vq"])
        self.audio_pad = int(self.tts_config["audio_pad_token_id"])
        self.audio_start = int(self.tts_config["audio_start_token_id"])
        self.audio_end = int(self.tts_config["audio_end_token_id"])
        self.user_slot = int(self.tts_config["audio_user_slot_token_id"])
        self.assistant_slot = int(self.tts_config["audio_assistant_slot_token_id"])
        self.row_width = self.n_vq + 1

        tts_meta_path = os.path.join(tts_dir, self.manifest["model_files"]["tts_meta"])
        codec_meta_path = os.path.join(codec_dir, os.path.basename(self.manifest["model_files"]["codec_meta"]))
        if not os.path.isfile(tts_meta_path):
            raise BackendError(CODE_NOT_READY, "%s not found in %s" % (_TTS_META_NAME, tts_dir))
        if not os.path.isfile(codec_meta_path):
            raise BackendError(CODE_NOT_READY, "%s not found in %s" % (_CODEC_META_NAME, codec_dir))
        with open(tts_meta_path, "r", encoding="utf-8") as f:
            self.tts_meta = json.load(f)
        with open(codec_meta_path, "r", encoding="utf-8") as f:
            self.codec_meta = json.load(f)

        self.sample_rate = int(self.codec_meta["codec_config"]["sample_rate"])
        self.codec_channels = int(self.codec_meta["codec_config"]["channels"])

        self.sp = spm.SentencePieceProcessor(model_file=os.path.join(tts_dir, _TOKENIZER_NAME))

        opts = ort.SessionOptions()
        opts.graph_optimization_level = ort.GraphOptimizationLevel.ORT_ENABLE_ALL
        opts.intra_op_num_threads = int(threads)
        opts.inter_op_num_threads = 1
        self._opts = opts
        self.providers = ["CPUExecutionProvider"]
        self._sessions = {}

    def _session(self, path):
        if path not in self._sessions:
            self._sessions[path] = self.ort.InferenceSession(path, sess_options=self._opts, providers=self.providers)
        return self._sessions[path]

    def warmup(self):
        count = 0
        for d in (self.tts_dir, self.codec_dir):
            if not d or not os.path.isdir(d):
                continue
            for name in sorted(os.listdir(d)):
                if name.endswith(".onnx"):
                    self._session(os.path.join(d, name))
                    count += 1
        return count

    def _require_file(self, rel_name):
        p = os.path.join(self.tts_dir, rel_name)
        if not os.path.isfile(p):
            raise BackendError(CODE_NOT_READY, "model file %s not found in %s" % (rel_name, self.tts_dir))
        return p

    def _require_codec_file(self, rel_name):
        p = os.path.join(self.codec_dir, rel_name)
        if not os.path.isfile(p):
            raise BackendError(CODE_NOT_READY, "codec file %s not found in %s" % (rel_name, self.codec_dir))
        return p

    def _text_rows(self, token_ids):
        rows = []
        for tid in token_ids:
            row = [self.audio_pad] * self.row_width
            row[0] = int(tid)
            rows.append(row)
        return rows

    def _audio_rows(self, prompt_codes, slot_token_id=None):
        slot = self.user_slot if slot_token_id is None else int(slot_token_id)
        rows = []
        for code_row in prompt_codes:
            row = [self.audio_pad] * self.row_width
            row[0] = slot
            for i in range(min(len(code_row), self.n_vq)):
                row[i + 1] = int(code_row[i])
            rows.append(row)
        return rows

    def build_request_rows(self, prompt_codes, text_token_ids):
        prefix = self.prompt_templates["user_prompt_prefix_token_ids"] + [self.audio_start]
        suffix = (
            [self.audio_end]
            + self.prompt_templates["user_prompt_after_reference_token_ids"]
            + list(text_token_ids)
            + self.prompt_templates["assistant_prompt_prefix_token_ids"]
            + [self.audio_start]
        )
        return self._text_rows(prefix) + self._audio_rows(prompt_codes) + self._text_rows(suffix)

    def encode_text(self, text):
        return [int(t) for t in self.sp.encode(str(text or ""), out_type=int)]

    def prefill(self, request_rows):
        np = self.np
        input_ids = np.asarray([request_rows], dtype=np.int32)
        mask = np.asarray([[1] * len(request_rows)], dtype=np.int32)
        session = self._session(self._require_file(self.tts_meta["files"]["prefill"]))
        outs = session.run(None, {"input_ids": input_ids, "attention_mask": mask})
        names = self.tts_meta["onnx"]["prefill_output_names"]
        named = dict(zip(names, outs))
        global_hidden = named["global_hidden"][:, -1, :]
        past = {n.replace("present_", "past_"): named[n] for n in names[1:]}
        return global_hidden.astype(np.float32, copy=False), past, len(request_rows)

    def fixed_sampled_frame(self, global_hidden, prev_sets_by_channel):
        np = self.np
        audio_codebook_size = int(self.tts_meta["model_config"]["audio_codebook_sizes"][0])
        rep_mask = np.zeros((1, self.n_vq, audio_codebook_size), dtype=np.int32)
        for ch, toks in enumerate(prev_sets_by_channel):
            for t in toks:
                if 0 <= t < audio_codebook_size:
                    rep_mask[0, ch, t] = 1
        assistant_u = np.asarray([min(0.99999994, max(0.0, float(self.rng.random())))], dtype=np.float32)
        audio_u = np.asarray(
            [[min(0.99999994, max(0.0, float(self.rng.random()))) for _ in range(self.n_vq)]],
            dtype=np.float32,
        )
        session = self._session(self._require_file(self.tts_meta["files"]["local_fixed_sampled_frame"]))
        outs = session.run(
            None,
            {
                "global_hidden": global_hidden.astype(np.float32, copy=False),
                "repetition_seen_mask": rep_mask,
                "assistant_random_u": assistant_u,
                "audio_random_u": audio_u,
            },
        )
        names = self.tts_meta["onnx"]["local_fixed_sampled_frame_output_names"]
        named = dict(zip(names, outs))
        should_continue = bool(int(np.asarray(named["should_continue"]).reshape(-1)[0]))
        frame = [int(t) for t in np.asarray(named["frame_token_ids"]).reshape(-1)]
        return should_continue, frame

    def decode_step(self, global_hidden, past, past_valid_length, frame):
        np = self.np
        next_row = np.full((1, 1, self.row_width), self.audio_pad, dtype=np.int32)
        next_row[0, 0, 0] = self.assistant_slot
        for i, t in enumerate(frame):
            next_row[0, 0, i + 1] = int(t)
        feeds = {
            "input_ids": next_row,
            "past_valid_lengths": np.asarray([past_valid_length], dtype=np.int32),
        }
        for name in self.tts_meta["onnx"]["decode_input_names"][2:]:
            feeds[name] = past[name]
        session = self._session(self._require_file(self.tts_meta["files"]["decode_step"]))
        outs = session.run(None, feeds)
        names = self.tts_meta["onnx"]["decode_output_names"]
        named = dict(zip(names, outs))
        new_hidden = named["global_hidden"][:, -1, :]
        new_past = {n.replace("present_", "past_"): named[n] for n in names[1:]}
        return new_hidden.astype(np.float32, copy=False), new_past, past_valid_length + 1

    def generate_audio_frames(self, request_rows):
        global_hidden, past, past_valid_length = self.prefill(request_rows)
        prev_sets = [set() for _ in range(self.n_vq)]
        max_frames = int(self.gen_defaults["max_new_frames"])
        frames = []
        for _step in range(max_frames):
            should_continue, frame = self.fixed_sampled_frame(global_hidden, prev_sets)
            if not should_continue:
                break
            frames.append(frame)
            for ch, t in enumerate(frame):
                prev_sets[ch].add(t)
            global_hidden, past, past_valid_length = self.decode_step(global_hidden, past, past_valid_length, frame)
        return frames

    def decode_full_audio(self, frames):
        np = self.np
        if not frames:
            return np.zeros((self.codec_channels, 0), dtype=np.float32)
        audio_codes = np.asarray([frames], dtype=np.int32)
        lengths = np.asarray([len(frames)], dtype=np.int32)
        session = self._session(self._require_codec_file(self.codec_meta["files"]["decode_full"]))
        outs = session.run(None, {"audio_codes": audio_codes, "audio_code_lengths": lengths})
        names = [o.name for o in session.get_outputs()]
        named = dict(zip(names, outs))
        audio = named["audio"][0]
        length = int(np.asarray(named["audio_lengths"]).reshape(-1)[0])
        return audio[:, :length].astype(np.float32, copy=False)

    def encode_reference_audio(self, audio_path, target_sr):
        np = self.np
        import soundfile as sf  # 懒加载

        try:
            samples, sr = sf.read(audio_path, dtype="float32", always_2d=False)
        except Exception as exc:  # noqa: BLE001
            raise BackendError(CODE_INVALID_PARAMS, "tts: cannot read reference audio %s: %s" % (audio_path, exc)) from exc
        if samples.ndim == 1:
            samples = np.stack([samples, samples], axis=1)
        elif samples.ndim > 1 and samples.shape[1] == 1:
            samples = np.repeat(samples, 2, axis=1)
        if sr != target_sr:
            samples = _resample_linear_np(samples, sr, target_sr)
        waveform = np.asarray(samples, dtype=np.float32).T[np.newaxis, :, :]
        wl = int(waveform.shape[-1])
        session = self._session(self._require_codec_file(self.codec_meta["files"]["encode"]))
        outs = session.run(None, {"waveform": waveform, "input_lengths": np.asarray([wl], dtype=np.int32)})
        names = [o.name for o in session.get_outputs()]
        named = dict(zip(names, outs))
        codes = np.asarray(named["audio_codes"], dtype=np.int32)[0]
        code_len = int(np.asarray(named["audio_code_lengths"]).reshape(-1)[0])
        codes = codes[:code_len]
        return [[int(codes[f, q]) for q in range(self.n_vq)] for f in range(code_len)]

    def list_builtin_voices(self):
        return [dict(v) for v in self.manifest.get("builtin_voices", [])]

    def resolve_prompt_codes(self, voice, prompt_audio):
        if prompt_audio:
            return self.encode_reference_audio(prompt_audio, self.sample_rate)
        resolved = str(voice or DEFAULT_VOICE).strip()
        for v in self.list_builtin_voices():
            if v["voice"] == resolved:
                return list(v["prompt_audio_codes"])
        raise BackendError(
            CODE_INVALID_PARAMS,
            "tts: builtin voice not found: %s（可选：%s）" % (
                resolved, ", ".join(v["voice"] for v in self.list_builtin_voices())),
        )

    def synthesize(self, text, voice=None, prompt_audio=None, max_chunk_tokens=_CHUNK_MAX_TOKENS):
        """合成：多块拼接用 padding（禁止 min_len 截断），返回 (audio[2,L], sr, meta)。"""
        np = self.np
        chunks = split_text_chunks(text, max_chunk_tokens, count_tokens=lambda s: len(self.encode_text(s)))
        prompt_codes = self.resolve_prompt_codes(voice, prompt_audio)
        raws = []
        for chunk in chunks:
            rows = self.build_request_rows(prompt_codes, self.encode_text(chunk))
            frames = self.generate_audio_frames(rows)
            raws.append(self.decode_full_audio(frames))  # [2, L]
        if not raws:
            raise BackendError(CODE_NOT_READY, "tts: no audio generated")
        chunk_frames = [int(a.shape[1]) for a in raws]
        max_len = max(chunk_frames)
        pause = int(round(self.sample_rate * _INTER_CHUNK_PAUSE_SECONDS))
        parts, pad_total = [], 0
        for i, a in enumerate(raws):
            L = int(a.shape[1])
            if L < max_len:
                pad = np.zeros((self.codec_channels, max_len - L), dtype=np.float32)
                a = np.concatenate([a, pad], axis=1)
                pad_total += max_len - L
            parts.append(a)
            if i < len(raws) - 1 and pause > 0:
                parts.append(np.zeros((self.codec_channels, pause), dtype=np.float32))
        audio = np.concatenate(parts, axis=1)
        meta = {
            "chunks": len(chunks),
            "chunkFrames": chunk_frames,
            "padFrames": pad_total,
            "pauseFrames": pause,
        }
        return audio, self.sample_rate, meta


def _resample_linear_np(samples, src_sr, dst_sr):
    import numpy as np

    n_in = samples.shape[0]
    if n_in < 2:
        return samples
    n_out = int(round(n_in * dst_sr / src_sr))
    idx = np.arange(n_out, dtype=np.float64) * (n_in - 1) / max(n_out - 1, 1)
    lo = np.floor(idx).astype(np.int64)
    hi = np.minimum(lo + 1, n_in - 1)
    frac = (idx - lo).astype(np.float32)
    return samples[lo] * (1 - frac) + samples[hi] * frac


# ---------------------------------------------------------------- 对外入口


def handle_tts(params, loaded, stub):
    """文本转语音：params = {text|input[, output, model, codecModel, voice, promptAudio, maxChunkTokens]}。"""
    text = _read_tts_text(params)
    out = str(params.get("output") or "").strip()
    voice, prompt_audio, clone = _resolve_voice(params, stub)
    max_tokens = _max_chunk_tokens(params)
    tts_dir, tts_source, codec_dir, codec_source = _resolve_dirs(params, loaded, stub)

    if stub:
        meta = _stub_tts(text, out, max_tokens)
        frames = meta["frames"]
        sr = SAMPLE_RATE
        channels = CHANNELS
        result = {
            "ok": True, "output": out, "sampleRate": sr, "channels": channels,
            "voice": voice, "promptAudio": prompt_audio, "clone": clone,
            "chunks": meta["chunks"], "chunkFrames": meta["chunkFrames"],
            "padFrames": meta["padFrames"], "pauseFrames": meta["pauseFrames"],
            "frames": frames, "durationMs": int(round(frames * 1000.0 / sr)),
            "modelId": MODEL_ID,
            "model": tts_dir or MODEL_ID, "modelSource": tts_source,
            "codecModel": codec_dir or CODEC_MODEL_ID, "codecSource": codec_source,
            "stub": True,
        }
        return result

    try:
        import numpy as np  # noqa: F401
        import soundfile as sf
    except ImportError as exc:
        raise BackendError(CODE_NOT_READY, "moss-tts 真实推理依赖缺失: %s" % exc) from exc
    if not out:
        raise BackendError(CODE_INVALID_PARAMS, "tts: output wav path required")
    try:
        threads = int(params.get("numThreads") or 4)
    except (TypeError, ValueError):
        threads = 4
    rt = _MossTtsRuntime(tts_dir, codec_dir, threads)
    rt.warmup()
    audio, sr, meta = rt.synthesize(text, voice=voice, prompt_audio=prompt_audio, max_chunk_tokens=max_tokens)
    if audio.size == 0:
        raise BackendError(CODE_NOT_READY, "tts: generated empty audio")
    try:
        os.makedirs(os.path.dirname(os.path.abspath(out)) or ".", exist_ok=True)
        sf.write(out, audio.T, sr, format="WAV", subtype="PCM_16")
    except Exception as exc:  # noqa: BLE001
        raise BackendError(CODE_NOT_READY, "tts: write %s failed: %s" % (out, exc)) from exc
    frames = int(audio.shape[1])
    return {
        "ok": True, "output": out, "sampleRate": sr, "channels": int(audio.shape[0]),
        "voice": voice, "promptAudio": prompt_audio, "clone": clone,
        "chunks": meta["chunks"], "chunkFrames": meta["chunkFrames"],
        "padFrames": meta["padFrames"], "pauseFrames": meta["pauseFrames"],
        "frames": frames, "durationMs": int(round(frames * 1000.0 / sr)),
        "modelId": MODEL_ID, "model": tts_dir, "modelSource": tts_source,
        "codecModel": codec_dir, "codecSource": codec_source, "stub": False,
    }


def status(loaded, stub):
    return {
        "tool": "moss-tts-onnx", "ok": True, "stub": stub,
        "models": sorted(loaded.keys()),
        "voices": len(VOICES), "defaultVoice": DEFAULT_VOICE,
        "sampleRate": SAMPLE_RATE, "channels": CHANNELS,
        "concat": "padding",
    }
