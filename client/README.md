# YaGPT Client (station)

**Language:** [English](#english) · [Русский](#russian)

**Navigation:** [Root README](../README.md) · [Core (server) README](../core/README.md)

<a id="english"></a>
## English

YaGPT Client is the station side of the platform for **Yandex Station Mini 2, model YA00020** (ARM64 Linux): station daemon, clock display, buttons, wake router and station scripts.

### Contents

- [Components](#components)
- [Build](#build)
- [Station data](#station-data)
- [Русская версия](#russian)

<a id="components"></a>
### Components

- `cmd/station-client` — station daemon: HTTPS connection to the core, voice dialogue, alarms and timers, volume, radio, media, telemetry.
- `cmd/station-display` — clock display and indication (LISTENING/THINKING/SPEAKING, splash, volume).
- `cmd/station-button-input` — button reader from a local trusted pipe.
- `cmd/wake-router` — wake event routing and display phases.
- `cmd/tap-fixture-recv` — test fixture receiver for audio tap.
- `cmd/station-airplay` — Go AirPlay 2 audio receiver for the station (embeds station-airplay, packaged with the native PCM helper).
- `cmd/station-esphome` — ESPHome Native API voice satellite for Home Assistant (phase 2: plaintext/Noise, mic capture and TTS playback bridge).
- `cmd/station-sendspin` — Sendspin player@v1 client: connects to a Sendspin server (Music Assistant), outputs received PCM s16le to stdout/file (phase 3).
- `internal/wakediag` — wake diagnostics.
- `internal/spotter` — optional Go-only wake detector for the bundled model. See [configuration, offline wake-test and limitations](docs/wake-local.md). Detection is local, voice replies are not.
- `internal/esphomeapi` — ESPHome Native API framing, protobuf codec, voice-assistant server and Noise_NNpsk0 encryption (phase 2).
- `internal/esphomevoice` — Voice Assistant satellite state machine, capture/TTS playback bridge and command-based audio (phase 2).
- `internal/sendspin` — Sendspin identity, messages and binary primitives (phase 1) plus WebSocket/Noise KKpsk2 transport and player@v1 PCM client (phase 3).
- Station music playback also handles YouTube Music (`youtube_play`): audio/mp4 fetched from `*.googlevideo.com` in ≤1 MiB Range chunks with URL refresh on 403, decoded by the firmware GStreamer `qtdemux ! aacparse ! faad` pipeline.
- `station/` — init scripts and station service scripts.
- `scripts/` — station lab and service scripts.
- `btproxy/` — bt-proxy static binary, private bus config, init script and install/uninstall scripts (Bluetooth proxy for MPRIS players).

<a id="build"></a>
### Build

```sh
cd client
go test ./...
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /tmp/yagpt-station ./cmd/station-client
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /tmp/yagpt-station-display ./cmd/station-display
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /tmp/yagpt-station-button-input ./cmd/station-button-input
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /tmp/yagpt-wake-router ./cmd/wake-router
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /tmp/yagpt-station-esphome ./cmd/station-esphome
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /tmp/yagpt-station-sendspin ./cmd/station-sendspin
# AirPlay 2 receiver with the embedded PCM helper (ARM64, packaged)
VERSION=0.3.0 sh scripts/build-airplay.sh /tmp/yagpt-station-airplay
```

Local QEMU smoke results (ARM64 binaries without a real station): [docs/station-lab-smoke.md](docs/station-lab-smoke.md).

Station installation (paths, `config.json`, init script) and update steps: [Root README → Installation](../README.md#installation) · [Updating](../README.md#updating).

### AirPlay 2 receiver

`cmd/station-airplay` embeds [station-airplay](https://github.com/skrashevich/station-airplay) v0.3.0 (Apache-2.0) and works as an AirPlay 2 audio receiver for iPhone on the station network: RTSP on TCP 7000, mDNS discovery, buffered AAC-LC stereo and realtime ALAC S16 stereo over UDP/RTP with PTP, embedded ALSA PCM helper. Build it with `scripts/build-airplay.sh` (packaging appends the PCM module), copy to the station and run as root: `/data/opt/bin/yagpt-station-airplay -check`, then `/data/opt/bin/yagpt-station-airplay -data-dir /data/opt/etc/yagpt-client/airplay`. Do not run it together with quasar-bridge v0.6.0+ (its built-in AirPlay uses the same ports; our command detects quasar-bridge and refuses to start). Requirements, ports, limitations and notes: [docs/airplay.md](docs/airplay.md); licenses: [licenses/airplay/](licenses/airplay/) and [THIRD_PARTY_NOTICES.md](../THIRD_PARTY_NOTICES.md).

<a id="station-data"></a>
### Station data

Device configuration and state (`/data/opt/etc/yagpt-client/config.json` and neighbors) live only on the device and are not part of this repository.

By default, `serve` starts the wake listener when the microphone is available and the native service is not using it. It sends short VAD snippets to Core **before** activation. On an updated client, use [local detection](docs/wake-local.md) or set `"disable_wake":true` to disable automatic capture, including alarm keywords. Restart the client after editing. This is not a global microphone mute.

### Bluetooth proxy (bt-proxy)

`btproxy/` bundles the upstream bt-proxy (static ARMv7 Rust binary, CC-BY-4.0) with `bus.conf`, `S55zbtproxy` and our `install.sh`/`uninstall.sh`. It moves `bluetoothd`/`bluealsa` to a private D-Bus bus and exposes MPRIS players on the station to the stock Alice/`maind` as connected Bluetooth devices. Install on the station as root from the copied `client/btproxy/` directory: `./install.sh --yes`, then reboot; rollback: `./uninstall.sh --yes` and reboot. Requirements: root, firmware BlueZ/bluealsa stack, D-Bus. Details, verification and gotchas: [docs/bt-proxy.md](docs/bt-proxy.md); licenses: [licenses/btproxy/](licenses/btproxy/) and [THIRD_PARTY_NOTICES.md](../THIRD_PARTY_NOTICES.md).

### Home Assistant ESPHome & Sendspin foundation (phase 2)

`internal/esphomeapi` implements the ESPHome Native API framing/protobuf subset, voice-assistant server and Noise_NNpsk0 encryption (plaintext or base64 32-byte API key). `internal/esphomevoice` is the satellite pipeline: wake trigger -> VoiceAssistantRequest, microphone PCM streaming, STT_VAD_END stop, TTS PCM playback, event handling. `internal/sendspin` now includes the phase 3 WebSocket/Noise KKpsk2 transport and player@v1 PCM client (`cmd/station-sendspin`). Run the satellite: `go run ./cmd/station-esphome -listen :6053 -name yagpt-station -mac AA:BB:CC:DD:EE:FF` (add `-api-key <base64>` for Noise, `-capture-cmd`/`-play-cmd` to override arecord/aplay; trigger with SIGUSR1 or `-trigger-stdin`). Plan, analysis and limitations: [docs/pulsar.md](docs/pulsar.md).

### License

MIT License — see [LICENSE](../LICENSE). Third-party notices: [THIRD_PARTY_NOTICES.md](../THIRD_PARTY_NOTICES.md); AirPlay license copies: [licenses/airplay/](licenses/airplay/); bt-proxy license: [licenses/btproxy/](licenses/btproxy/).

### Links

- [Root README](../README.md)
- [Core README](../core/README.md)
- [Back to top](#yagpt-client-station)

---

<a id="russian"></a>
## Русский

YaGPT Client — клиентская часть платформы для **Станции Мини 2, модель YA00020** (ARM64 Linux): демон станции, дисплей часов, кнопки, wake-роутер и скрипты станции.

**Язык:** [English](#english) · [Русский](#russian)

**Навигация:** [Корневой README](../README.md) · [README ядра](../core/README.md)

### Содержание

- [Компоненты](#компоненты)
- [Сборка](#сборка)
- [Данные станции](#данные-станции)
- [English version](#english)

<a id="компоненты"></a>
### Компоненты

- `cmd/station-client` — демон станции: подключение к ядру по HTTPS, голосовой диалог, будильники и таймеры, громкость, радио, медиа, телеметрия.
- `cmd/station-display` — дисплей часов и индикация (LISTENING/THINKING/SPEAKING, splash, громкость).
- `cmd/station-button-input` — чтение кнопок из локального доверенного pipe.
- `cmd/wake-router` — маршрутизация wake-событий и фаз индикации.
- `cmd/tap-fixture-recv` — тестовый приёмник аудио-фикстуры.
- `cmd/station-airplay` — Go-приёмник AirPlay 2 для станции (встраивает station-airplay, упакован с нативным PCM-хелпером).
- `cmd/station-esphome` — голосовой спутник ESPHome Native API для Home Assistant (фаза 2: plaintext/Noise, захват микрофона и воспроизведение TTS).
- `cmd/station-sendspin` — клиент Sendspin player@v1: подключается к Sendspin-серверу (Music Assistant), выводит принятый PCM s16le в stdout/файл (фаза 3).
- `internal/wakediag` — диагностика wake-событий.
- `internal/spotter` — опциональный Go-детектор имени для комплектной модели. См. [настройку, офлайн-тест и ограничения](docs/wake-local.md). Определение имени локальное, ответы требуют подключения к Core.
- `internal/esphomeapi` — фрейминг, protobuf-кодек, сервер voice assistant и Noise_NNpsk0-шифрование ESPHome Native API (фаза 2).
- `internal/esphomevoice` — автомат голосового спутника, мост захвата/TTS и командное аудио (фаза 2).
- `internal/sendspin` — идентичность, сообщения и бинарные примитивы Sendspin (фаза 1) плюс WebSocket/Noise KKpsk2 транспорт и PCM-клиент player@v1 (фаза 3).
- Воспроизведение музыки также поддерживает YouTube Music (`youtube_play`): `audio/mp4` с `*.googlevideo.com` качается диапазонами ≤1 МиБ с обновлением URL при 403 и декодируется пайплайном прошивки `qtdemux ! aacparse ! faad`.
- `station/` — init-скрипты и служебные скрипты станции.
- `scripts/` — лабораторные и сервисные скрипты станции.
- `btproxy/` — статический бинарник bt-proxy, конфиг приватной шины, init-скрипт и скрипты install/uninstall (Bluetooth-прокси для MPRIS-плееров).

<a id="сборка"></a>
### Сборка

```sh
cd client
go test ./...
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /tmp/yagpt-station ./cmd/station-client
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /tmp/yagpt-station-display ./cmd/station-display
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /tmp/yagpt-station-button-input ./cmd/station-button-input
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /tmp/yagpt-wake-router ./cmd/wake-router
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /tmp/yagpt-station-esphome ./cmd/station-esphome
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /tmp/yagpt-station-sendspin ./cmd/station-sendspin
# AirPlay 2 receiver with the embedded PCM helper (ARM64, packaged)
VERSION=0.3.0 sh scripts/build-airplay.sh /tmp/yagpt-station-airplay
```

Результаты локального QEMU-smoke (ARM64-бинарники, без реальной станции): [docs/station-lab-smoke.md](docs/station-lab-smoke.md).

Установка станции (пути, `config.json`, init-скрипт) и шаги обновления: [Root README → Установка](../README.md#установка) · [Обновление](../README.md#обновление).

### Приёмник AirPlay 2

`cmd/station-airplay` встраивает [station-airplay](https://github.com/skrashevich/station-airplay) v0.3.0 (Apache-2.0) и работает как AirPlay 2-приёмник для iPhone в сети станции: RTSP на TCP 7000, обнаружение через mDNS, буферизованный AAC-LC stereo и realtime ALAC S16 stereo по UDP/RTP с PTP, встроенный ALSA PCM-хелпер. Сборка — `scripts/build-airplay.sh` (упаковка дописывает PCM-модуль); скопируйте на станцию и запускайте от root: `/data/opt/bin/yagpt-station-airplay -check`, затем `/data/opt/bin/yagpt-station-airplay -data-dir /data/opt/etc/yagpt-client/airplay`. Не запускайте вместе с quasar-bridge v0.6.0+ (его встроенный AirPlay использует те же порты; наша команда обнаруживает quasar-bridge и отказывается стартовать). Требования, порты, ограничения и заметки: [docs/airplay.md](docs/airplay.md); лицензии: [licenses/airplay/](licenses/airplay/) и [THIRD_PARTY_NOTICES.md](../THIRD_PARTY_NOTICES.md).

<a id="данные-станции"></a>
### Данные станции

Конфигурация и состояние устройства (`/data/opt/etc/yagpt-client/config.json` и рядом) хранятся только на станции и в репозиторий не входят.

По умолчанию `serve` запускает слушатель, если микрофон доступен и не занят штатным ПО. Короткие фрагменты речи отправляются в Core **до** активации. В обновлённом клиенте можно выбрать [локальное распознавание](docs/wake-local.md) или задать `"disable_wake":true` и перезапустить клиент, чтобы отключить фоновый захват, включая команды звонка. Это не общее отключение микрофона.

### Bluetooth-прокси (bt-proxy)

`btproxy/` содержит upstream bt-proxy (статический ARMv7 Rust-бинарник, CC-BY-4.0), `bus.conf`, `S55zbtproxy` и наши `install.sh`/`uninstall.sh`. Он переводит `bluetoothd`/`bluealsa` на приватную шину D-Bus и показывает MPRIS-плееры станции штатной Алисе/`maind` как подключённые Bluetooth-устройства. Установка на станции от root из скопированного каталога `client/btproxy/`: `./install.sh --yes`, затем перезагрузка; откат: `./uninstall.sh --yes` и перезагрузка. Требования: root, Bluetooth-стек прошивки BlueZ/bluealsa, D-Bus. Подробности, проверка и грабли: [docs/bt-proxy.md](docs/bt-proxy.md); лицензии: [licenses/btproxy/](licenses/btproxy/) и [THIRD_PARTY_NOTICES.md](../THIRD_PARTY_NOTICES.md).

### Основы Home Assistant ESPHome и Sendspin (фаза 2)

`internal/esphomeapi` реализует фрейминг/protobuf-подмножество ESPHome Native API, сервер voice assistant и Noise_NNpsk0-шифрование (plaintext или base64 ключ на 32 байта). `internal/esphomevoice` — конвейер спутника: триггер -> VoiceAssistantRequest, поток PCM микрофона, остановка по STT_VAD_END, воспроизведение TTS PCM, обработка событий. `internal/sendspin` теперь включает транспорт WebSocket/Noise KKpsk2 и PCM-клиент player@v1 (фаза 3, `cmd/station-sendspin`). Запуск спутника: `go run ./cmd/station-esphome -listen :6053 -name yagpt-station -mac AA:BB:CC:DD:EE:FF` (добавьте `-api-key <base64>` для Noise, `-capture-cmd`/`-play-cmd` для замены arecord/aplay; триггер — SIGUSR1 или `-trigger-stdin`). План, анализ и ограничения: [docs/pulsar.md](docs/pulsar.md).

### Лицензия

Лицензия MIT — см. [LICENSE](../LICENSE). Уведомления о сторонних компонентах: [THIRD_PARTY_NOTICES.md](../THIRD_PARTY_NOTICES.md); лицензии AirPlay: [licenses/airplay/](licenses/airplay/); лицензия bt-proxy: [licenses/btproxy/](licenses/btproxy/).

### Ссылки

- [Корневой README](../README.md)
- [README ядра](../core/README.md)
- [Наверх](#yagpt-client-station)
