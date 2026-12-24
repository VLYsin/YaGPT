# Локальный TFLite wake-word (как в station-custom-wake-word)

`core/scripts/wake-tflite.py` — локальный распознаватель слова вызова по модели TFLite, совместимой со штатным потоковым споттером Яндекса (та же сигнатура, что использует проект [station-custom-wake-word](https://github.com/megataganrogchatgpt-lgtm/station-custom-wake-word)). Аудио не сохраняется и не уходит в сеть.

## Как устроено

- вход: WAV 16 кГц, моно, PCM16 (как присылает станция после локального VAD);
- признаки: log-mel 40 (окно 400 сэмплов = 25 мс, шаг 160 = 10 мс, NFFT 512, мел 20…8000 Гц, pre-emphasis 0.97, окно `(0.5-0.5*cos)^0.85`), два канала-копии → 80 признаков;
- модель: вход `frames` `[1,1,6,80]` и `state_0..state_6`, выходы `logits` `[1,1,6,N]` и `state_i_new`; вызов по 6 кадров, состояния переносятся между вызовами;
- решение: softmax по классам, скользящее среднее по 11 кадрам, пик выше порога; сопоставление класса с wake-kind задаётся `--map` (по умолчанию `1=gemini,2=gpt`).

## Требования

- Python 3.10+ (рекомендуется 3.11+); пакеты `numpy` и `ai-edge-litert` (см. `core/scripts/wake-tflite-requirements.txt`). TensorFlow не нужен.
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

## Ограничения

- Проверено: загрузка модели/инференс-цепочка на стороне скрипта и выбор движка в ядре (тесты Core); заводская модель не запускается из-за `LINEAR_FP16`; для проверки на реальном слове нужна совместимая модель и запись голоса.
- `wake-tflite.py` не выполняет VAD/сегментацию — получает уже обрезанный фрагмент от станции, как и Vosk-режим.
