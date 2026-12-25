# Локальный TFLite wake-word (как в station-custom-wake-word)

`core/scripts/wake-tflite.py` — локальный распознаватель слова вызова по модели TFLite, совместимой со штатным потоковым споттером Яндекса (та же сигнатура, что использует проект [station-custom-wake-word](https://github.com/megataganrogchatgpt-lgtm/station-custom-wake-word)). Аудио не сохраняется и не уходит в сеть.

## Как устроено

- вход: WAV 16 кГц, моно, PCM16 (как присылает станция после локального VAD);
- признаки: log-mel 40 (окно 400 сэмплов = 25 мс, шаг 160 = 10 мс, NFFT 512, мел 20…8000 Гц, pre-emphasis 0.97, окно `(0.5-0.5*cos)^0.85`), два канала-копии → 80 признаков;
- модель: вход `frames` `[1,1,6,80]` (или `[1,1,6,40]` для одноканальных моделей) и `state_0..N`, выходы `logits` `[1,1,6,N]` и `state_i_new`; вызов по 6 кадров, состояния переносятся между вызовами;
- решение: softmax по классам, скользящее среднее (`--smooth`, по умолчанию 11 кадров), пик выше порога класса; класс 0 (`filler`) игнорируется для моделей станции; сопоставление класса с wake-kind задаётся `--map`, пороги — `--thresholds` (список по классам или одно число).

## Требования

- Python 3.10+ (рекомендуется 3.11+); пакеты `numpy`, `ai-edge-litert`, а для моделей microWakeWord — `pymicro-wakeword` (см. `core/scripts/wake-tflite-requirements.txt`). TensorFlow не нужен.
- Модель TFLite, обученная/экспортированная под движок прошивки: только стандартные операции (`CONCATENATION`, `CONV_2D`, `DEPTHWISE_CONV_2D`, `DEQUANTIZE`, `QUANTIZE`, `SOFTMAX`, `STRIDED_SLICE`, `SUM`, `TRANSPOSE`, `HARD_SWISH`, `MUL`), входы `frames/state_0..6`, выходы `logits/state_0_new..6_new`. В `station-custom-wake-word` это делает `tools/sonet_export_engine.py` + `tfl_add_metadata.py --fix-io`.
- **Важно:** заводская модель Яндекса из прошивки содержит custom op `LINEAR_FP16`, который `ai-edge-litert` не загружает. Для локального TFLite нужна своя модель (например «Сонет»/«Алиса» из station-custom-wake-word); файлы прошивки и заводские модели в репозиторий не входят.

## Запуск

```sh
python3.10 -m venv /opt/yagpt-wake && /opt/yagpt-wake/bin/pip install -r core/scripts/wake-tflite-requirements.txt
/opt/yagpt-wake/bin/python core/scripts/wake-tflite.py --serve --bind 127.0.0.1:18783 \
  --model /data/opt/wake/model.tflite --map 1=gemini,2=gpt --threshold 0.5
```

Эндпоинты: `GET /healthz`, `POST /recognize` (WAV → `{"kind":"gemini","score":0.9,"class":1}`). CLI для проверки: `wake-tflite.py model.tflite --wav test.wav`.

Пример systemd user-сервиса:

```ini
[Unit]
Description=YaGPT local TFLite wake recognizer
[Service]
ExecStart=/opt/yagpt-wake/bin/python /mnt/vm/projects/ya-chatgpt-core/scripts/wake-tflite.py --serve --bind 127.0.0.1:18783 --model /data/opt/wake/model.tflite
Restart=on-failure
[Install]
WantedBy=default.target
```

## Подключение к ядру

1. В Web UI откройте «Компоненты станции → Wake-слово», выберите движок «Локальная TFLite-модель», укажите слово и путь к модели, сохраните (или `PUT /v1/components`).
2. В окружении контейнера Core задайте `YAGPT_WAKE_TFLITE_URL` (по умолчанию `http://172.17.0.1:18783/recognize`, т.е. хост из Docker).
3. Ядро в `wakeRecognizeTarget()` выбирает TFLite-эндпоинт, когда в настройках выбран `local_tflite`; иначе используется прежний Vosk/Whisper `YAGPT_WAKE_ASR_URL`. Ответ `/recognize`: `kind` (`gemini`, `gpt`, `stop`, `snooze`, `resume`) и/или `text`; `speech-check`/`transcribe` по-прежнему идут в Vosk/Whisper.


## Модели microWakeWord (Hugging Face)

Скрипт также понимает потоковые модели формата [microWakeWord](https://github.com/kahrendt/microWakeWord) (Home Assistant / ESPHome): один вход `[1,T,40]` int8, один выход вероятности `[1,1]`, рядом с моделью лежит JSON-конфиг (`"type":"micro"`, `probability_cutoff`, `sliding_window_size`). Формат определяется автоматически по тензорам; признаки (`pymicro-features`) и инференс идут через `pymicro-wakeword`, состояние модели сбрасывается перед каждой фразой.

Проверенные модели:

- русская «Ирина» — `droman42/microwakeword-irina-ru` на Hugging Face (`irina.tflite` + `irina.json`, 60 КБ). Лицензия модели **CC BY-NC-SA 4.0**: её нельзя включать в репозиторий и релизы, скачайте её сами на ПК/сервер и укажите путь в настройках;
- `alexa`, `hey_jarvis`, `hey_mycroft`, `okay_nabu` — входят в пакет `pymicro-wakeword` (Apache-2.0), отдельно скачивать не нужно.

Запуск (одно слово модели соответствует одному событию; `--kind` или `--map 0=...` задаёт `kind` для ядра — `gemini`, `gpt`, `stop`, `snooze` или `resume`):

```sh
/tmp/wakenv/bin/python core/scripts/wake-tflite.py irina.tflite --serve --bind 127.0.0.1:18783 --kind gemini
/tmp/wakenv/bin/python core/scripts/wake-tflite.py irina.tflite --wav irina.wav --kind gemini
```

Порог берётся из JSON модели (`probability_cutoff`, у «Ирины» 0.97); `--threshold`/`WAKE_TFLITE_THRESHOLD` его переопределяет. `GET /healthz` показывает `mode: micro` и порог.

Результат проверки 2026-12-25 (синтез Piper, 16 кГц моно): «Ирина» голосом `denis` — `score 0.9961`, `kind gemini` (порог 0.97); тот же голос с паузами по краям — 0.958, женский голос — ниже порога; `alexa` на голосе `lessac` — 0.625. Это подтверждает загрузку, признаки и инференс microWakeWord-модели, но не заменяет проверку на живом голосе в комнате.

## Ограничения

- Проверено: загрузка модели/инференс-цепочка на стороне скрипта и выбор движка в ядре (тесты Core); модели microWakeWord (русская «Ирина» с Hugging Face и встроенная `alexa` из pymicro-wakeword) загружаются и дают оценку на синтезированной речи; заводская модель прошивки не запускается из-за `LINEAR_FP16`. Для реальной комнаты нужна проверка на живом голосе.
- `wake-tflite.py` не выполняет VAD/сегментацию — получает уже обрезанный фрагмент от станции, как и Vosk-режим.

## Свои слова: Гемини / Джипити / стоп / пауза / продолжи

Своя многоклассовая потоковая модель обучена по пайплайну [station-custom-wake-word](https://github.com/megataganrogchatgpt-lgtm/station-custom-wake-word) (стриминговый CNN 50k параметров, вход 6 кадров × 80 log-mel, состояния свёрток, экспорт `export_streaming` в обычный TFLite без custom op прошивки). Классы: `filler / gemini / gpt / stop / snooze / resume`.

Данные — синтез речи: Piper (`irina`, `denis`, `ruslan`, `dmitri`) и Silero (`v4_ru` — 5 голосов, `v3_1_ru` — `speaker=random`, новые дикторы), ключевые слова отдельными клипами (включая целенаправленные канонические «Гемини», «Стоп», «Пауза»), трудные негативы (похожие слова: «джип», «стопка», «пауза», «продолжение» и т.п.) и обычные фразы; аугментации: скорость/питч, громкость до −32 дБ (тихий голос/шёпот), реверберация, шум/гул/баббл, VTLP. Обучение — `wake_train.py` (адаптация `sonet_train.py`): 20 эпох + дообучение на канонических словах; для итогового сервиса выбрана объединённая модель (`soup`, среднее весов run4/run5), лежит в `core/scripts/wake-custom/model.tflite`. Инференс на ПК (`/tmp/wakenv`) без TensorFlow, ~25× реального времени; станция присылает короткий VAD-фрагмент, поэтому задержка — пауза VAD (300 мс) + сеть + инференс.

Пример запуска сервиса:

```sh
/tmp/wakenv/bin/python core/scripts/wake-tflite.py --serve --bind 172.17.0.1:18783 \
  --model /mnt/vm/projects/ya-chatgpt-core/runtime/wake-custom/model.tflite \
  --classes gemini,gpt,stop,snooze,resume \
  --map 1=gemini,2=gpt,3=stop,4=snooze,5=resume \
  --thresholds 0.5,0.55,0.5,0.4,0.7 --smooth 5
```

Проверка на отложенном синтетическом голосе (`piper-dmitri`, не участвовал в обучении) при этих порогах и сглаживании 5 кадров: recall по классам примерно 0.55–0.88 (`gemini` 0.55, `gpt` 0.69, `stop` 0.88, `snooze` 0.78, `resume` 0.82), на 111 обычных фразах — единичные ложные (1–5 на класс), на 63 трудных негативах — 0–2. На шумных фразах (SNR 5 дБ) и на реальном человеческом голосе метрики ещё не проверены; для шёпота/реального голоса нужно дообучение на записях владельца (`--init-weights`).

В станционном клиенте для TFLite-режима снижены пороги VAD (шёпот) и пауза конца фразы (300 мс); `stop` без активного будильника/таймера трактуется как остановка диалога. Модель обучена на синтетике; для устойчивости к реальному голосу/шёпоту нужна запись реальных фраз владельца и дообучение (`--init-weights`).
