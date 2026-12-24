"""Build four optional fixed WAV cues offline on a host, never on a station.
Usage: python3 station-feedback-assets.py NEW_OUTPUT_DIRECTORY
Requires local espeak-ng (Russian voice); no third-party service or user audio.
"""
import os
import pathlib
import subprocess
import shutil
import ctypes as C
import sys
import tempfile
import wave

phrases = {
    "offline": "Нет связи с сервером.",
    "auth": "Нужен вход в аккаунт.",
    "busy": "Сервис занят. Попробуйте позже.",
    "no-speech": "Не разобрала. Повторите, пожалуйста.",
}
def render(src, phrase):
    if shutil.which("espeak-ng"):
        subprocess.run(["espeak-ng", "-v", "ru", "-s", "155", "-w", str(src), phrase], check=True)
        return
    # Debian installations sometimes have only the shared library.
    lib = C.CDLL("libespeak-ng.so.1")
    rate = lib.espeak_Initialize(2, 0, None, 0)  # AUDIO_OUTPUT_SYNCHRONOUS
    if rate <= 0:
        raise RuntimeError("local speech engine not ready")
    chunks = []
    @C.CFUNCTYPE(C.c_int, C.POINTER(C.c_short), C.c_int, C.c_void_p)
    def audio(samples, count, events):
        if samples and count:
            chunks.append(C.string_at(samples, count*2))
        return 0
    try:
        lib.espeak_SetSynthCallback(audio)
        data = phrase.encode("utf-8") + b"\0"
        if lib.espeak_SetVoiceByName(b"ru") or lib.espeak_Synth(data, C.c_size_t(len(data)), 0, 1, 0, 1, None, None):
            raise RuntimeError("failed to synthesize fixed phrase")
        with wave.open(str(src), "wb") as w:
            w.setparams((1, 2, rate, 0, "NONE", "not compressed"))
            w.writeframes(b"".join(chunks))
    finally:
        lib.espeak_Terminate()

out = pathlib.Path(sys.argv[1])
os.umask(0o077)
out.mkdir(mode=0o700, exist_ok=False)
with tempfile.TemporaryDirectory() as work:
    src = pathlib.Path(work) / "raw.wav"
    for name, phrase in phrases.items():
        render(src, phrase)
        with wave.open(str(src), "rb") as wav:
            assert wav.getnchannels() == 1 and wav.getsampwidth() == 2
            rate = wav.getframerate()
            frames = wav.readframes(wav.getnframes())
        n = len(frames) // 2 * 16000 // rate
        if not 0 < n <= 80000:
            raise ValueError("unexpected cue duration")
        with wave.open(str(out / (name + ".wav")), "wb") as w:
            w.setparams((1, 2, 16000, 0, "NONE", "not compressed"))
            w.writeframes(b"".join(frames[2*(i*rate//16000):2*(i*rate//16000)+2] for i in range(n)))
