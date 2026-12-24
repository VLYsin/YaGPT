#!/usr/bin/env python3
"""Local TFLite wake-word recognizer (streaming spotter, same family as stock Quasar).

Accepts 16 kHz mono PCM16 WAV, computes the log-mel fbank used by
station-custom-wake-word (40 mels, 25 ms frame, 10 ms hop, two channels)
and runs the streaming TFLite model (frames [1,1,6,80] + state_0..state_6).
No audio is stored or sent to the network. Requires numpy and ai-edge-litert.

Serve mode:  WAKE_TFLITE_MODEL=model.tflite wake-tflite.py --serve --bind 127.0.0.1:18783
CLI mode:    wake-tflite.py model.tflite [--wav file.wav ...]
"""
import argparse, io, json, os, re, sys, wave
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import numpy as np

SR, FRAME, SHIFT, NFFT, NMEL = 16000, 400, 160, 512, 40
CHUNK = 6          # frames per model call
SMOOTH = 11        # frames for moving average
MAX_BODY = 400 * 1024


def mel_matrix():
    def hz2mel(f): return 1127.0 * np.log(1.0 + f / 700.0)
    def mel2hz(m): return 700.0 * (np.exp(m / 1127.0) - 1.0)
    pts = mel2hz(np.linspace(hz2mel(20.0), hz2mel(SR / 2.0), NMEL + 2))
    bins = np.floor((NFFT + 1) * pts / SR).astype(int)
    M = np.zeros((NMEL, NFFT // 2 + 1), dtype=np.float32)
    for i in range(NMEL):
        a, b, c = bins[i], bins[i + 1], bins[i + 2]
        for k in range(a, b): M[i, k] = (k - a) / max(1, b - a)
        for k in range(b, c): M[i, k] = (c - k) / max(1, c - b)
    return M


MEL = mel_matrix()
WIN = ((0.5 - 0.5 * np.cos(2 * np.pi * np.arange(FRAME) / (FRAME - 1))) ** 0.85).astype(np.float32)


def fbank(x16):
    """x16: float32 in int16 scale -> [T, 40] log-mel (same as station-custom-wake-word)."""
    n = 1 + max(0, (len(x16) - FRAME) // SHIFT)
    if n <= 0:
        return np.zeros((0, NMEL), np.float32)
    idx = np.arange(FRAME)[None, :] + SHIFT * np.arange(n)[:, None]
    fr = x16[idx].astype(np.float32)
    fr -= fr.mean(axis=1, keepdims=True)
    fr[:, 1:] -= 0.97 * fr[:, :-1]
    fr[:, 0] *= 0.03
    fr *= WIN
    spec = np.abs(np.fft.rfft(fr, NFFT)) ** 2
    return np.log(np.maximum(spec @ MEL.T, 1e-10)).astype(np.float32)


def read_wav(raw):
    w = wave.open(io.BytesIO(raw), "rb")
    if w.getnchannels() != 1 or w.getsampwidth() != 2 or w.getframerate() != SR:
        raise ValueError("expected 16 kHz mono PCM16 WAV")
    x = np.frombuffer(w.readframes(w.getnframes()), np.int16).astype(np.float32)
    return x


class Spotter:
    def __init__(self, path):
        from ai_edge_litert.interpreter import Interpreter
        self.it = Interpreter(model_path=path)
        self.it.allocate_tensors()
        self.sig = self.it.get_signature_runner("serving_default")
        self.ins = self.sig.get_input_details()
        self.classes = [k for k in self.ins if not k.startswith("state")]

    def init_state(self):
        st = {}
        for k, d in self.ins.items():
            if k.startswith("state"):
                zp = d.get("quantization_parameters", {}).get("zero_points", [])
                st[k] = np.full(d["shape"], int(zp[0]) if len(zp) else 0, dtype=d["dtype"])
        return st

    def run(self, feats80):
        st = self.init_state()
        probs = []
        for i in range(0, len(feats80) // CHUNK * CHUNK, CHUNK):
            out = self.sig(frames=feats80[i:i + CHUNK][None, None].astype(np.float32), **st)
            st = {k: out[k + "_new"] for k in st}
            lg = out["logits"][0, 0]
            e = np.exp(lg - lg.max(axis=1, keepdims=True))
            p = e / e.sum(axis=1, keepdims=True)
            probs.extend(p.tolist())
        arr = np.array(probs, dtype=np.float32)
        if len(arr) >= SMOOTH:
            arr = np.convolve(arr, np.ones(SMOOTH, dtype=np.float32) / SMOOTH, mode="same")
        return arr

    def score(self, x16):
        f = fbank(x16)
        if len(f) < CHUNK:
            return np.zeros((0, 1), np.float32)
        arr = self.run(np.concatenate([f, f], axis=1))
        return arr


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("model", nargs="?")
    ap.add_argument("--serve", action="store_true")
    ap.add_argument("--bind", default=os.environ.get("WAKE_TFLITE_BIND", "127.0.0.1:18783"))
    ap.add_argument("--wav", nargs="*")
    ap.add_argument("--classes", default=os.environ.get("WAKE_TFLITE_CLASSES", ""))
    ap.add_argument("--map", default=os.environ.get("WAKE_TFLITE_MAP", "1=gemini,2=gpt"))
    ap.add_argument("--threshold", type=float, default=float(os.environ.get("WAKE_TFLITE_THRESHOLD", "0.5")))
    a = ap.parse_args()
    model_path = a.model or os.environ.get("WAKE_TFLITE_MODEL", "")
    if not model_path or not os.path.exists(model_path):
        raise SystemExit("wake-tflite: TFLITE model path is required (WAKE_TFLITE_MODEL)")
    sp = Spotter(model_path)
    classes = [c.strip() for c in a.classes.split(",") if c.strip()]
    mapping = {}
    for kv in a.map.split(","):
        if "=" in kv:
            k, v = kv.split("=", 1)
            if k.strip().isdigit(): mapping[int(k)] = v.strip()
    def classify(raw):
        x = read_wav(raw)
        scores = sp.score(x)
        if len(scores) == 0:
            return {"kind": "", "score": 0.0, "class": -1}
        best_cls, best = -1, 0.0
        for cls in range(scores.shape[1]):
            peak = float(scores[:, cls].max())
            if peak > best:
                best, best_cls = peak, cls
        if best < a.threshold:
            return {"kind": "", "score": best, "class": best_cls}
        kind = mapping.get(best_cls, classes[best_cls] if best_cls < len(classes) else "")
        return {"kind": kind, "score": best, "class": best_cls}
    if a.wav:
        for p in a.wav:
            print(p, json.dumps(classify(open(p, "rb").read()), ensure_ascii=False))
        return
    if not a.serve:
        print(json.dumps({"inputs": list(sp.ins.keys()), "classes": classes}))
        return
    host, port = a.bind.rsplit(":", 1)
    class Handler(BaseHTTPRequestHandler):
        def log_message(self, fmt, *args): pass
        def do_GET(self):
            if self.path == "/healthz":
                body = json.dumps({"status": "ok", "model": os.path.basename(model_path)}).encode()
                self.send_response(200); self.send_header("Content-Type", "application/json"); self.send_header("Content-Length", str(len(body))); self.end_headers(); self.wfile.write(body)
            else:
                self.send_response(404); self.end_headers()
        def do_POST(self):
            if self.path != "/recognize":
                self.send_response(404); self.end_headers(); return
            n = int(self.headers.get("Content-Length", "0"))
            if n <= 0 or n > MAX_BODY:
                self.send_response(413); self.end_headers(); return
            raw = self.rfile.read(n)
            try:
                res = classify(raw)
            except Exception as e:
                self.send_response(400); self.end_headers(); self.wfile.write(str(e).encode()); return
            body = json.dumps(res, ensure_ascii=False).encode()
            self.send_response(200); self.send_header("Content-Type", "application/json; charset=utf-8"); self.send_header("Content-Length", str(len(body))); self.end_headers(); self.wfile.write(body)
    print(f"wake-tflite: listening on {a.bind} model={model_path}", flush=True)
    ThreadingHTTPServer((host, int(port)), Handler).serve_forever()


if __name__ == "__main__":
    main()
