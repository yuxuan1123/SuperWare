"""sherpa-onnx 推理实现（M5 段 G；1.0 convert.py 迁移）。

能力：
  - stt：SenseVoiceSmall（中英日韩粤），OfflineRecognizer.from_sense_voice；
  - tts：Kokoro 24kHz（中英 53 音色，默认 zf_xiaobei=索引 45），OfflineTts。

模型定位：params.model 显式覆盖必须生效（> 内核 acquire 交付路径）；不内置
任何绝对路径（§7.4/§9.7 归属语义）。真实推理依赖 sherpa_onnx/soundfile/numpy
延迟 import；本机 CPU 无 AVX/AVX2，真实推理挂 CPU 指令全机器复验（§8 判据 6）。
"""

import os
import wave

STT_MODEL_ID = "SenseVoiceSmall"
TTS_MODEL_ID = "kokoro"
STT_SR = 16000
TTS_SR = 24000
DEFAULT_SPEAKER_ID = 45  # zf_xiaobei（女声普通话）
CODE_INVALID_PARAMS = -32602
CODE_NOT_READY = -32019

SPEAKER_NAMES = [
    "af_alloy", "af_aoede", "af_bella", "af_heart", "af_jessica", "af_kore",
    "af_nicole", "af_nova", "af_river", "af_sarah", "af_sky",
    "am_adam", "am_echo", "am_eric", "am_fenrir", "am_liam", "am_michael",
    "am_onyx", "am_puck", "am_santa",
    "bf_alice", "bf_emma", "bf_isabella", "bf_lily",
    "bm_daniel", "bm_fable", "bm_george", "bm_lewis",
    "ef_dora", "em_alex", "ff_siwis",
    "hf_alpha", "hf_beta", "hm_omega", "hm_psi",
    "if_sara", "im_nicola",
    "jf_alpha", "jf_gongitsune", "jf_nezumi", "jf_tebukuro", "jm_kumo",
    "pf_dora", "pm_alex", "pm_santa",
    "zf_xiaobei", "zf_xiaoni", "zf_xiaoxiao", "zf_xiaoyi",
    "zm_yunjian", "zm_yunxi", "zm_yunxia", "zm_yunyang",
]

_KOKORO_LEXICON = "lexicon-us-en.txt,lexicon-gb-en.txt,lexicon-zh.txt"


class BackendError(Exception):
    def __init__(self, code, message):
        super().__init__(message)
        self.code = int(code)
        self.message = str(message)


def norm_speaker(v):
    """speakerId 归一：整数直用；字符串音色名 → 索引；未命中回退 45（zf_xiaobei）。"""
    if isinstance(v, int) or (isinstance(v, str) and v.strip().isdigit()):
        n = int(v)
        if 0 <= n < len(SPEAKER_NAMES):
            return n
        return DEFAULT_SPEAKER_ID
    if isinstance(v, str):
        name = v.strip()
        if name in SPEAKER_NAMES:
            return SPEAKER_NAMES.index(name)
    return DEFAULT_SPEAKER_ID


def _model_dir(params, loaded, model_id, stub):
    """模型目录解析：params.model 覆盖 > acquire 路径。"""
    override = str(params.get("model") or "").strip()
    if override:
        if not stub and not os.path.isdir(override):
            raise BackendError(CODE_NOT_READY, "params.model 目录不存在: %s" % override)
        return override, "override"
    path = str((loaded.get(model_id) or {}).get("path") or "").strip()
    if path:
        return path, "acquired"
    if stub:
        return "", "none"
    raise BackendError(CODE_NOT_READY, "模型目录未就绪: %s（acquire 未交付路径且无 params.model）" % model_id)


def _find_stt_files(model_dir):
    if not model_dir or not os.path.isdir(model_dir):
        raise BackendError(CODE_NOT_READY, "stt model dir not found: %s" % model_dir)
    model = os.path.join(model_dir, "model.int8.onnx")
    if not os.path.isfile(model):
        model = os.path.join(model_dir, "model.onnx")
    if not os.path.isfile(model):
        raise BackendError(CODE_NOT_READY, "stt model.onnx not found in %s" % model_dir)
    tokens = os.path.join(model_dir, "tokens.txt")
    if not os.path.isfile(tokens):
        raise BackendError(CODE_NOT_READY, "stt tokens.txt not found in %s" % model_dir)
    return model, tokens


def _find_tts_files(model_dir):
    if not model_dir or not os.path.isdir(model_dir):
        raise BackendError(CODE_NOT_READY, "tts model dir not found: %s" % model_dir)
    model = os.path.join(model_dir, "model.onnx")
    voices = os.path.join(model_dir, "voices.bin")
    tokens = os.path.join(model_dir, "tokens.txt")
    data_dir = os.path.join(model_dir, "espeak-ng-data")
    dict_dir = os.path.join(model_dir, "dict")
    for f, tag in ((model, "model.onnx"), (voices, "voices.bin"), (tokens, "tokens.txt")):
        if not os.path.isfile(f):
            raise BackendError(CODE_NOT_READY, "tts %s not found in %s" % (tag, model_dir))
    if not os.path.isdir(data_dir):
        raise BackendError(CODE_NOT_READY, "tts espeak-ng-data not found in %s" % model_dir)
    if not os.path.isdir(dict_dir):
        dict_dir = ""
    lexicons = [os.path.join(model_dir, n) for n in _KOKORO_LEXICON.split(",")]
    lexicons = [p for p in lexicons if os.path.isfile(p)]
    return model, voices, tokens, data_dir, dict_dir, ",".join(lexicons)


def _clean_tag(v):
    s = str(v or "").strip()
    if s.startswith("<|") and s.endswith("|>"):
        return s[2:-2]
    return s


def _resample_linear(samples, src_sr, dst_sr):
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


def _load_audio(path, target_sr):
    try:
        import numpy as np
        import soundfile as sf
    except ImportError as exc:
        raise BackendError(CODE_NOT_READY, "sherpa stt 真实推理依赖缺失: %s" % exc) from exc
    try:
        samples, sr = sf.read(path, dtype="float32", always_2d=False)
    except Exception as exc:  # noqa: BLE001
        raise BackendError(CODE_INVALID_PARAMS, "cannot read audio %s: %s" % (path, exc)) from exc
    if samples.ndim > 1:
        samples = samples.mean(axis=1)
    if sr != target_sr:
        samples = _resample_linear(samples, sr, target_sr)
    if samples.size == 0:
        raise BackendError(CODE_INVALID_PARAMS, "audio is empty: %s" % path)
    return samples.astype(np.float32, copy=False)


def _write_stub_wav(out, sample_rate, channels, frames):
    """stub 占位 WAV（16-bit PCM；仅标准库 wave，无 numpy 依赖）。"""
    os.makedirs(os.path.dirname(os.path.abspath(out)) or ".", exist_ok=True)
    silence = b"\x00\x00" * channels
    with wave.open(out, "wb") as wf:
        wf.setnchannels(channels)
        wf.setsampwidth(2)
        wf.setframerate(sample_rate)
        wf.writeframes(silence * frames)


def handle_stt(params, loaded, stub):
    inp = str(params.get("input") or "").strip()
    if not inp:
        raise BackendError(CODE_INVALID_PARAMS, "stt: input required")
    model_dir, source = _model_dir(params, loaded, STT_MODEL_ID, stub)
    language = str(params.get("language") or "").strip()
    use_itn = bool(params.get("useItn", True))
    out = str(params.get("output") or "").strip()
    if stub:
        text = "STT:" + os.path.basename(inp)
        lang = language or "zh"
        if out:
            os.makedirs(os.path.dirname(os.path.abspath(out)) or ".", exist_ok=True)
            with open(out, "w", encoding="utf-8") as f:
                f.write(text)
        return {
            "ok": True, "text": text, "lang": lang, "emotion": "",
            "output": out, "sampleRate": STT_SR, "modelId": STT_MODEL_ID,
            "model": model_dir or STT_MODEL_ID, "modelSource": source, "stub": True,
        }
    if not os.path.isfile(inp):
        raise BackendError(CODE_INVALID_PARAMS, "stt: input not readable: %s" % inp)
    try:
        import sherpa_onnx
    except ImportError as exc:
        raise BackendError(CODE_NOT_READY, "sherpa-onnx 真实推理依赖缺失: %s" % exc) from exc
    model, tokens = _find_stt_files(model_dir)
    try:
        threads = int(params.get("numThreads") or 2)
    except (TypeError, ValueError):
        threads = 2
    recognizer = sherpa_onnx.OfflineRecognizer.from_sense_voice(
        model=model, tokens=tokens, num_threads=threads, sample_rate=STT_SR,
        feature_dim=80, language=language, use_itn=use_itn, provider="cpu",
    )
    samples = _load_audio(inp, STT_SR)
    stream = recognizer.create_stream()
    stream.accept_waveform(STT_SR, samples)
    recognizer.decode_stream(stream)
    r = stream.result
    text = str(getattr(r, "text", "") or "")
    if out:
        os.makedirs(os.path.dirname(os.path.abspath(out)) or ".", exist_ok=True)
        with open(out, "w", encoding="utf-8") as f:
            f.write(text if text else "\n")
    return {
        "ok": True, "text": text, "lang": _clean_tag(getattr(r, "lang", "")),
        "emotion": _clean_tag(getattr(r, "emotion", "")), "output": out,
        "sampleRate": STT_SR, "modelId": STT_MODEL_ID, "model": model_dir,
        "modelSource": source, "stub": False,
    }


def _read_tts_text(params):
    text = params.get("text")
    if text is None:
        inp = str(params.get("input") or "").strip()
        if not inp:
            raise BackendError(CODE_INVALID_PARAMS, "tts: text or input required")
        if not os.path.isfile(inp):
            raise BackendError(CODE_INVALID_PARAMS, "tts: input text file not readable: %s" % inp)
        with open(inp, "r", encoding="utf-8") as f:
            text = f.read()
    text = str(text or "").strip()
    if not text:
        raise BackendError(CODE_INVALID_PARAMS, "tts: input text is empty")
    return text


def handle_tts(params, loaded, stub):
    text = _read_tts_text(params)
    out = str(params.get("output") or "").strip()
    sid = norm_speaker(params.get("speakerId", DEFAULT_SPEAKER_ID))
    try:
        speed = float(params.get("speed", 1.0))
    except (TypeError, ValueError):
        speed = 1.0
    model_dir, source = _model_dir(params, loaded, TTS_MODEL_ID, stub)
    if stub:
        dur_ms = 20 * max(1, min(len(text), 10))
        frames = int(TTS_SR * dur_ms / 1000)
        if out:
            _write_stub_wav(out, TTS_SR, 1, frames)
        return {
            "ok": True, "output": out, "sampleRate": TTS_SR,
            "speakerId": sid, "speakerName": SPEAKER_NAMES[sid], "speed": speed,
            "durationMs": dur_ms, "modelId": TTS_MODEL_ID,
            "model": model_dir or TTS_MODEL_ID, "modelSource": source, "stub": True,
        }
    try:
        import numpy as np
        import sherpa_onnx
        import soundfile as sf
    except ImportError as exc:
        raise BackendError(CODE_NOT_READY, "sherpa-onnx 真实推理依赖缺失: %s" % exc) from exc
    model, voices, tokens, data_dir, dict_dir, lexicon = _find_tts_files(model_dir)
    try:
        threads = int(params.get("numThreads") or 2)
    except (TypeError, ValueError):
        threads = 2
    cfg = sherpa_onnx.OfflineTtsConfig(
        model=sherpa_onnx.OfflineTtsModelConfig(
            kokoro=sherpa_onnx.OfflineTtsKokoroModelConfig(
                model=model, voices=voices, tokens=tokens,
                data_dir=data_dir, dict_dir=dict_dir, lexicon=lexicon,
            ),
            num_threads=threads,
        ),
        rule_fsts="",
    )
    tts = sherpa_onnx.OfflineTts(cfg)
    audio = tts.generate(text, sid=sid, speed=speed)
    samples = np.asarray(audio.samples, dtype=np.float32)
    sr = int(audio.sample_rate)
    if samples.size == 0:
        raise BackendError(CODE_NOT_READY, "tts: generated empty audio")
    if not out:
        raise BackendError(CODE_INVALID_PARAMS, "tts: output wav path required")
    os.makedirs(os.path.dirname(os.path.abspath(out)) or ".", exist_ok=True)
    sf.write(out, samples, sr, format="WAV", subtype="PCM_16")
    return {
        "ok": True, "output": out, "sampleRate": sr,
        "speakerId": sid, "speakerName": SPEAKER_NAMES[sid], "speed": speed,
        "durationMs": int(round(len(samples) * 1000.0 / sr)),
        "modelId": TTS_MODEL_ID, "model": model_dir, "modelSource": source, "stub": False,
    }


def status(loaded, stub):
    return {
        "tool": "sherpa-onnx", "ok": True, "stub": stub,
        "models": sorted(loaded.keys()),
        "speakers": len(SPEAKER_NAMES), "defaultSpeaker": SPEAKER_NAMES[DEFAULT_SPEAKER_ID],
    }
