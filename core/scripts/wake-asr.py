#!/usr/bin/env python3
"""Local wake-word recognizer: Vosk small-ru + keyword grammar over HTTP.

Receives short 16 kHz mono PCM16 WAV utterances from Core (which gets them from
the station after local VAD) and returns the best keyword phrase recognized in
the restricted grammar. Whisper receives a private temporary WAV, removed after transcription. No cloud requests.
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
RUNTIME = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "runtime")
WHISPER_BIN = os.environ.get("WHISPER_BIN", os.path.join(RUNTIME, "whisper-cli"))
WHISPER_MODEL = os.environ.get("WHISPER_MODEL", os.path.join(RUNTIME, "ggml-base-q5_0.bin"))
BIND = os.environ.get("WAKE_ASR_BIND", "127.0.0.1:18782")

lock = threading.Lock()


def init_vosk():
    """Initialize the native recognizers once, only in the serving process."""
    global lib, model, model_en, grammar, grammar_en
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
        print("wake-asr: loading English model", flush=True)
        model_en = lib.vosk_model_new(MODEL_EN.encode())
        if model_en:
            phrases_en = [w.strip() for w in GRAMMAR_EN.split(",") if w.strip()]
            grammar_en = json.dumps(phrases_en, ensure_ascii=False).encode()
            print("wake-asr: english model loaded", flush=True)
        else:
            print("wake-asr: english model unavailable", flush=True)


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


def _norm(text: str) -> str:
    return re.sub(r"[^a-zа-яё]", "", text.lower())


def verifier_ready(model_path: str = WHISPER_MODEL) -> bool:
    return os.path.isfile(WHISPER_BIN) and os.access(WHISPER_BIN, os.X_OK) and os.path.isfile(model_path)


class VerifierUnavailable(Exception):
    """Distinguish inability to check a recording from actual silence."""


def _whisper_text(wav: bytes, model_path: str = "") -> str:
    model_path = model_path or WHISPER_MODEL
    if not verifier_ready(model_path):
        raise VerifierUnavailable()
    d = "/dev/shm" if os.path.isdir("/dev/shm") else None
    path = ""
    try:
        with tempfile.NamedTemporaryFile(dir=d, suffix=".wav", delete=False) as f:
            f.write(wav)
            path = f.name
        p = subprocess.run([WHISPER_BIN, "-m", model_path, "-bs", "5", "-bo", "5", "-t", "8", "-f", path, "-l", "ru", "-nt", "-np"], capture_output=True, text=True, timeout=6)
        if p.returncode != 0:
            raise VerifierUnavailable()
        lines = [l.strip() for l in p.stdout.splitlines() if l.strip()]
        return lines[-1] if lines else ""
    except (OSError, UnicodeError, subprocess.SubprocessError):
        raise VerifierUnavailable() from None
    finally:
        if path:
            try:
                os.unlink(path)
            except OSError:
                pass


# Don't accept fragments ("жим" in "режим", "джип" in "джипси") or
# names mentioned later in a conversation. _norm handles split syllables.
_GEMINI = re.compile(r"^(?:(?:дж|ж|г)[иеэа]м[иеэ]н[иеэ]|gemini|gemeni|gemni|jimini)")
_GPT = re.compile(r"^(?:(?:чат|chat)?(?:(?:дж|ж)[иэе]п[ие]т[ие]|гпт|gpt))")
_BACKGROUND = ("субтитр", "редактор", "корректор", "музыкамузыка", "телефонныйзвонок", "аплодисмент")
_COMMANDS = {
    "стоп": {"стоп", "останови", "остановись", "остановить", "хватит", "убери", "удали", "отключи", "выключи", "сними", "stop"},
    "пауза": {"пауза", "отложи", "отложим", "приостанови", "пауса", "паусы", "паузы", "pause", "snooze"},
    "продолжи": {"продолжи", "продолжить", "продолжай", "продолжаем", "продолжу", "подолжи",
                    "продолжен", "дальше", "resume", "continue"},
    "cancel": {"отмена", "отмени", "cancel"},
}


def _command(text: str) -> str:
    words = re.findall(r"[a-zа-яё]+", text.lower())
    if not words:
        return ""
    # No substring match ("стопка", "продолжительность") and no command
    # buried in an unrelated sentence. A named alarm may precede the verb.
    if words[0] in ("таймер", "будильник", "пожалуйста", "timer", "alarm") and len(words) > 1:
        words = words[1:]
    for cmd, aliases in _COMMANDS.items():
        if words[0] in aliases:
            if len(words) > 1 and not all(w in aliases or w in (
                    "будильник", "таймер", "пожалуйста", "timer", "alarm", "please") for w in words[1:]):
                return ""
            return cmd
    return ""


def verified_phrase(vtext: str, whisper: str) -> str:
    """Return a canonical phrase, not the private transcript of the question."""
    n = _norm(whisper)
    if not n or any(word in n for word in _BACKGROUND):
        return ""
    for pattern, kind, bare in ((_GEMINI, "gemini", "гемини"), (_GPT, "gpt", "джи пи ти")):
        m = pattern.match(n)
        if m:
            rest = n[m.end():]
            while (repeat := pattern.match(rest)) is not None:
                rest = rest[repeat.end():]
            # Stray or doubled syllables at a word ending are not a question.
            return kind + " команда" if len(rest) >= 2 and rest != n[m.end()-2:m.end()] else bare
    if not vtext.strip():
        return ""
    cmd = _command(whisper)
    if cmd:
        return cmd if cmd == _command(vtext) else ""
    # Known short Whisper substitutions need a matching Vosk candidate.
    # An arbitrary short word or the command alone is not a wake phrase.
    candidate = _norm(vtext)
    if _GEMINI.fullmatch(candidate):
        if n in ("миню", "инепри") or re.fullmatch(r"(?:[гджвл][еиэя]?|дж[еиэ]?|[ия])м[еиэ]н[еиэь](?:[мнея]|ни)?", n):
            return "гемини"
        if n.startswith("миня") and n[4:].startswith(("громкост", "таймер", "будильник")):
            return "gemini команда"
    if _GPT.fullmatch(candidate) and re.fullmatch(r"[а-яё]{0,3}[жч][еиэ]?т?пп?[ияе][ийде]?т[ие]", n):
        return "джи пи ти"
    return ""


def classify(vtext: str, wav: bytes) -> str:
    # Vosk may miss a single name. Long unrelated speech must not even
    # start the verifier when there was no grammar candidate.
    if not vtext.strip():
        dur_ms = max(0, len(wav) - 44) * 1000 // (2 * 16000)
        if not 200 <= dur_ms <= 1200:
            return ""
    whisper = _whisper_text(wav)
    text = verified_phrase(vtext, whisper)
    # A bare Vosk stop cancels the dialogue; only a named alarm/timer
    # authorizes alarm removal. The dedicated TFLite ring path is separate.
    if text == "стоп" and not re.search(r"\b(будильник|таймер|alarm|timer)\b", vtext + " " + whisper, re.I):
        return "cancel"
    return text


def classify_logged(vtext: str, wav: bytes) -> str:
    start = time.monotonic()
    text = classify(vtext, wav)
    kind = {"гемини": "gemini", "gemini команда": "gemini", "джи пи ти": "gpt",
            "gpt команда": "gpt", "стоп": "stop", "пауза": "snooze",
            "продолжи": "resume", "cancel": "cancel"}.get(text, "none")
    print("wake-asr: candidate=%s kind=%s verify_ms=%d" %
          (bool(vtext), kind, (time.monotonic() - start) * 1000), flush=True)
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
            if verifier_ready():
                self.reply(200, {"status": "ok", "mode": "vosk"})
            else:
                self.reply(503, {"status": "verifier_unavailable"})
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
        if len(body) != length:
            self.reply(400, {"error": "invalid_body"})
            return
        try:
            with wave.open(io.BytesIO(body), "rb") as w:
                if w.getnchannels() != 1 or w.getsampwidth() != 2 or w.getframerate() != 16000:
                    raise ValueError("unsupported wav")
                pcm = w.readframes(w.getnframes())
                if len(pcm) != 2 * w.getnframes():
                    raise ValueError("truncated wav")
        except Exception:
            self.reply(400, {"error": "invalid_wav"})
            return
        if not pcm or len(pcm) % 2 or len(pcm) > MAX_BODY:
            self.reply(400, {"error": "invalid_wav"})
            return
        try:
            if not verifier_ready():
                raise VerifierUnavailable()
            if self.path == "/transcribe":
                text = _whisper_text(body)
            else:
                text = classify_logged(recognize(pcm), body)
        except VerifierUnavailable:
            print("wake-asr: verifier unavailable", flush=True)
            self.reply(503, {"error": "verifier_unavailable"})
            return
        self.reply(200, {"text": text})


if __name__ == "__main__":
    init_vosk()
    host, _, port = BIND.rpartition(":")
    server = ThreadingHTTPServer((host or "127.0.0.1", int(port or "18782")), Handler)
    print("wake-asr: listening on " + BIND, flush=True)
    try:
        server.serve_forever()
    finally:
        if model_en:
            lib.vosk_model_free(model_en)
        lib.vosk_model_free(model)
