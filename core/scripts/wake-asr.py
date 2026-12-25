#!/usr/bin/env python3
"""Local wake-word recognizer: Vosk small-ru + keyword grammar over HTTP.

Receives short 16 kHz mono PCM16 WAV utterances from Core (which gets them from
the station after local VAD) and returns the best keyword phrase recognized in
the restricted grammar. No audio is stored or forwarded.
"""
import ctypes
import io
import json
import os
import re
import subprocess
import tempfile
import time
import threading
import wave
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

LIB = os.environ.get("VOSK_LIB", "/vosk/libvosk.so")
MODEL = os.environ.get("VOSK_MODEL", "/model")
MODEL_EN = os.environ.get("VOSK_MODEL_EN", "")
GRAMMAR_EN = os.environ.get("WAKE_GRAMMAR_EN", "gemini,gpt,stop,pause,continue,resume,cancel")
GRAMMAR = os.environ.get(
    "WAKE_GRAMMAR",
    "джемини,гемини,джи пи ти,стоп,пауза,продолжи,отмена,будильник,таймер,убери,отключи,удали,выключи,сними,останови,отложи",
)
MAX_BODY = 400 * 1024
WHISPER_BIN = os.environ.get("WHISPER_BIN", "/mnt/vm/projects/ya-chatgpt-core/runtime/whisper-cli")
WHISPER_MODEL = os.environ.get("WHISPER_MODEL", "/mnt/vm/projects/ya-chatgpt-core/runtime/ggml-base-q5_0.bin")
WHISPER_MODEL_SMALL = os.environ.get("WHISPER_MODEL_SMALL", "/mnt/vm/projects/ya-chatgpt-core/runtime/ggml-small-q5_0.bin")
BIND = os.environ.get("WAKE_ASR_BIND", "0.0.0.0:18782")

print("wake-asr: loading library", flush=True)
lib = ctypes.CDLL(LIB)
lib.vosk_model_new.restype = ctypes.c_void_p
lib.vosk_model_new.argtypes = [ctypes.c_char_p]
lib.vosk_model_free.argtypes = [ctypes.c_void_p]
lib.vosk_recognizer_new_grm.restype = ctypes.c_void_p
lib.vosk_recognizer_new_grm.argtypes = [ctypes.c_void_p, ctypes.c_float, ctypes.c_char_p]
lib.vosk_recognizer_accept_waveform.restype = ctypes.c_int
lib.vosk_recognizer_accept_waveform.argtypes = [ctypes.c_void_p, ctypes.c_char_p, ctypes.c_int]
lib.vosk_recognizer_result.restype = ctypes.c_char_p
lib.vosk_recognizer_result.argtypes = [ctypes.c_void_p]
lib.vosk_recognizer_free.argtypes = [ctypes.c_void_p]

try:
    lib.vosk_set_log_level.argtypes = [ctypes.c_int]
    lib.vosk_set_log_level(-1)
except Exception:
    pass

print("wake-asr: loading model", flush=True)
model = lib.vosk_model_new(MODEL.encode())
if not model:
    raise SystemExit("vosk model unavailable")

print("wake-asr: model loaded", flush=True)
phrases = [w.strip() for w in GRAMMAR.split(",") if w.strip()]
if not phrases:
    raise SystemExit("empty wake grammar")
grammar = json.dumps(phrases, ensure_ascii=False).encode()
model_en = None
grammar_en = b""
if MODEL_EN:
    print("wake-asr: loading english model " + repr(MODEL_EN) + " isdir=" + str(os.path.isdir(MODEL_EN)), flush=True)
    model_en = lib.vosk_model_new(MODEL_EN.encode())
    if model_en:
        phrases_en = [w.strip() for w in GRAMMAR_EN.split(",") if w.strip()]
        grammar_en = json.dumps(phrases_en, ensure_ascii=False).encode()
        print("wake-asr: english model loaded", flush=True)
    else:
        print("wake-asr: english model unavailable", flush=True)
lock = threading.Lock()


def _decode(model, grm, pcm: bytes) -> str:
    rec = lib.vosk_recognizer_new_grm(model, 16000.0, grm)
    if not rec:
        return ""
    try:
        lib.vosk_recognizer_accept_waveform(rec, pcm, len(pcm))
        raw = lib.vosk_recognizer_result(rec)
        if not raw:
            return ""
        text = json.loads(raw.decode("utf-8", "replace")).get("text", "")
        return text if isinstance(text, str) else ""
    finally:
        lib.vosk_recognizer_free(rec)


def recognize(pcm: bytes) -> str:
    with lock:
        text = _decode(model, grammar, pcm)
        if text or not model_en:
            return text
        return _decode(model_en, grammar_en, pcm)



_whisper_last = ""
_whisper_ms = 0.0


def _norm(text: str) -> str:
    return re.sub(r"[^a-zа-яё]", "", text.lower())


def _whisper_text(wav: bytes, model_path: str = "") -> str:
    model_path = model_path or WHISPER_MODEL
    if not (os.path.exists(WHISPER_BIN) and os.path.exists(model_path)):
        return ""
    d = "/dev/shm" if os.path.isdir("/dev/shm") else None
    path = ""
    try:
        with tempfile.NamedTemporaryFile(dir=d, suffix=".wav", delete=False) as f:
            f.write(wav)
            path = f.name
        p = subprocess.run([WHISPER_BIN, "-m", model_path, "-bs", "5", "-bo", "5", "-t", "8", "-f", path, "-l", "ru", "-nt", "-np"], capture_output=True, text=True, timeout=6)
        lines = [l.strip() for l in p.stdout.splitlines() if l.strip()]
        return lines[-1] if lines else ""
    except Exception:
        return ""
    finally:
        if path:
            try:
                os.unlink(path)
            except OSError:
                pass


def _cmd_kind(text: str) -> str:
    t = " " + " ".join((text or "").lower().split()) + " "
    alarm = any(w in t for w in ("будильник", "таймер"))
    if alarm:
        if any(w in t for w in ("стоп", "останови", "убери", "удали", "отключи", "выключи", "сними", "stop")):
            return "stop"
        if any(w in t for w in ("пауза", "отложи", "snooze")):
            return "snooze"
        if any(w in t for w in ("продолжи", "resume", "continue")):
            return "resume"
    # A plain "стоп"/"отмена" without "будильник/таймер" stops the dialog, never an alarm.
    if any(w in t for w in ("стоп", "отмена", " stop ", " cancel ")):
        return "cancel"
    if any(w in t for w in ("пауза", " pause ")):
        return "snooze"
    if any(w in t for w in ("продолжи", " continue ", " resume ")):
        return "resume"
    return ""



def _kind(text: str) -> str:
    t = " " + " ".join((text or "").lower().split()) + " "
    if any(w in t for w in ("джемини", "джимини", "жимини", "жемини", "гемини", " gemini ")):
        return "gemini"
    if any(w in t for w in ("джи пи", "джипити", " gpt ")):
        return "gpt"
    return ""

def _wake_alias_ok(n: str) -> bool:
    return any(k in n for k in ("жим", "жем", "джем", "джейм", "гем", "gemini"))


def _gpt_alias_ok(n: str) -> bool:
    return any(k in n for k in ("джип", "джеп", "жип", "жеп", "гпт", "gpt", "джипити"))


_BACKGROUND_NOTES = ("субтитр", "редактор", "корректор", "музыкамузыка", "спокойнаямузыка", "телефонныйзвонок", "аплодисмент")
_COMMAND_HINTS = (
    "громкост", "голос", "звук", "тише", "громче", "таймер", "будильник", "напомн",
    "заметк", "покупк", "список", "секундомер", "погод", "включ", "выключ", "постав",
    "сделай", "расскаж", "скажи", "ответ", "что", "как", "где", "когда", "сколько",
    "почему", "зачем", "какой", "какая", "какие", "который", "кто", "чем", "можно",
    "нужно", "давай", "открой", "закрой", "музык", "песн", "радио", "ютуб", "свет",
    "телевизор", "новост", "курс", "время", "позвони", "напиши", "переведи", "посчит",
    "убери", "отключ", "удали", "стоп", "пауза", "продолж", "привет", "пока",
)


def _wake_cyrillic(vtext: str) -> bool:
    t = " " + " ".join((vtext or "").lower().split()) + " "
    return any(w in t for w in ("джемини", "джимини", "жимини", "жемини", "гемини"))


def _command_like(n: str) -> bool:
    if not n or any(b in n for b in _BACKGROUND_NOTES):
        return False
    return any(k in n for k in _COMMAND_HINTS)


def _edit_distance(a: str, b: str, limit: int = 2) -> int:
    if abs(len(a) - len(b)) > limit:
        return limit + 1
    prev = list(range(len(b) + 1))
    for i, ca in enumerate(a, 1):
        cur = [i]
        for j, cb in enumerate(b, 1):
            cur.append(min(prev[j] + 1, cur[j - 1] + 1, prev[j - 1] + (ca != cb)))
        prev = cur
    return prev[-1]


_WAKE_PREFIXES = ("джемини", "джимини", "гемини", "жемини")


def _wake_prefix_ok(n: str) -> bool:
    """Whisper may mishear the wake word at the start of a glued phrase.

    Compare the consonant skeleton of the opening syllables: "джемини",
    "джамини", "джамене", "джимни" all give "джмн"; "гемини" gives "гмн".
    Unrelated long phrases are still rejected.
    """
    if len(n) < 5:
        return False
    head = n[:10]
    if head.startswith(("gemini", "gemeni", "gemni", "jimini", "jimny")):
        return True
    cons = re.sub(r"[аеёиоуыэюяьъ]", "", head)
    return cons.startswith(("джмн", "гмн", "жмн"))


def classify(vtext: str, wav: bytes) -> str:
    global _whisper_last, _whisper_ms
    _whisper_last = ""
    _whisper_ms = 0.0
    # Whisper is expensive; only run it when the restricted Vosk grammar produced
    # a candidate. Background speech (TV/music) usually yields an empty result.
    # Exception: very short utterances may be a lone wake word missed by Vosk.
    vtxt = (vtext or "").strip()
    short = False
    if not vtxt:
        dur_ms = max(0, (len(wav) - 44)) * 1000 // (2 * 16000)
        if dur_ms < 200 or dur_ms > 1200:
            return ""
        short = True
    t0 = time.monotonic()
    wraw = _whisper_text(wav)
    _whisper_ms = (time.monotonic() - t0) * 1000.0
    _whisper_last = wraw
    wn = _norm(wraw)
    words = wraw.lower().split()
    if _wake_alias_ok(wn):
        extra = ""
        if words:
            i = 1
            if len(words) > 2 and _norm(words[0]) in ("джи", "жи") and _norm(words[1]).startswith("ми"):
                i = 2
            extra = " ".join(words[i:]).strip()
        return ("gemini " + extra) if extra else "гемини"
    if _gpt_alias_ok(wn):
        return "джи пи ти"
    if _wake_prefix_ok(wn):
        # Whisper hears the wake word at the start even if Vosk split it ("джи").
        return "гемини"
    if short:
        # Vosk was empty: only wake words are accepted from this fallback path.
        return ""
    vk_wake = _kind(vtext)
    if vk_wake == "gemini" and wn and (len(wn) <= 8 or _wake_prefix_ok(wn)):
        # The operator's voice is often transcribed by Whisper as a short word
        # like "миню"/"инепри" or as a glued phrase "джаминичтоделаешь";
        # long unrelated Whisper phrases are still rejected.
        return "гемини"
    if vk_wake == "gpt" and wn and (len(wn) <= 8 or _wake_prefix_ok(wn)):
        return "джи пи ти"
    if vk_wake == "gemini" and _wake_cyrillic(vtext) and _command_like(wn):
        # Russian Vosk confidently heard the wake word, while Whisper heard
        # only the command part ("минягромкостьголоса"). Accept and mark that
        # the utterance contains speech after the wake word.
        return "gemini " + (wraw.strip() or "команда")
    vt = " " + " ".join((vtext or "").lower().split()) + " "
    alarm_whisper = any(k in wn for k in ("будильник", "будейник", "будиник", "будинн", "будильн", "таймер"))
    alarm_vosk = any(w in vt for w in ("будильник", "таймер"))
    vk = _cmd_kind(vtext)
    stop_words = ("стоп", "топ", "убери", "удали", "отключ", "выключ", "сними", "останов", "stop")
    if alarm_whisper or alarm_vosk:
        if vk == "stop" and any(k in wn for k in stop_words):
            return "стоп"
        if vk == "snooze" and any(k in wn for k in ("пауз", "отлож", "pause")):
            return "пауза"
        if vk == "resume" and any(k in wn for k in ("продолж", "resume", "continue")):
            return "продолжи"
        if vk == "cancel" and any(k in wn for k in stop_words):
            return "стоп"
        return ""
    # Plain commands need Whisper confirmation as well.
    if any(k in wn for k in ("стоп", "отмен", "cancel", "stop", "топ")):
        return "cancel"
    if any(k in wn for k in ("пауз", "pause", "отлож")):
        return "пауза"
    if any(k in wn for k in ("продолж", "resume", "continue")):
        return "продолжи"
    return ""


def classify_logged(vtext: str, wav: bytes) -> str:
    text = classify(vtext, wav)
    print("wake-asr: vosk=%r whisper_norm=%r -> %r (whisper_ms=%d)" % (vtext, _norm(_whisper_last), text, int(_whisper_ms)), flush=True)
    return text


class Handler(BaseHTTPRequestHandler):
    server_version = "wake-asr"

    def log_message(self, fmt, *args):
        return

    def reply(self, code: int, payload: dict):
        body = json.dumps(payload, ensure_ascii=False).encode()
        self.send_response(code)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        if self.path == "/healthz":
            self.reply(200, {"status": "ok"})
        else:
            self.reply(404, {"error": "not_found"})

    def do_POST(self):
        if self.path not in ("/recognize", "/transcribe"):
            self.reply(404, {"error": "not_found"})
            return
        try:
            length = int(self.headers.get("Content-Length", "0"))
        except ValueError:
            length = 0
        if length <= 0 or length > MAX_BODY:
            self.reply(400, {"error": "invalid_body"})
            return
        body = self.rfile.read(length)
        try:
            with wave.open(io.BytesIO(body), "rb") as w:
                if w.getnchannels() != 1 or w.getsampwidth() != 2 or w.getframerate() != 16000:
                    raise ValueError("unsupported wav")
                pcm = w.readframes(w.getnframes())
        except Exception:
            self.reply(400, {"error": "invalid_wav"})
            return
        if not pcm or len(pcm) % 2 or len(pcm) > MAX_BODY:
            self.reply(400, {"error": "invalid_wav"})
            return
        if self.path == "/transcribe":
            self.reply(200, {"text": _whisper_text(body)})
            return
        vtext = recognize(pcm)
        text = classify_logged(vtext, body)
        self.reply(200, {"text": text})


if __name__ == "__main__":
    host, _, port = BIND.rpartition(":")
    server = ThreadingHTTPServer((host or "0.0.0.0", int(port or "18782")), Handler)
    print("wake-asr: listening on " + BIND, flush=True)
    try:
        server.serve_forever()
    finally:
        if model_en:
            lib.vosk_model_free(model_en)
        lib.vosk_model_free(model)
