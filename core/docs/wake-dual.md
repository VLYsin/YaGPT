# Локальные wake-слова Gemini и GPT

Реализовано 24.12.2026. На станции после остановки Quasar работает постоянный локальный KWS на PocketSphinx v5 + русской модели `ru-pruned-8`. Он слушает только PDM-микрофон, не отправляет окружающий звук в сеть и публикует запрос только после распознавания одного из двух слов.

## Фразы и маршрутизация

- `джемини` → событие `wake=gemini` → `POST /device/v1/turn?engine=gemini` → Gemini Live.
- `джи пи ти` → событие `wake=gpt` → `POST /device/v1/turn?engine=gpt` → официальный ChatGPT Voice bridge.
- Если движок недоступен, Core возвращает ошибку; автоматической подмены на другой движок нет.

## Файлы на станции

- `/data/opt/yagpt-kws-test/kws-dual-arm64` — модифицированный KWS, читает 6-канальный PDM с `arecord -D default -c 6`, выбирает самый сильный микрофон, после wake записывает вопрос в RAM и публикует `request.wav`.
- `/data/opt/yagpt-kws-test/keywords-dual.dict` — произношения `джемини` и `джи пи ти` из русского словаря модели.
- `/data/opt/yagpt-kws-test/keywords-dual.kws` — два keyphrase с порогом `1e-35`.
- `/data/opt/yagpt-kws-test/ru-pruned-8` — существующая русская акустическая модель.
- Контроллер запускается в `yagpt-station serve` и работает только когда Quasar не запущен; при занятом звуке/выключенном mute-разрешении KWS ждёт.

## Сборка dual-KWS

Экспериментальный исходник в публичный репозиторий не включён. Сборка ARM64 выполняется через zig cc (как в исходном эксперименте):

```sh
ZIG=/path/to/zig
$ZIG cc -target aarch64-linux-musl -static -O2 -s -DHAVE_CONFIG_H \
  -I .../pocketsphinx-src/include -I .../pocketsphinx-src/src \
  -I .../build-arm64/include -I .../build-arm64 \
  kws_assistant.c .../build-arm64/libpocketsphinx.a -lm -lpthread -o kws-dual-arm64
```

## Проверки и ограничения

- RAM: KWS ~18 МиБ RSS, arecord ~1.5 МиБ; свободной памяти на станции ~155 МиБ.
- Порог и произношение новых фраз требуют проверки на реальном голосе владельца; синтетический eSpeak не совпадает по акустике с моделью. Ложные срабатывания проверены на контрольном корпусе: 0 на негативах (старый корпус «yagpt»).
- Две фразы обрабатываются одним KWS-процессом; при wake вопрос пишется только в RAM и удаляется после ответа.
- Кнопка/ручной триггер остаются резервным путём.
