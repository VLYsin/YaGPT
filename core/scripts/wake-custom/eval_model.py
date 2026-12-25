#!/usr/bin/env python3
"""Evaluate a trained station-format TFLite spotter on the generated dataset."""
import argparse, importlib.util, json, os, sys
import numpy as np

HERE = os.path.dirname(os.path.abspath(__file__))
spec = importlib.util.spec_from_file_location('wt', os.path.join(HERE, '..', 'wake-tflite.py'))
wt = importlib.util.module_from_spec(spec); spec.loader.exec_module(wt)

CLASSES = ["filler", "gemini", "gpt", "stop", "snooze", "resume"]


def peaks(sp, x):
    s = sp.score(np.asarray(x, dtype=np.float32))
    if len(s) == 0:
        return np.zeros(len(CLASSES) - 1, np.float32)
    return np.array([float(s[:, c].max()) for c in range(1, len(CLASSES))], np.float32)


def add_noise(x, snr_db, rng):
    n = rng.normal(0, 1, len(x)).astype(np.float32)
    px = np.mean(x ** 2) + 1e-6; pn = np.mean(n ** 2) + 1e-9
    return np.clip(x + n * np.sqrt(px / (pn * 10 ** (snr_db / 10))), -32767, 32767)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('model')
    ap.add_argument('--manifest', default='/tmp/wake-data-all/manifest.jsonl')
    ap.add_argument('--voice', default='', help='evaluate only this voice (e.g. piper-dmitri)')
    ap.add_argument('--max-neg', type=int, default=200)
    ap.add_argument('--thresholds', default='')
    ap.add_argument('--stream', action='store_true')
    a = ap.parse_args()
    sp = wt.Spotter(a.model)
    items = [json.loads(l) for l in open(a.manifest, encoding='utf-8')]
    if a.voice:
        items = [it for it in items if it['voice'] == a.voice]
    rng = np.random.default_rng(1)
    pos = {c: [] for c in range(1, len(CLASSES))}
    neg = []
    for it in items:
        x = wt.read_wav(open(it['path'], 'rb').read())
        k = it['kind']
        if k.startswith('pos_'):
            c = CLASSES.index(k[4:])
            pos[c].append((x, it))
        elif k in ('neg_word', 'neg_sent'):
            neg.append((x, it))
    print('clips:', {CLASSES[c]: len(v) for c, v in pos.items()}, 'neg', len(neg))
    # Evaluate peaks for clean, quiet (-24 dB), whisper-ish (-32 dB), and noisy (SNR 5 dB)
    for label, tf in [('clean', lambda x: x), ('quiet-24dB', lambda x: x * 0.063),
                      ('quiet-32dB', lambda x: x * 0.025), ('noise5dB', lambda x: add_noise(x, 5, rng))]:
        pk = np.zeros((len(CLASSES), 0), np.float32)
        rows = {c: [] for c in range(1, len(CLASSES))}
        for c in range(1, len(CLASSES)):
            for x, _ in pos[c]:
                rows[c].append(peaks(sp, tf(x))[c - 1])
        print('==', label)
        for c in range(1, len(CLASSES)):
            arr = np.array(rows[c], np.float32)
            print(' ', CLASSES[c], 'n', len(arr), 'med', round(float(np.median(arr)), 3),
                  'p10', round(float(np.percentile(arr, 10)), 3), 'recall@0.4', round(float((arr >= 0.4).mean()), 3),
                  'recall@0.6', round(float((arr >= 0.6).mean()), 3))
    # Negative peaks (clean + background mix)
    negpk = []
    for x, _ in neg[:a.max_neg]:
        negpk.append(peaks(sp, x))
    negpk = np.array(negpk, np.float32)
    print('== negatives max per class (clean):')
    for c in range(1, len(CLASSES)):
        arr = negpk[:, c - 1]
        print(' ', CLASSES[c], 'max', round(float(arr.max()), 3), 'p99', round(float(np.percentile(arr, 99)), 3),
              '>0.4', int((arr >= 0.4).sum()), '/', len(arr), '>0.6', int((arr >= 0.6).sum()))
    # whisper (very quiet) false negatives on negatives not relevant; test low volume negatives
    if a.stream:
        # Build a long background stream from negatives and count detections per hour.
        seg = []
        for x, _ in neg[:120]:
            seg.append(x); seg.append(np.zeros(1600, np.float32))
        stream = np.concatenate(seg)
        s = sp.score(stream)
        dur_h = len(stream) / 16000.0 / 3600.0
        print('== stream: %.1f s (%.3f h)' % (len(stream) / 16000.0, dur_h))
        for c in range(1, len(CLASSES)):
            thr = float(a.thresholds.split(',')[c - 1]) if a.thresholds else 0.6
            col = s[:, c]
            # simple refractory 1s = 100 frames
            cnt, last = 0, -1000
            for i in range(len(col)):
                if col[i] >= thr and i - last > 100:
                    cnt += 1; last = i
            print(' ', CLASSES[c], 'thr', thr, 'events', cnt, 'per_h', round(cnt / max(dur_h, 1e-9), 1))


if __name__ == '__main__':
    main()
