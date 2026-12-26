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

**Phase 1 — protocol foundations (done):**
- `client/internal/esphomeapi` — dependency-free Go ESPHome Native API framing/protobuf wire subset and voice-assistant server;
- `client/internal/sendspin` — pure-Go Sendspin identity, Sentinel PSK, JSON messages, binary framing and audio chunk parsing;
- unit tests for frames, codecs, handshake, identity, PSK, messages and fragments.

**Phase 2 — ESPHome satellite wiring and Noise (done):**
- Noise_NNpsk0 encryption in `esphomeapi` (ESPHome API encryption): frames with indicator `0x01` + big-endian uint16 length, client hello/server hello exchange, `NoiseAPIInit` prologue, PSK from a base64 32-byte key, encrypted data frames carrying uint16 message type + uint16 length inside AEAD, handshake reject on MAC failure;
- `client/internal/esphomevoice`: Voice Assistant pipeline state machine — wake trigger sends `VoiceAssistantRequest{start:true}`, microphone PCM (16 kHz mono s16le) streams as `VoiceAssistantAudio`, `STT_VAD_END` stops capture, TTS PCM from Home Assistant plays through the speaker, `TTS_END`/`RUN_END` close playback, announce is acknowledged with success=false (no local announcement TTS yet);
- `CommandAudio`: arecord/aplay defaults for 16 kHz mono s16le with configurable `-capture-cmd`/`-play-cmd`;
- `client/cmd/station-esphome` now supports plaintext and Noise (`-api-key`), audio commands and manual trigger (SIGUSR1 or `-trigger-stdin`);
- tests: Noise handshake, encrypted messages, wrong-key rejection, satellite pipeline with fake audio and a TCP API client.

**Phase 3 — Sendspin transport and player (done for PCM):** WebSocket transport, Noise `KKpsk2` handshake (Sentinel/pairing PSK via flynn/noise), encrypted JSON/binary transport with fragmentation reassembly, `server/hello`/`client/hello` player@v1 negotiation, `server/activate`, `client/state`, time sync offset estimation, `stream/start`/`clear`/`end`, PCM s16le 44.1/48 kHz audio reception; `cmd/station-sendspin` writes PCM to stdout or a file. FLAC/Opus decoding and a Sendspin server are not implemented yet.

**Phase 4 — integration and hardware tests:** mDNS discovery, Music Assistant pairing UI, local wake-word trigger for the ESPHome satellite, coexistence with AirPlay/bt-proxy, real Station Mini 2 tests.

### Status and limitations (phase 2)

The active voice session owns the audio path. Unrelated or unsolicited TTS frames
are ignored. Disconnect, cancellation and timeout release the pipeline. Text/URL
announcements are not native ESPHome playback: unsupported requests receive one
negative acknowledgement. For spoken text, see [Core announcements](../../core/docs/jarvis.md).

- ESPHome API server implements plaintext and Noise encryption for the voice-assistant subset; it was tested with our own Noise client (equivalent to aioesphomeapi flow), not yet with a real Home Assistant instance.
- `station-esphome` streams microphone PCM and plays TTS PCM through arecord/aplay commands by default; actual ALSA device names on Mini 2 and the exact HA TTS audio format need hardware validation.
- Manual trigger only (SIGUSR1 / stdin); local wake-word integration with the YaGPT station client is phase 4.
- Sendspin transport/player phase 3 works for PCM s16le 44.1/48 kHz and is tested against a local mock server; FLAC/Opus decoding, a real Music Assistant instance and local station playback are still pending.
- Nothing was installed or run on the station; all code was built and unit-tested locally (`go test ./...`, ARM64 `CGO_ENABLED=0` builds).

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

**Фаза 1 — протокольный фундамент (сделано):**
- `client/internal/esphomeapi` — Go-реализация без зависимостей: фрейминг ESPHome Native API и нужное подмножество protobuf для голосового спутника + сервер voice assistant;
- `client/internal/sendspin` — чистые Go-примитивы Sendspin: идентичность Curve25519, Sentinel PSK, JSON-сообщения, бинарный фрейминг и разбор аудио-чанков;
- юнит-тесты фреймов, кодеков, рукопожатия, идентичности, PSK, сообщений и фрагментов.

**Фаза 2 — подключение ESPHome-спутника и Noise (сделано):**
- Noise_NNpsk0-шифрование в `esphomeapi` (ESPHome API encryption): фреймы с индикатором `0x01` + uint16 длина big-endian, обмен client hello/server hello, prologue `NoiseAPIInit`, PSK из base64 32-байтного ключа, шифрованные data-фреймы с uint16 типом + uint16 длиной внутри AEAD, отклонение рукопожатия при неверном MAC;
- `client/internal/esphomevoice`: автомат Voice Assistant — триггер отправляет `VoiceAssistantRequest{start:true}`, PCM микрофона (16 кГц моно s16le) идёт как `VoiceAssistantAudio`, `STT_VAD_END` останавливает захват, TTS PCM от Home Assistant проигрывается через динамик, `TTS_END`/`RUN_END` закрывают воспроизведение, announce подтверждается success=false (локального TTS объявлений пока нет);
- `CommandAudio`: команды по умолчанию arecord/aplay для 16 кГц моно s16le с настройкой `-capture-cmd`/`-play-cmd`;
- `client/cmd/station-esphome` теперь поддерживает plaintext и Noise (`-api-key`), аудиокоманды и ручной триггер (SIGUSR1 или `-trigger-stdin`);
- тесты: Noise-рукопожатие, шифрованные сообщения, отказ при неверном ключе, конвейер спутника с фейковым аудио и TCP-клиентом.

**Фаза 3 — транспорт и плеер Sendspin (сделано для PCM):** WebSocket-транспорт, Noise `KKpsk2` (Sentinel/парный PSK через flynn/noise), шифрованный JSON/бинарный транспорт со сборкой фрагментов, `server/hello`/`client/hello` (player@v1), `server/activate`, `client/state`, оценка смещения часов, `stream/start`/`clear`/`end`, приём PCM s16le 44,1/48 кГц; `cmd/station-sendspin` пишет PCM в stdout или файл. Декодирование FLAC/Opus и Sendspin-сервер пока не реализованы.

**Фаза 4 — интеграция и проверка на железе:** mDNS-обнаружение, UI сопряжения Music Assistant, локальный wake-триггер для ESPHome-спутника, сосуществование с AirPlay/bt-proxy, реальные тесты на Станции Мини 2.

### Статус и ограничения (фаза 2)

Аудио принимает только активная голосовая сессия; посторонние кадры игнорируются.
Разрыв соединения, отмена и таймаут освобождают голосовой канал. Произвольные
текстовые и URL-объявления нативно не проигрываются: ESPHome отвечает одним
отказом, а не подтверждением воспроизведения. Для текста есть [объявления Core](../../core/docs/jarvis.md).

- Сервер ESPHome API реализует plaintext и Noise-шифрование для подмножества voice assistant; проверен своим Noise-клиентом (эквивалент потока aioesphomeapi), с реальным Home Assistant ещё не проверялся.
- `station-esphome` транслирует PCM микрофона и проигрывает TTS PCM через команды arecord/aplay по умолчанию; реальные имена ALSA-устройств на Мини 2 и точный формат TTS-аудио HA требуют проверки на железе.
- Триггер пока ручной (SIGUSR1 / stdin); интеграция с локальным wake-словом клиента YaGPT — фаза 4.
- Транспорт/плеер Sendspin (фаза 3) работает для PCM s16le 44,1/48 кГц и проверен на локальном mock-сервере; декодирование FLAC/Opus, реальный Music Assistant и воспроизведение на станции ещё не проверялись.
- На станции ничего не устанавливалось и не запускалось; весь код собран и покрыт тестами локально (`go test ./...`, ARM64-сборки с `CGO_ENABLED=0`).
