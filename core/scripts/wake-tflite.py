#!/usr/bin/env python3
"""Local TFLite wake-word recognizer (no network, no audio stored).

Two model families are supported:
1. Station streaming spotter (like station-custom-wake-word): inputs frames [1,1,6,80] + state_0..6,
   outputs logits + state_i_new. Features are the station log-mel fbank (40 mels, 25 ms, 10 ms hop,
   two channels). Uses numpy + ai-edge-litert.
2. microWakeWord models (Home Assistant / ESPHome, e.g. Russian "Ирина" from Hugging Face):
   one input [1,T,40] int8, one probability output [1,1] (uint8), config JSON next to the model.
   Requires pymicro-wakeword (see wake-tflite-requirements.txt). The model file itself is not
   bundled: download it separately and check its license (many are CC-BY-NC-SA).

Accepts 16 kHz mono PCM16 WAV. No audio is stored or sent to the network.

Serve mode:  wake-tflite.py --serve --bind 127.0.0.1:18783 --model model.tflite --kind gemini
CLI mode:    wake-tflite.py model.tflite [--wav file.wav ...] [--map 0=gemini]
"""
import argparse, io, json, os, sys, wave
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import numpy as np

SR, FRAME, SHIFT, NFFT, NMEL = 16000, 400, 160, 512, 40
CHUNK = 6          # frames per station-model call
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


def read_wav_pcm(raw):
    w = wave.open(io.BytesIO(raw), "rb")
    if w.getnchannels() != 1 or w.getsampwidth() != 2 or w.getframerate() != SR:
        raise ValueError("expected 16 kHz mono PCM16 WAV")
    return w.readframes(w.getnframes())


def read_wav(raw):
    return np.frombuffer(read_wav_pcm(raw), np.int16).astype(np.float32)


class Spotter:
    """Detects whether a model is a station streaming spotter or a microWakeWord model."""

    def __init__(self, path):
        from ai_edge_litert.interpreter import Interpreter
        self.it = Interpreter(model_path=path)
        self.it.allocate_tensors()
        self.mode = "station"
        self.micro = None
        self.cutoff = None
        # A station streaming spotter has 8 inputs (frames + 7 states); a microWakeWord
        # model has exactly one input, so do not create a signature runner for it.
        if len(self.it.get_input_details()) > 1 and "serving_default" in self.it.get_signature_list():
            self.sig = self.it.get_signature_runner("serving_default")
            self.ins = self.sig.get_input_details()
            if "frames" in self.ins and any(k.startswith("state") for k in self.ins):
                self.classes = [k for k in self.ins if not k.startswith("state")]
                self.width = int(self.ins["frames"]["shape"][-1])
                outs = self.sig.get_output_details()
                self.num_classes = int(outs["logits"]["shape"][-1]) if "logits" in outs else 1
                return
        self._init_micro(path)

    def _init_micro(self, path):
        cfg = os.path.splitext(path)[0] + ".json"
        if not os.path.exists(cfg):
            raise SystemExit("wake-tflite: unrecognized TFLite model; microWakeWord needs a JSON config at " + cfg)
        inp = self.it.get_input_details()[0]
        out = self.it.get_output_details()[0]
        if len(inp["shape"]) != 3 or int(inp["shape"][2]) != NMEL or int(np.prod(out["shape"])) != 1:
            raise SystemExit("wake-tflite: unsupported microWakeWord model tensors (expected input [1,T,40] and one score)")
        try:
            from pymicro_wakeword import MicroWakeWord, MicroWakeWordFeatures
        except ImportError as e:
            raise SystemExit("wake-tflite: microWakeWord models require pymicro-wakeword (pip install -r wake-tflite-requirements.txt)") from e
        with open(cfg, encoding="utf-8") as f:
            meta = json.load(f)
        self.mode = "micro"
        self.micro = MicroWakeWord.from_config(cfg)
        self.features_cls = MicroWakeWordFeatures
        self.cutoff = float((meta.get("micro") or {}).get("probability_cutoff", 0.5))
        self.ins = {"input": {"shape": inp["shape"].tolist(), "dtype": str(inp["dtype"])}}
        self.classes = []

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
        arr = np.array(probs, dtype=np.float32).reshape(-1, self.num_classes)
        if len(arr) >= SMOOTH:
            ker = np.ones(SMOOTH, dtype=np.float32) / SMOOTH
            for c in range(arr.shape[1]):
                arr[:, c] = np.convolve(arr[:, c], ker, mode="same")
        return arr

    def score(self, x16):
        f = fbank(x16)
        if len(f) < CHUNK:
            return np.zeros((0, 1), np.float32)
        feats = f if getattr(self, "width", 80) == 40 else np.concatenate([f, f], axis=1)
        arr = self.run(feats)
        return arr

    def micro_probs(self, pcm_bytes):
        # Each utterance starts from a clean model state; resource variables hold state inside TFLite.
        self.micro.reset()
        probs = []
        for f in self.features_cls().process_streaming(pcm_bytes):
            p = self.micro.process_streaming_prob(f)
            if p is not None:
                probs.append(float(p))
        return np.array(probs, dtype=np.float32)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("model", nargs="?")
    ap.add_argument("--serve", action="store_true")
    ap.add_argument("--bind", default=os.environ.get("WAKE_TFLITE_BIND", "127.0.0.1:18783"))
    ap.add_argument("--wav", nargs="*")
    ap.add_argument("--classes", default=os.environ.get("WAKE_TFLITE_CLASSES", ""))
    ap.add_argument("--map", default=os.environ.get("WAKE_TFLITE_MAP", "1=gemini,2=gpt"))
    ap.add_argument("--kind", default=os.environ.get("WAKE_TFLITE_KIND", ""),
                    help="kind for single-class microWakeWord models when map has no 0=... entry")
    ap.add_argument("--threshold", type=float, default=float(os.environ["WAKE_TFLITE_THRESHOLD"]) if os.environ.get("WAKE_TFLITE_THRESHOLD") else None)
    ap.add_argument("--thresholds", default=os.environ.get("WAKE_TFLITE_THRESHOLDS", ""),
                    help="Per-class thresholds as comma list, e.g. 0.5,0.6,0.4; class 0 is ignored for station models")
    ap.add_argument("--include-filler", action="store_true", help="Do not skip class 0 (filler) for station models")
    ap.add_argument("--smooth", type=int, default=int(os.environ.get("WAKE_TFLITE_SMOOTH", "11"))) 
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
    threshold = a.threshold if a.threshold is not None else (sp.cutoff if sp.mode == "micro" else 0.5)
    class_thresholds = [threshold] * getattr(sp, "num_classes", 1)
    if a.thresholds:
        vals = [float(x) for x in a.thresholds.split(",") if x.strip()]
        if len(vals) == 1:
            class_thresholds = vals * len(class_thresholds)
        elif len(vals) == len(class_thresholds):
            class_thresholds = vals
        elif len(vals) == len(class_thresholds) - 1:
            class_thresholds = [threshold] + vals
        else:
            raise SystemExit("wake-tflite: --thresholds count does not match model classes")
    global SMOOTH
    SMOOTH = max(1, a.smooth)

    def classify(raw):
        if sp.mode == "micro":
            probs = sp.micro_probs(read_wav_pcm(raw))
            if len(probs) == 0:
                return {"kind": "", "score": 0.0, "class": 0}
            best = float(probs.max())
            if best < threshold:
                return {"kind": "", "score": round(best, 4), "class": 0}
            kind = mapping.get(0, classes[0] if classes else a.kind)
            return {"kind": kind, "score": round(best, 4), "class": 0}
        x = read_wav(raw)
        scores = sp.score(x)
        if len(scores) == 0:
            return {"kind": "", "score": 0.0, "class": -1}
        best_cls, best = -1, 0.0
        ncls = scores.shape[1]
        start_cls = 0 if (a.include_filler or ncls <= 1) else 1
        for cls in range(start_cls, ncls):
            peak = float(scores[:, cls].max())
            if peak >= class_thresholds[cls] and peak > best:
                best, best_cls = peak, cls
        if best_cls < 0:
            return {"kind": "", "score": 0.0, "class": best_cls}
        kind = mapping.get(best_cls, classes[best_cls] if best_cls < len(classes) else "")
        return {"kind": kind, "score": round(best, 4), "class": best_cls}
    if a.wav:
        for p in a.wav:
            print(p, json.dumps(classify(open(p, "rb").read()), ensure_ascii=False))
        return
    if not a.serve:
        print(json.dumps({"mode": sp.mode, "threshold": threshold, "inputs": list(sp.ins.keys()), "classes": classes}))
        return
    host, port = a.bind.rsplit(":", 1)
    class Handler(BaseHTTPRequestHandler):
        def log_message(self, fmt, *args): pass
        def do_GET(self):
            if self.path == "/healthz":
                body = json.dumps({"status": "ok", "model": os.path.basename(model_path), "mode": sp.mode, "threshold": threshold}).encode()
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
    print(f"wake-tflite: listening on {a.bind} model={model_path} mode={sp.mode}", flush=True)
    ThreadingHTTPServer((host, int(port)), Handler).serve_forever()


if __name__ == "__main__":
    main()
