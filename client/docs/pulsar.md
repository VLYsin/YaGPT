# Pulsar and our Go roadmap: ESPHome voice satellite + Sendspin player

**Language:** [English](#english) · [Русский](#russian)

<a id="english"></a>
## English

### What Pulsar is (analysis)

[Morvex885/pulsar](https://github.com/Morvex885/pulsar) turns a rooted Yandex Station into a local voice satellite for Home Assistant and a Music Assistant player, without Yandex cloud services. Its parts:

- **Rust satellite** (`satellite/` workspace):
  - `pulsar` daemon/controller with actor-based services, `state.conf` settings and crash reports;
  - `pulsar-esphome` — ESPHome Native API server (plaintext and Noise encryption) exposing voice assistant, audio, timers, announce and configuration to Home Assistant;
  - `pulsar-sendspin` — Sendspin player for Music Assistant via the C++ `sendspin-cpp` library and C shim;
  - `pulsar-audio` — microphone capture, Yandex VQE, wake-word and command spotters, 16 kHz stream;
  - `pulsar-media` — playback through the firmware GStreamer (Music/Announce channels) and mixer;
  - `pulsar-hw`, `pulsar-clock` — LED ring, buttons, clock display, light sensor;
  - `pulsar-zigbee` — Zigbee radio on Midi; `pulsar-bt` — A2DP/BlueALSA/AVRCP; `pulsar-update` — firmware entity.
- **Python Home Assistant integration** (`custom_components/pulsar`): panel/UI, voice profiles, skills, weather, currency, Music Assistant helpers, LLM/speaker APIs.
- **Go installer** (`installer/`): discovers stations, deploys binaries, configures autostart and keeps root.

Two protocols are central:
- **ESPHome Native API**: framed protobuf messages over TCP 6053 (Hello, DeviceInfo, ListEntities, SubscribeVoiceAssistant, VoiceAssistantRequest/Response/Audio/EventResponse/Announce; plaintext or Noise). Home Assistant runs its Assist pipeline (STT/intent/TTS) for the satellite.
- **Sendspin** (<https://github.com/Sendspin/spec>): multi-room audio protocol with Noise `KKpsk2` encryption (Sentinel PSK for unpaired connections), JSON control messages (`client/init`, `server/init`, `noise/handshake`, `server/hello`, `client/hello`, `server/activate`, `client/state`, `stream/start`, `stream/clear`, `stream/end`, time sync) and binary audio chunks (type 4: timestamp int64 BE, `send_ahead` uint32 BE, encoded audio). Player role `player@v1` advertises codecs (PCM/FLAC/Opus), buffer capacity and reports volume/output delay.

### Our Go roadmap (phased)

**Phase 1 — protocol foundations (implemented now):**
- `client/internal/esphomeapi` — dependency-free Go implementation of the ESPHome Native API framing and protobuf wire subset for the voice-assistant satellite: Hello, DeviceInfo, Ping, ListEntities, SubscribeVoiceAssistant, VoiceAssistantRequest/Response, Audio, EventResponse, Announce, Disconnect, with callbacks and tests;
- `client/cmd/station-esphome` — runnable plaintext ESPHome API server (`-listen :6053`, name/MAC/model flags) that logs voice-assistant events;
- `client/internal/sendspin` — pure-Go Sendspin primitives: Curve25519 identity load/save, Sentinel PSK and `psk_id`, JSON message envelope and typed messages (`client/hello`, `player@v1_support`, `stream/start`, time sync, etc.), binary message split, fragmentation reassembly and audio chunk parsing;
- unit tests for frames, protobuf codecs, handshake flow, identity, PSK, messages, binary chunks and fragments.

**Phase 2 — ESPHome satellite wiring:** connect the API server to station microphone capture (PDM/VAD/wake) and playback (GStreamer/ALSA), add Noise encryption for ESPHome API, Arduino/ESPHome-compatible entity set and Home Assistant validation.

**Phase 3 — Sendspin transport and player:** WebSocket transport, Noise `KKpsk2` handshake (Sentinel/pairing PSK), encrypted binary transport, clock filter, `server/activate` and `player@v1` state, stream lifecycle, PCM/FLAC decoding and output through the station player.

**Phase 4 — integration and hardware tests:** mDNS discovery, Music Assistant pairing UI, coexistence with AirPlay/bt-proxy/voice arbitration, real Station Mini 2 tests and docs.

### Status and limitations (phase 1)

- No audio is captured or played yet by `station-esphome`; it is a protocol server for development and HA connectivity experiments.
- ESPHome API is plaintext only (no Noise yet). Sendspin transport (WebSocket/Noise/clock sync) is not connected yet; only wire primitives are implemented and unit-tested.
- Nothing was installed or run on the station; all packages build and pass tests on the development PC (`go test ./...`, `CGO_ENABLED=0` ARM64 cross-build works).

<a id="russian"></a>
## Русский

### Что такое Pulsar (анализ)

[Morvex885/pulsar](https://github.com/Morvex885/pulsar) превращает станцию с root в локальный голосовой спутник Home Assistant и плеер Music Assistant без облака Яндекса. Состав:

- **Rust-сателлит** (`satellite/`):
  - демон `pulsar` (контроллер, акторы, `state.conf`, отчёты о падениях);
  - `pulsar-esphome` — сервер ESPHome Native API (plaintext/Noise): voice assistant, аудио, таймеры, announce, конфигурация для Home Assistant;
  - `pulsar-sendspin` — Sendspin-плеер Music Assistant через C++ `sendspin-cpp` и C-шим;
  - `pulsar-audio` — захват микрофона, VQE Яндекса, спотеры wake/команд, поток 16 кГц;
  - `pulsar-media` — воспроизведение через GStreamer прошивки (каналы Music/Announce) и микшер;
  - `pulsar-hw`, `pulsar-clock` — кольцо LED, кнопки, часы, датчик освещённости;
  - `pulsar-zigbee` — Zigbee на Миди; `pulsar-bt` — A2DP/BlueALSA/AVRCP; `pulsar-update` — сущность обновления прошивки.
- **Python-интеграция Home Assistant** (`custom_components/pulsar`): панель/UI, голосовые профили, навыки, погода, курсы валют, помощники Music Assistant, LLM/speaker API.
- **Go-установщик** (`installer/`): поиск станций, доставка бинарников, автозапуск, rootkeeper.

Центральные протоколы:
- **ESPHome Native API**: фреймы protobuf поверх TCP 6053 (Hello, DeviceInfo, ListEntities, SubscribeVoiceAssistant, VoiceAssistantRequest/Response/Audio/EventResponse/Announce; plaintext или Noise). Home Assistant выполняет на своей стороне Assist-конвейер (STT/интент/TTS) для спутника.
- **Sendspin** (<https://github.com/Sendspin/spec>): мультирум-протокол с Noise `KKpsk2` (Sentinel PSK для непарных соединений), JSON-сообщения управления (`client/init`, `server/init`, `noise/handshake`, `server/hello`, `client/hello`, `server/activate`, `client/state`, `stream/start`, `stream/clear`, `stream/end`, синхронизация времени) и бинарные аудио-чанки (тип 4: timestamp int64 BE, `send_ahead` uint32 BE, аудио). Роль `player@v1` заявляет кодеки (PCM/FLAC/Opus), ёмкость буфера и сообщает громкость/задержку вывода.

### Наш Go-план (поэтапно)

**Фаза 1 — протокольный фундамент (сделано сейчас):**
- `client/internal/esphomeapi` — Go-реализация без зависимостей: фрейминг ESPHome Native API и нужное подмножество protobuf для голосового спутника: Hello, DeviceInfo, Ping, ListEntities, SubscribeVoiceAssistant, VoiceAssistantRequest/Response, Audio, EventResponse, Announce, Disconnect + колбэки и тесты;
- `client/cmd/station-esphome` — запускаемый plaintext-сервер ESPHome API (`-listen :6053`, флаги имени/MAC/модели), логирует события voice assistant;
- `client/internal/sendspin` — чистые Go-примитивы Sendspin: сохранение/загрузка Curve25519-идентичности, Sentinel PSK и `psk_id`, JSON-конверт и типизированные сообщения (`client/hello`, `player@v1_support`, `stream/start`, синхронизация времени и др.), разбор бинарных сообщений, сборка фрагментов и разбор аудио-чанков;
- юнит-тесты фреймов, protobuf-кодеков, рукопожатия, идентичности, PSK, сообщений, бинарных чанков и фрагментов.

**Фаза 2 — подключение ESPHome-спутника:** связать API-сервер с захватом микрофона станции (PDM/VAD/wake) и воспроизведением (GStreamer/ALSA), добавить Noise-шифрование ESPHome API, набор сущностей и проверку в Home Assistant.

**Фаза 3 — транспорт и плеер Sendspin:** WebSocket-транспорт, Noise `KKpsk2` (Sentinel/парный PSK), шифрованный бинарный транспорт, фильтр часов, `server/activate` и состояние `player@v1`, жизненный цикл потока, декодирование PCM/FLAC и вывод через плеер станции.

**Фаза 4 — интеграция и проверка на железе:** mDNS-обнаружение, UI сопряжения Music Assistant, сосуществование с AirPlay/bt-proxy/голосовым арбитражем, реальные тесты на Станции Мини 2 и документация.

### Статус и ограничения (фаза 1)

- `station-esphome` пока не захватывает и не воспроизводит звук — это протокольный сервер для разработки и экспериментов с подключением HA.
- ESPHome API только plaintext (Noise ещё нет). Транспорт Sendspin (WebSocket/Noise/синхронизация часов) ещё не подключён; реализованы и покрыты тестами только протокольные примитивы.
- На станции ничего не устанавливалось и не запускалось; все пакеты собираются и проходят тесты на ПК (`go test ./...`, кросс-сборка ARM64 с `CGO_ENABLED=0` проходит).
