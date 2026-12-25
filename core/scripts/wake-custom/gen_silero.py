#!/usr/bin/env python3
"""Generate extra wake dataset samples with Silero TTS (v4 voices + v3.1 random speakers)."""
import argparse, json, os, random, wave
import numpy as np
import torch

SR = 16000
TTS = '/tmp/piper-voices'

POS = {
    "gemini": ["Гемини", "Джемини", "Джимини", "Жемини", "Гемини.", "Джемини!", "Геми+ни", "Гемени"],
    "gpt": ["Джипити", "Джипити.", "Джи-пи-ти", "Джи пи ти", "Джепити", "Жипити", "Джипити!", "Джипити?"],
    "stop": ["Стоп", "Стоп!", "Стоп.", "Стоп,", "Хватит", "Хватит!", "Стоп-стоп", "Остановись"],
    "snooze": ["Пауза", "Пауза.", "Пауза!", "Пауза,", "Отложи", "Отложи.", "Пауза?", "Отложи!"],
    "resume": ["Продолжи", "Продолжи.", "Продолжи!", "Продолжи,", "Продолжай", "Продолжай!", "Дальше", "Дальше."],
}
HARD_NEG = [
    "Гемма", "Гем", "Гемо", "Гемоглобин", "Геморрой", "Гермес", "Гений", "Гена", "Жена", "Жених",
    "Дженни", "Джин", "Джинсы", "Джентльмен", "Жми", "Жми на", "Жемчуг", "Джем", "Джемпер",
    "Меня", "Мнение", "Изменить", "Мини", "Миня", "Минуточку", "Геми", "Джеми", "Женечка",
    "Джип", "Джипер", "Джипси", "Джип и ты", "Гипс", "Питон", "Пицца", "Пити", "Джи", "Джига",
    "Кипит", "Кипити", "Типичный", "Пипетка", "Пинта", "Пики", "Джип-джип", "Джин и пинта",
    "Стопка", "Стопор", "Стопорный", "Стол", "Столько", "Стоп-кран", "Стопка книг", "Стоп танк",
    "Хватит сил", "Хватит ли", "Остановка", "Остановка автобуса", "Стопка тарелок",
    "Паузы", "Паузка", "Паутина", "Павел", "Паула", "Пауло", "Паутинка", "Паузы в речи", "Пау",
    "Продолжение", "Продолжительность", "Продолжительный", "Продолжать", "Продолжаться", "Продолжите",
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


def write_wav(path, x):
    x = np.clip(x, -1.0, 1.0)
    y = (x * 32767.0).astype(np.int16)
    with wave.open(path, "wb") as w:
        w.setnchannels(1); w.setsampwidth(2); w.setframerate(SR)
        w.writeframes(y.tobytes())


def resample24(x):
    sr = 24000
    n = int(len(x) * SR / sr)
    return np.interp(np.linspace(0, len(x) - 1, n), np.arange(len(x)), x).astype(np.float32)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--out', default='/tmp/wake-data-silero')
    ap.add_argument('--seed', type=int, default=11)
    a = ap.parse_args()
    rng = random.Random(a.seed)
    torch.set_num_threads(8)
    os.makedirs(a.out, exist_ok=True)
    items = []
    cnt = 0

    def emit(model, voice, text, kind):
        nonlocal cnt
        cnt += 1
        p = os.path.join(a.out, f'{cnt:05d}.wav')
        try:
            if voice == 'random':
                t = model.apply_tts(text=text, speaker='random', sample_rate=24000)
            else:
                t = model.apply_tts(text=text, speaker=voice, sample_rate=24000)
            x = resample24(t.numpy().astype(np.float32))
            write_wav(p, x)
            items.append({'path': p, 'kind': kind, 'voice': 'silero-' + voice, 'text': text})
        except Exception as e:
            print('fail', voice, text, e, flush=True)

    imp = torch.package.PackageImporter(os.path.join(TTS, 'v3_1_ru.pt'))
    m31 = imp.load_pickle('tts_models', 'model'); m31.to(torch.device('cpu'))
    for cls, texts in POS.items():
        for text in texts:
            for _ in range(8):
                emit(m31, 'random', text, 'pos_' + cls)
    for text in HARD_NEG:
        emit(m31, 'random', text, 'neg_word')
    for text in EXTRA_NEG:
        emit(m31, 'random', text, 'neg_sent')
    for text in ('Эй', 'Слушай', 'Окей', 'Ну'):
        emit(m31, 'random', text, 'neg_prefix')

    imp4 = torch.package.PackageImporter(os.path.join(TTS, 'v4_ru.pt'))
    m4 = imp4.load_pickle('tts_models', 'model'); m4.to(torch.device('cpu'))
    for voice in ['aidar', 'baya', 'kseniya', 'xenia', 'eugene']:
        for cls, texts in POS.items():
            for text in texts[:2]:
                emit(m4, voice, text, 'pos_' + cls)
        for text in EXTRA_NEG[:4]:
            emit(m4, voice, text, 'neg_sent')
    with open(os.path.join(a.out, 'manifest.jsonl'), 'w', encoding='utf-8') as f:
        for it in items:
            f.write(json.dumps(it, ensure_ascii=False) + '\n')
    from collections import Counter
    print('clips', len(items), dict(Counter(it['kind'] for it in items)), flush=True)


if __name__ == '__main__':
    main()
