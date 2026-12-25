#!/usr/bin/env python3
"""Generate a wake-word dataset with Piper voices for our streaming spotter."""
import argparse, json, os, random, wave
import numpy as np
from piper import PiperVoice, SynthesisConfig

VOICES = {
    "irina": "/tmp/piper-voices/ru_RU-irina-medium.onnx",
    "denis": "/tmp/piper-voices/ru_RU-denis-medium.onnx",
    "ruslan": "/tmp/piper-voices/ru_RU-ruslan-medium.onnx",
    "dmitri": "/tmp/piper-voices/ru_RU-dmitri-medium.onnx",
}

POS = {
    "gemini": ["Гемини", "Джемини", "Джимини", "Жемини", "Гемини.", "Джемини!", "Геми+ни", "Гемени"],
    "gpt": ["Джипити", "Джипити.", "Джи-пи-ти", "Джи пи ти", "Джепити", "Жипити", "Джипити!", "Джипити?"],
    "stop": ["Стоп", "Стоп!", "Стоп.", "Стоп,", "Хватит", "Хватит!", "Стоп-стоп", "Остановись"],
    "snooze": ["Пауза", "Пауза.", "Пауза!", "Пауза,", "Отложи", "Отложи.", "Пауза?", "Отложи!"],
    "resume": ["Продолжи", "Продолжи.", "Продолжи!", "Продолжи,", "Продолжай", "Продолжай!", "Дальше", "Дальше."],
}

HARD_NEG = [
    # gemini-like
    "Гемма", "Гем", "Гемо", "Гемоглобин", "Геморрой", "Гермес", "Гений", "Гена", "Жена", "Жених",
    "Дженни", "Джин", "Джинсы", "Джентльмен", "Жми", "Жми на", "Жемчуг", "Джем", "Джемпер",
    "Меня", "Мнение", "Изменить", "Мини", "Миня", "Минуточку", "Геми", "Джеми", "Женечка",
    # gpt-like
    "Джип", "Джипер", "Джипси", "Джип и ты", "Гипс", "Питон", "Пицца", "Пити", "Джи", "Джига",
    "Кипит", "Кипити", "Типичный", "Пипетка", "Пинта", "Пики", "Джип-джип", "Джин и пинта",
    # stop-like
    "Стопка", "Стопор", "Стопорный", "Стол", "Столько", "Стоп-кран", "Стопка книг", "Стоп танк",
    "Хватит сил", "Хватит ли", "Остановка", "Остановка автобуса", "Стопка тарелок",
    # pause-like
    "Паузы", "Паузка", "Паутина", "Павел", "Паула", "Пауло", "Паутинка", "Паузы в речи", "Пау",
    # resume-like
    "Продолжение", "Продолжительность", "Продолжительный", "Продолжать", "Продолжаться", "Продолжите",
    "Продолжительный сон", "Продолжение следует",
    # commands/assistant-like false triggers
    "Алиса", "Алиска", "Яндекс", "Маруся", "Салют", "Сири", "Клод", "Окей гугл", "Включи музыку",
    "Выключи свет", "Поставь будильник", "Сколько времени", "Какая погода", "Таймер на пять минут",
]

EXTRA_NEG = [
    "Привет, как дела?", "Что нового сегодня?", "Расскажи последние новости.", "Включи тихую музыку.",
    "Поставь чайник.", "Выключи свет в спальне.", "Какая сегодня погода в Москве?", "Открой окно на кухне.",
    "Сколько будет дважды два?", "Позвони маме.", "Напомни купить хлеб через час.", "Что ты умеешь делать?",
    "Продолжай рассказывать историю.", "Остановка следующая будет через десять минут.", "Столик заказан на восемь.",
    "Пауза в фильме была слишком длинной.", "Секунду подожди, пожалуйста.", "Мне нужна помощь с телефоном.",
    "Закажи доставку воды.", "Сделай музыку чуть тише.", "Включи телевизор.", "Новости спорта сегодня.",
    "Который сейчас час?", "Как пройти в магазин?", "Где находится аптека?", "Что приготовить на ужин?",
    "Почитай мне книгу.", "Расскажи анекдот.", "Сколько стоит билет?", "Погода на завтра в Казани.",
    "Включи радио", "Выключи музыку", "Следующая песня", "Предыдущий трек", "Мне нравится эта песня",
    "Добавь в избранное", "Повтори ещё раз", "Говори громче", "Говори тише", "Установи громкость пятьдесят",
]


def load_neg_list():
    try:
        import importlib.util
        spec = importlib.util.spec_from_file_location(
            "sd", "/tmp/station-custom-wake-word/tools/sonet_data.py")
        mod = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(mod)
        vals = []
        for k in ("NEG_SENTENCES",):
            vals.extend(getattr(mod, k, []) or [])
        return vals
    except Exception:
        return []


def synth(voice, text, rng, out_path):
    lscale = float(rng.choice([0.85, 0.92, 1.0, 1.08, 1.18]))
    nscale = float(rng.choice([0.5, 0.667, 0.8, 0.95]))
    nw = float(rng.choice([0.6, 0.8, 1.0]))
    cfg = SynthesisConfig(length_scale=lscale, noise_scale=nscale, noise_w_scale=nw, normalize_audio=True)
    sr = voice.config.sample_rate
    parts = []
    for chunk in voice.synthesize(text, syn_config=cfg):
        parts.append(chunk.audio_int16_array)
    if not parts:
        return False
    x = np.concatenate(parts).astype(np.float32)
    if len(x) < 400:
        return False
    if sr != 16000:
        n = int(len(x) * 16000 / sr)
        x = np.interp(np.linspace(0, len(x) - 1, n), np.arange(len(x)), x).astype(np.float32)
    y = np.clip(x, -32767, 32767).astype(np.int16)
    with wave.open(out_path, "wb") as w:
        w.setnchannels(1); w.setsampwidth(2); w.setframerate(16000)
        w.writeframes(y.tobytes())
    return True


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--out", default="/tmp/wake-data")
    ap.add_argument("--takes", type=int, default=5)
    ap.add_argument("--seed", type=int, default=7)
    ap.add_argument("--voices", default="", help="comma-separated subset of voices")
    a = ap.parse_args()
    rng = random.Random(a.seed)
    os.makedirs(a.out, exist_ok=True)
    want = [v.strip() for v in a.voices.split(",") if v.strip()] or list(VOICES)
    voices = {k: PiperVoice.load(VOICES[k]) for k in want}
    items = []
    counter = 0

    def emit(voice_name, text, kind):
        nonlocal counter
        counter += 1
        p = os.path.join(a.out, f"{counter:05d}.wav")
        if synth(voices[voice_name], text, rng, p):
            items.append({"path": p, "kind": kind, "voice": "piper-" + voice_name, "text": text})

    for vname in voices:
        for cls, texts in POS.items():
            for text in texts:
                for _ in range(a.takes):
                    emit(vname, text, "pos_" + cls)
        for text in HARD_NEG:
            emit(vname, text, "neg_word")
        for text in EXTRA_NEG:
            emit(vname, text, "neg_sent")
        for text in ("Эй", "Слушай", "Окей", "Ну", "Ага", "Так"):
            emit(vname, text, "neg_prefix")
    for text in load_neg_list():
        emit(rng.choice(list(voices)), text, "neg_sent")
    with open(os.path.join(a.out, "manifest.jsonl"), "w", encoding="utf-8") as f:
        for it in items:
            f.write(json.dumps(it, ensure_ascii=False) + "\n")
    from collections import Counter
    print("clips", len(items), dict(Counter(it["kind"] for it in items)), flush=True)


if __name__ == "__main__":
    main()
