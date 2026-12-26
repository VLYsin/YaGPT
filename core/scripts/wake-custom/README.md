# Свои слова вызова для YaGPT (как spotter Алисы)

Скрипты обучают потоковую TFLite-модель того же формата, что использует штатный
spotter Яндекс Станции Мини 2 (архитектура и пайплайн из
[station-custom-wake-word](https://github.com/megataganrogchatgpt-lgtm/station-custom-wake-word),
Apache-2.0): `frames [1,1,6,80]` + `state_0..6`, `logits [1,1,6,6]` + `state_i_new`.

Классы модели: `filler`, `gemini` («Гемини/Джемини»), `gpt` («Джипити»), `stop`
(«стоп/хватит/остановись»), `snooze` («пауза/отложи»), `resume` («продолжи/дальше»).
`filler` — класс 0, при инференсе игнорируется.

## Обучение

Окружение: TensorFlow CPU (`~/waketrain`), для синтеза Silero — torch CPU (`~/sileroenv`),
для Piper — `/tmp/pipervenv`.

```sh
# 1. Данные (синтез)
/tmp/pipervenv/bin/python core/scripts/wake-custom/gen_piper.py --out /tmp/wake-piper --takes 5
~/sileroenv/bin/python core/scripts/wake-custom/gen_silero.py --out /tmp/wake-silero
cat .../manifest.jsonl ... > /tmp/wake-data/manifest.jsonl  # объединить манифесты

# 2. Обучение (отложенный голос для валидации: piper-dmitri)
~/waketrain/bin/python -I core/scripts/wake-custom/wake_train.py \
  --raw /tmp/wake-data --out /tmp/wake-run --epochs 20 --steps 100 \
  --holdout-voice piper-dmitri --workers 4

# 3. Проверка и выбор порогов (clean / тихий голос / шум / фон)
/tmp/wakenv/bin/python core/scripts/wake-custom/eval_model.py /tmp/wake-run/model.tflite \
  --voice piper-dmitri --stream
```

Модель экспортируется как обычный float TFLite (без `LINEAR_FP16` прошивки) и запускается
`core/scripts/wake-tflite.py` на ПК. В репозитории лежит обученная объединённая модель
`model.tflite` (soup весов run4/run5); рабочие пороги сервиса:
`--thresholds 0.5,0.55,0.5,0.4,0.7 --smooth 5` (gemini, gpt, stop, snooze, resume).
Для прошивки Станции есть отдельный экспорт
`export_engine` в исходном `sonet_train.py` (требует `--fix-io`/metadata из сообщества).

## Запуск сервиса

```sh
/tmp/wakenv/bin/python core/scripts/wake-tflite.py --serve --bind 172.17.0.1:18783 \
  --model core/scripts/wake-custom/model.tflite \
  --classes gemini,gpt,stop,snooze,resume \
  --map 1=gemini,2=gpt,3=stop,4=snooze,5=resume \
  --thresholds 0.5,0.55,0.5,0.4,0.7 --smooth 5
```

Для проверки исходной модели на Go используйте [wake-test и verify_go.py](../../../client/docs/wake-local.md).
Изменение графа или весов требует обновления раскладки Go и новых эталонных проверок.

В ядре выбор TFLite-распознавателя: Web UI → «Компоненты станции → Слово активации» →
движок «TFLite на сервере» (или `PUT /v1/components`), `YAGPT_WAKE_TFLITE_URL`.
Станция присылает короткие VAD-фрагменты; для TFLite-режима в клиенте снижены пороги
VAD и пауза конца фразы. Модель обучена на синтетике; для реального голоса и шёпота
желательно дообучение на записях владельца (`--init-weights`).
