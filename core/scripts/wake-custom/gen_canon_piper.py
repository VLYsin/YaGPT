#!/usr/bin/env python3
"""Targeted canonical-word samples with Piper voices."""
import os, json, random, wave
import numpy as np
from piper import PiperVoice, SynthesisConfig
VOICES = {
    'irina': '/tmp/piper-voices/ru_RU-irina-medium.onnx',
    'denis': '/tmp/piper-voices/ru_RU-denis-medium.onnx',
    'ruslan': '/tmp/piper-voices/ru_RU-ruslan-medium.onnx',
    'dmitri': '/tmp/piper-voices/ru_RU-dmitri-medium.onnx',
}
POS = {
    'gemini': ['Гемини', 'Гемини.', 'Гемини!', 'Джемини', 'Джемини!', 'Джимини'],
    'gpt': ['Джипити', 'Джипити.', 'Джипити!', 'Джепити', 'Жипити', 'Джи пи ти'],
    'stop': ['Стоп', 'Стоп!', 'Стоп.', 'Стоп,', 'Стоп-стоп', 'Хватит'],
    'snooze': ['Пауза', 'Пауза.', 'Пауза!', 'Пауза,', 'Отложи', 'Пауза?'],
    'resume': ['Продолжи', 'Продолжи.', 'Продолжи!', 'Продолжай', 'Дальше', 'Продолжай!'],
}
out = '/tmp/wake-data-canon'
os.makedirs(out, exist_ok=True)
rng = random.Random(41)
voices = {k: PiperVoice.load(p) for k, p in VOICES.items()}
items = []; n = 0
for vn, voice in voices.items():
    for cls, texts in POS.items():
        for text in texts:
            for _ in range(6):
                n += 1
                p = os.path.join(out, f'{n:05d}.wav')
                cfg = SynthesisConfig(length_scale=float(rng.choice([0.9, 1.0, 1.1])),
                                      noise_scale=float(rng.choice([0.5, 0.667, 0.8])),
                                      noise_w_scale=0.8, normalize_audio=True)
                parts = [c.audio_int16_array for c in voice.synthesize(text, syn_config=cfg)]
                x = np.concatenate(parts).astype(np.float32)
                x = np.interp(np.linspace(0, len(x) - 1, int(len(x) * 16000 / voice.config.sample_rate)),
                              np.arange(len(x)), x).astype(np.float32)
                with wave.open(p, 'wb') as w:
                    w.setnchannels(1); w.setsampwidth(2); w.setframerate(16000)
                    w.writeframes(np.clip(x, -32767, 32767).astype(np.int16).tobytes())
                items.append({'path': p, 'kind': 'pos_' + cls, 'voice': 'piper-' + vn, 'text': text})
open(os.path.join(out, 'manifest.jsonl'), 'w', encoding='utf-8').write('\n'.join(json.dumps(i, ensure_ascii=False) for i in items) + '\n')
print('piper canon', len(items))
