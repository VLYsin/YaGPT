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
import argparse, hashlib, io, json, os, sys, wave
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from threading import Lock

import numpy as np

SR, FRAME, SHIFT, NFFT, NMEL = 16000, 400, 160, 512, 40
CHUNK = 6          # frames per station-model call
SMOOTH = 11        # frames for moving average
MAX_BODY = 400 * 1024
# Match the pinned layout in client/internal/spotter. Never infer class names
# or sensitivity for arbitrary six-output models from tensor shape alone.
STATION_SHA256 = "0c9685a0414ffdacf900afa3aa3df98807532939e302d2278874deb7b322a069"


def bundled_model(path):
    if os.path.getsize(path) != 274688:
        return False
    with open(path, "rb") as model:
        return hashlib.sha256(model.read(274689)).hexdigest() == STATION_SHA256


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
    n = 1 + (len(x16) - FRAME) // SHIFT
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
    with wave.open(io.BytesIO(raw), "rb") as w:
        if w.getnchannels() != 1 or w.getsampwidth() != 2 or w.getframerate() != SR:
            raise ValueError("expected 16 kHz mono PCM16 WAV")
        pcm = w.readframes(w.getnframes())
        if not pcm or len(pcm) != 2 * w.getnframes():
            raise ValueError("empty or incomplete WAV")
        return pcm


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
            return np.zeros((0, self.num_classes), np.float32)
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


def class_map(count, classes, mapping, kind):
    """Class 0 is filler on station models, but the only class on micro."""
    names = [s.strip() for s in classes.split(",")] if classes else []
    if names and len(names) != count:
        if count > 1 and len(names) == count - 1:
            names.insert(0, "")
        else:
            raise ValueError("--classes count does not match model classes")
    result = dict(enumerate(names))
    if not result and not mapping:
        result = {0: kind} if count == 1 else {1: "gemini", 2: "gpt"}
    for kv in mapping.split(",") if mapping else []:
        key, sep, value = kv.partition("=")
        if not sep or not key.strip().isdigit() or not value.strip() or int(key) >= count:
            raise ValueError("invalid --map entry")
        result[int(key)] = value.strip()
    if count == 1 and not result.get(0):
        raise ValueError("single-class model requires --kind or --map 0=...")
    return {i: name for i, name in result.items() if name and i < count}


def class_cutoffs(count, threshold, overrides):
    vals = [float(x) for x in overrides.split(",")] if overrides else [threshold]
    if not all(0 < v <= 1 for v in [threshold, *vals]):
        raise ValueError("thresholds must be in (0, 1]")
    if len(vals) == 1:
        return vals * count
    if len(vals) == count - 1:
        return [threshold] + vals
    if len(vals) != count:
        raise ValueError("--thresholds count does not match model classes")
    return vals


def decide(scores, mapping, thresholds, include_filler=False):
    """Pick only mapped classes. Report the nearest miss without activating it."""
    if len(scores) == 0:
        return {"kind": "", "score": 0.0, "class": -1}
    peaks = scores.max(axis=0)
    candidates = [i for i in mapping if (i or include_filler) and np.isfinite(peaks[i])]
    if not candidates:
        return {"kind": "", "score": 0.0, "class": -1}
    passed = [i for i in candidates if float(peaks[i]) >= thresholds[i]]
    idx = max(passed or candidates, key=lambda i: (peaks[i], -i))
    return {"kind": mapping[idx] if passed else "", "score": float(peaks[idx]),
            "class": idx, "threshold": thresholds[idx]}


def voice_blocks(pcm):
    blocks = np.frombuffer(pcm, "<i2").astype(np.int32)
    blocks = np.abs(blocks[:len(blocks) // SHIFT * SHIFT].reshape(-1, SHIFT))
    return (blocks.sum(axis=1) // SHIFT > 60) & (blocks.max(axis=1) > 200)


def decision_end(frame, score_count):
    # Convolution is centered. Only complete model chunks are returned; each
    # frame consumes 25 ms and advances 10 ms. Round up to a capture block.
    lookahead = (SMOOTH - 1) // 2 if score_count >= SMOOTH else 0
    return ((frame + lookahead) // CHUNK + 1) * CHUNK + (FRAME - 1) // SHIFT


def name_timing(pcm, scores, decision):
    """Match the client's 10 ms VAD and six-frame streaming decision delay."""
    if decision["kind"] not in ("gemini", "gpt"):
        return {}
    crossings = np.flatnonzero(scores[:, decision["class"]] >= decision["threshold"])
    active = voice_blocks(pcm)
    onset = np.flatnonzero(active)
    if not len(crossings) or not len(onset):
        return {}
    end = decision_end(int(crossings[0]), len(scores))
    return {"name_ms": max(0, end - int(onset[0])) * 10,
            "tail_ms": int(active[end:].sum()) * 10}


def station_decision(pcm, scores, mapping, thresholds, include_filler, mode):
    """Only idle listeners may latch an opening name before a louder command."""
    if mode == "ring":
        mapping = {i: k for i, k in mapping.items() if k in ("stop", "snooze")}
    result = decide(scores, mapping, thresholds, include_filler)
    if mode == "idle" and result["kind"]:
        # Compare actual crossings rather than letting a later word choose the
        # assistant. Never lower the configured cutoffs or count trailing peaks
        # toward the Core's minimum score for the opening name.
        first = []
        for i in mapping:
            if not (i or include_filler) or not np.isfinite(scores[:, i]).all():
                continue
            hits = np.flatnonzero(scores[:, i] >= thresholds[i])
            if len(hits):
                first.append((int(hits[0]), -float(scores[hits[0], i]), i))
        if not first:
            result["kind"] = ""
            return result
        _, _, i = min(first)
        if mapping[i] in ("gemini", "gpt"):
            onset = np.flatnonzero(voice_blocks(pcm))
            if not len(onset):
                result["kind"] = ""
                return result
            ends = decision_end(np.arange(len(scores)), len(scores))
            opening = scores[ends <= int(onset[0]) + 120]
            result = decide(opening, {i: mapping[i]}, thresholds, include_filler)
    result.update(name_timing(pcm, scores, result))
    return result


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("model", nargs="?")
    ap.add_argument("--model", dest="model_file", help="TFLite model path (or supply positionally)")
    ap.add_argument("--serve", action="store_true")
    ap.add_argument("--bind", default=os.environ.get("WAKE_TFLITE_BIND", "127.0.0.1:18783"))
    ap.add_argument("--wav", nargs="*")
    ap.add_argument("--classes", default=os.environ.get("WAKE_TFLITE_CLASSES", ""))
    ap.add_argument("--map", default=os.environ.get("WAKE_TFLITE_MAP", ""))
    ap.add_argument("--kind", default=os.environ.get("WAKE_TFLITE_KIND", ""),
                    help="kind for single-class microWakeWord models when map has no 0=... entry")
    ap.add_argument("--threshold", type=float, default=os.environ.get("WAKE_TFLITE_THRESHOLD") or None)
    ap.add_argument("--thresholds", default=os.environ.get("WAKE_TFLITE_THRESHOLDS", ""),
                    help="Per-class thresholds as comma list, e.g. 0.5,0.6,0.4; class 0 is ignored for station models")
    ap.add_argument("--include-filler", action="store_true", help="Do not skip class 0 (filler) for station models")
    ap.add_argument("--smooth", type=int, default=os.environ.get("WAKE_TFLITE_SMOOTH") or None)
    a = ap.parse_args()
    if a.model and a.model_file:
        ap.error("supply the model once, either as a positional argument or --model")
    if a.smooth is not None and not 1 <= a.smooth <= 100:
        ap.error("--smooth must be between 1 and 100 frames")
    model_path = a.model_file or a.model or os.environ.get("WAKE_TFLITE_MODEL", "")
    if not model_path or not os.path.exists(model_path):
        raise SystemExit("wake-tflite: TFLITE model path is required (WAKE_TFLITE_MODEL)")
    sp = Spotter(model_path)
    bundled = sp.mode == "station" and bundled_model(model_path)
    if bundled:
        if not a.classes and not a.map:
            a.classes = "gemini,gpt,stop,snooze,resume"
        if a.threshold is None and not a.thresholds:
            a.thresholds = "0.5,0.55,0.5,0.4,0.7"
    classes = [c.strip() for c in a.classes.split(",") if c.strip()]
    count = getattr(sp, "num_classes", 1)
    threshold = a.threshold if a.threshold is not None else (sp.cutoff if sp.mode == "micro" else 0.5)
    try:
        mapping = class_map(count, a.classes, a.map, a.kind)
        thresholds = class_cutoffs(count, threshold, a.thresholds)
    except ValueError as exc:
        ap.error(str(exc))
    global SMOOTH
    SMOOTH = a.smooth if a.smooth is not None else (5 if bundled else 11)
    health = {"status": "ok", "model": os.path.basename(model_path), "mode": sp.mode,
              "threshold": thresholds[0] if count == 1 else threshold,
              "thresholds": thresholds, "mapping": mapping}
    if sp.mode == "station":
        health["smooth"] = SMOOTH

    # Both the signature runner and micro model state belong to this interpreter.
    # Do not interleave utterances from different HTTP worker threads.
    inference_lock = Lock()

    def classify(raw, mode=""):
        pcm = read_wav_pcm(raw)
        with inference_lock:
            if sp.mode == "micro":
                scores = sp.micro_probs(pcm).reshape(-1, 1)
            else:
                scores = sp.score(np.frombuffer(pcm, "<i2").astype(np.float32))
        if sp.mode == "station":
            return station_decision(pcm, scores, mapping, thresholds, a.include_filler or count == 1, mode)
        return decide(scores, mapping, thresholds, True)

    if a.wav:
        for p in a.wav:
            print(p, json.dumps(classify(open(p, "rb").read()), ensure_ascii=False))
        return
    if not a.serve:
        print(json.dumps({**health, "inputs": list(sp.ins.keys()), "classes": classes}))
        return
    host, port = a.bind.rsplit(":", 1)
    class Handler(BaseHTTPRequestHandler):
        def log_message(self, fmt, *args): pass
        def do_GET(self):
            if self.path == "/healthz":
                body = json.dumps(health).encode()
                self.send_response(200); self.send_header("Content-Type", "application/json"); self.send_header("Content-Length", str(len(body))); self.end_headers(); self.wfile.write(body)
            else:
                self.send_response(404); self.end_headers()
        def do_POST(self):
            if self.path != "/recognize":
                self.send_response(404); self.end_headers(); return
            try:
                n = int(self.headers.get("Content-Length", "0"))
            except ValueError:
                n = 0
            if n <= 0 or n > MAX_BODY:
                self.send_response(413); self.end_headers(); return
            raw = self.rfile.read(n)
            try:
                res = classify(raw, self.headers.get("X-YaGPT-Wake-Mode", ""))
            except (ValueError, wave.Error, EOFError):
                self.send_response(400); self.end_headers(); return
            except Exception:
                self.send_response(500); self.end_headers(); return
            body = json.dumps(res, ensure_ascii=False).encode()
            self.send_response(200); self.send_header("Content-Type", "application/json; charset=utf-8"); self.send_header("Content-Length", str(len(body))); self.end_headers(); self.wfile.write(body)
    print(f"wake-tflite: listening on {a.bind} model={model_path} mode={sp.mode}", flush=True)
    ThreadingHTTPServer((host, int(port)), Handler).serve_forever()


if __name__ == "__main__":
    main()
