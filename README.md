# YaGPT — Local Voice Assistant (Core + Client)

> ⚠️ **Status: work in progress (WIP).** The project is under active development: features, APIs, configuration and station behaviour may change, and some parts are not yet fully verified on real hardware. Use at your own risk.
>
> ⚠️ **Статус: проект в разработке.** Проект активно дорабатывается: функции, API, конфигурация и поведение станции могут меняться, часть возможностей ещё не проверена на реальном оборудовании. Используйте на свой риск.

**Language:** [English](#english) · [Русский](#russian) · [Статус и результаты проверки](STATUS.md)

<a id="english"></a>
## English

YaGPT turns a Yandex Station Mini 2 (model **YA00020**) into a private, self-hosted voice assistant: the station handles audio, display and buttons, while the Go core runs on your server or home PC and talks to the station over HTTPS.

### Contents

- [About the product](#about-the-product)
- [Minimal system requirements](#minimal-system-requirements)
- [Repository structure](#repository-structure)
- [Installation](#installation)
- [Core (server)](#core-server)
- [Client (station)](#client-station)
- [What's new](#whats-new)
- [Updating](#updating)
- [Optional components](#optional-components)
- [Related projects and no duplication](#related-projects-and-no-duplication)
- [Releases](#releases)
- [Donations](#donations)
- [Security](#security)
- [License](#license)
- [Русская версия](#russian)

### About the product

**Who it is for**
- people who want a voice assistant without cloud-ecosystem lock-in and without Yandex Quasar services;
- home-server owners who already use Docker, Home Assistant and local automation;
- families that need simple voice control: alarms, timers, reminders, notes, weather, radio and smart-home devices.

**What it solves**
- **Own core instead of a cloud assistant**: voice dialogue through official APIs (Gemini Live, ChatGPT Voice / OpenAI Realtime) or a local mock, with selectable models and a manual [Gemini Live connection check](core/docs/gemini-live.md).
- **Control and privacy**: the station talks to the core over HTTPS with its own certificate and device token; the admin UI/API listens only on localhost; keys, state and logs stay local and are not part of the repository.
- **Everyday scenarios**: alarms and timers with voice stop/snooze, reminders, notes, current and weekly weather (Open-Meteo / Meteosource), internet radio, Home Assistant control, music playback (local library, radio, SoundCloud, YouTube Music), AirPlay 2 audio receiver.
- **Embedded-hardware friendly**: ARM64 client, display states, physical controls and volume categories. Choose server-side Vosk/Whisper or TFLite, or explicitly enable the on-station Go wake detector.
- **Open and reproducible**: MIT license, Go + Docker, OpenAPI/Swagger and tests for core and client.

**How it works**
1. The client on the station captures audio, runs VAD and sends short speech fragments to the core.
2. The core recognises and routes the request (voice provider, alarm, note, weather, radio, Home Assistant), runs tools and returns audio or a command.
3. The client plays the answer, shows the phase on the clock display and reacts to buttons.

### Minimal system requirements

**Server (Core)**
- OS: Linux x86_64 or ARM64 with Docker Engine 20+ and Docker Compose v2 (or Go 1.26 to build from source).
- CPU: 1 vCPU; RAM: 128 MiB for the core container (configured limit); disk: ~50 MB for the Docker image plus space for `state/` and build cache.
- Network: loopback ports `18780` (admin) and `1455` (OAuth callback), LAN access to the station HTTPS port `18781` (`YAGPT_DEVICE_LISTEN`).
- Optional: PulseAudio socket for the ChatGPT browser voice bridge, provider keys (Gemini Live, OpenAI Realtime); mock mode works without keys.

**Station (Client)**
- Hardware: **Yandex Station Mini 2, model YA00020** (ARM64 Linux) — the client is made for this model.
- Runtime: Linux aarch64 with ALSA/PDM audio and `/dev/input` buttons; Go 1.26 only for cross-compiling.
- Footprint: static CGO-disabled binaries (station daemon ~7 MB); configuration, state and logs stay on the station.
- Network: HTTPS access to the core device port `18781`.
- Optional AirPlay 2 receiver: root, glibc/ALSA `default`, free TCP `7000` and UDP `319/320/5353`, mDNS multicast allowed.
- Optional bt-proxy: root, firmware BlueZ/bluealsa stack, D-Bus; static ARMv7 binary is bundled in `client/btproxy/`.
- Optional ESPHome satellite: TCP `6053`, PipeWire/PulseAudio not required; microphone/speaker via arecord/aplay or custom commands.

**Web UI**: any modern browser at `http://127.0.0.1:18780/ui/`.

### Repository structure

```
.
├── README.md
├── LICENSE
├── DONATE.md
├── THIRD_PARTY_NOTICES.md
├── core/          # server (Go 1.26, Docker, Web UI, assets)
│   ├── cmd/       # yagpt-backup, yagpt-doctor, yagpt-provision
│   ├── assets/    # Web UI, Swagger, OpenAPI
│   ├── docs/      # documentation (Russian technical notes)
│   ├── scripts/   # server scripts and checks
│   ├── vendor/    # Go dependencies
│   ├── compose.yaml
│   └── Dockerfile
└── client/        # station client (Go, ARM64)
    ├── cmd/       # station-client, station-display, station-button-input, wake-router, tap-fixture-recv, station-airplay, station-esphome, station-sendspin
    ├── internal/  # wakediag, esphomeapi, esphomevoice, sendspin
    ├── station/   # init scripts and station service scripts
    ├── scripts/   # build-airplay.sh and station lab/service scripts
    ├── btproxy/   # bt-proxy binary, bus.conf, S55zbtproxy, install/uninstall
    ├── docs/      # airplay.md, bt-proxy.md, pulsar.md
    └── licenses/  # third-party license texts (airplay, btproxy)
```

### Installation

#### Server (Core)

1. Requirements: Docker Engine 20+ and Docker Compose v2 (or Go 1.26 to run from source).
2. Clone the repository and enter the core directory:

   ```sh
   git clone https://github.com/vlabaturin/YaGPT.git
   cd YaGPT/core
   ```

3. Prepare private state directories and the admin API token (64 hex characters):

   ```sh
   mkdir -p state/secrets state/device-tls
   chmod 700 state state/secrets state/device-tls
   openssl rand -hex 32 > state/api-token
   chmod 600 state/api-token
   ```

4. Prepare the station gateway: generate the device TLS certificate/key, create `state/device.json`, and set the LAN address in `.env`. The certificate SAN must match the address used by the station:

   ```sh
   SERVER_IP=192.0.2.10   # replace with your server LAN IP
   openssl req -x509 -newkey rsa:2048 -nodes -days 3650 \
     -keyout state/device-tls/server.key -out state/device-tls/server.crt \
     -subj "/CN=YaGPT Core" -addext "subjectAltName=IP:$SERVER_IP"
   chmod 600 state/device-tls/server.key state/device-tls/server.crt
   DEVICE_TOKEN=$(openssl rand -hex 32)
   cat > state/device.json <<JSON
   {
     "id": "station-mini2",
     "token": "$DEVICE_TOKEN",
     "provider": "mock",
     "timezone": "Europe/Moscow"
   }
   JSON
   chmod 600 state/device.json
   echo "YAGPT_DEVICE_LISTEN=$SERVER_IP" >> .env
   ```

5. Start the core and verify:

   ```sh
   docker compose up -d --build
   docker compose ps
   curl -fsS http://127.0.0.1:18780/healthz
   ```

6. Open `http://127.0.0.1:18780/ui/` and sign in with the value from `state/api-token` (without the Bearer prefix). Provider keys (Gemini Live, OpenAI Realtime, SoundCloud, Home Assistant) are configured in the UI or in `state/secrets/`; without a key the mock provider works.

#### Client (station, Yandex Station Mini 2 YA00020)

1. Build the ARM64 binaries on the development PC (Go 1.26):

   ```sh
   cd YaGPT/client
   for c in station-client station-display station-button-input wake-router; do
     GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /tmp/yagpt-$c ./cmd/$c
   done
   ```

2. Copy the binaries to `/data/opt/bin/` (for example `yagpt-station`, `yagpt-station-display`, `yagpt-station-button-input`, `yagpt-wake-router`, mode 0755) and place `client/station/control.sh` as `/data/opt/etc/yagpt-client/control` (0755).
3. Create `/data/opt/etc/yagpt-client/config.json` (mode 0600), copy the core certificate `state/device-tls/server.crt` to `/data/opt/etc/yagpt-client/server.crt` (0600), and use the same ID and device token as in `state/device.json`:

   ```json
   {
     "server": "https://192.0.2.10:18781",
     "id": "station-mini2",
     "token": "<same 64-hex device token>",
     "certificate": "/data/opt/etc/yagpt-client/server.crt",
     "state_dir": "/data/opt/etc/yagpt-client/state"
   }
   ```

4. (Optional) install `client/station/S99zyagpt` as `/etc/init.d/S99zyagpt` (remount rootfs read-write for the copy, then back to read-only).
5. Start and verify the service:

   ```sh
   /data/opt/etc/yagpt-client/control start
   /data/opt/etc/yagpt-client/control status
   /data/opt/bin/yagpt-station status
   /data/opt/bin/yagpt-station doctor
   ```

6. Optional AirPlay 2 receiver: `VERSION=0.3.0 sh scripts/build-airplay.sh /tmp/yagpt-station-airplay`; copy to `/data/opt/bin/yagpt-station-airplay` and run `-check` first. See [client/docs/airplay.md](client/docs/airplay.md).
7. Optional Bluetooth proxy: copy `client/btproxy/` to the station, run `./install.sh --yes` as root and reboot. See [client/docs/bt-proxy.md](client/docs/bt-proxy.md).
8. Optional ESPHome voice satellite: `go build -o /tmp/yagpt-station-esphome ./cmd/station-esphome`; run `-listen :6053 -name yagpt-station -mac AA:BB:CC:DD:EE:FF` (add `-api-key <base64>` for Noise; trigger with SIGUSR1 or `-trigger-stdin`). Optional Sendspin player: `go build -o /tmp/yagpt-station-sendspin ./cmd/station-sendspin` (PCM phase 3). See [client/docs/pulsar.md](client/docs/pulsar.md).
9. Optional offline station bundle helper: `go build -o /tmp/yagpt-provision ./cmd/yagpt-provision` and `prepare`/`check` — see `core/docs/provisioning.md`.

### Core (server)

Docker image based on Alpine, two listeners: admin HTTP on `127.0.0.1:18780` and device HTTPS on `${YAGPT_DEVICE_LISTEN}:18781`. Main features: provider routing (Gemini Live, OpenAI Realtime / browser bridge, mock), alarms/timers/reminders/notes/stopwatch, weather (Open-Meteo, Meteosource), radio catalog, SoundCloud API, YouTube Music (search + stream URL), Home Assistant control, browser/Realtime voice, station jobs and dialog sessions.

More: [core/README.md](core/README.md) and [core/docs/](core/docs/).

### Client (station)

Station daemon (`station-client`), clock display (`station-display`), button input, wake router, Go AirPlay 2 receiver, ESPHome satellite, bt-proxy files and station scripts. Binary builds: `go test ./...` and `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build ...`.

More: [client/README.md](client/README.md).

### What's new

**Server (Core)**
- Voice providers: server-side Gemini Live API (WebSocket, model selection, connection check without audio), ChatGPT Voice through the official Realtime API or browser bridge; mock provider; local Whisper/Piper/TTS removed (~48 MB image).
- Tools and scenarios: alarms, timers, reminders, notes, stopwatch, weather (today/week, Meteosource key), radio, music control (now playing, repeat, shuffle, like), SoundCloud, YouTube Music (phrases like «включи на ютубе …»), Home Assistant lights/switches/media players.
- Wake/speech: [server mode](core/docs/wake-server.md) sends short speech fragments to Core before detection; optional [Go mode](client/docs/wake-local.md) detects the name on the station. A triggered question still goes to Core and the selected voice provider.
- Protocol and security: authenticated HTTPS device API, jobs/long polling, streaming turn, dialog sessions, localhost-only admin API, security headers/CSP, login rate limit, gzip static cache, 128 MiB memory limit.
- ChatGPT subscription OAuth (PKCE, `/v1/models`, `/v1/responses`) and a responsive Web UI with model selection. The connection check does not measure remaining quota.
- Component settings API/UI (`/v1/components`): AirPlay, bt-proxy, ESPHome, Sendspin and wake engine (server Vosk or server TFLite), with ESPHome API key and Sendspin PSK stored in `state/secrets/`.

**Client (station)**
- Station daemon: HTTPS, local voice-activity detection and one addressed question. After a name alone it waits up to six seconds for a question. The wake client does not replay a failed turn or start listening for another question after a reply.
- Display/buttons/volume: clock, LISTENING/THINKING/SPEAKING phases, splash, volume categories (music/alarm/speech/timer), monotonic alarm ramp, physical buttons.
- Alarms/timers/reminders, GStreamer media/radio/SoundCloud/YouTube (AAC/MP4 via qtdemux+faad, googlevideo Range chunks with URL refresh), Spotifyd on demand, Ed25519-signed updates and doctor.
- AirPlay 2 receiver: embedded station-airplay v0.3.0 (RTSP/mDNS/PTP, AAC-LC, ALAC realtime, ALSA PCM helper), packaged as `yagpt-station-airplay`; refuses to run next to quasar-bridge.
- bt-proxy: static ARMv7 binary, bus.conf, S55zbtproxy, install/uninstall scripts for exposing MPRIS players to Alice as Bluetooth sources.
- ESPHome voice satellite (phase 2): plaintext/Noise_NNpsk0 API server, pipeline state machine, microphone PCM streaming and TTS playback via Configurable commands.
- Sendspin player (phase 3, PCM): identity, Sentinel PSK, WebSocket/Noise KKpsk2 transport, player@v1 state, time sync and PCM audio reception (`cmd/station-sendspin`); FLAC/Opus decoding is next.

### Updating

**[Core 0.23.0 + client 0.9.0](https://github.com/vlabaturin/YaGPT/releases/tag/v0.23.0).**
Update Core and the host-side wake scripts first; the station is a separate install.
A voice turn needs explicit `execute=true` for tools. Per-announcement volume and
wake modes require the new client. The TFLite model and thresholds are unchanged;
see [measured limits](STATUS.md).

#### Server (Core)
1. Back up `state/` and remember the current image tag.
2. Pull and test: `cd YaGPT && git pull && cd core && go test ./...`.
3. Rebuild and restart: `docker compose up -d --build --no-deps core`, verify `/healthz`.
4. Rollback: run the previous verified image with an override (`docker compose -f compose.yaml -f rollback.yaml up -d --no-build --pull never core`); do not downgrade over incompatible state.

#### Client (station)
1. Rebuild the ARM64 binaries (AirPlay: `scripts/build-airplay.sh`).
2. Signed update: `yagpt-station update-verify --file new --manifest manifest.json --pubkey pub.key`, then `update-apply ... --target /data/opt/bin/yagpt-station`; rollback via `update-rollback`.
3. Manual: `control stop`, copy new binary, copy old to `.prev`, `install -m 755`, `control start`, `control status`, `yagpt-station doctor`.
4. Client updates do not touch `config.json`, `state`, certificates or stock firmware; stop only the YaGPT service and do not touch Quasar/Alice.

### Optional components

- **AirPlay 2 receiver** (`cmd/station-airplay`, `client/scripts/build-airplay.sh`): standalone for YaGPT/Quasar-disabled setups. quasar-bridge v0.6.0+ already embeds the same receiver with Alice voice commands — do not run both (same TCP 7000 / UDP 319/320 ports). The command detects a running `quasar-bridge`/`station-airplay` and refuses to start. Details: [client/docs/airplay.md](client/docs/airplay.md).
- **bt-proxy** (`client/btproxy/`): makes MPRIS players look like connected Bluetooth phones to stock Alice/maind via a private D-Bus bus and virtual BlueZ devices. Install: `./install.sh --yes` on the station, reboot; rollback: `./uninstall.sh --yes`. Details: [client/docs/bt-proxy.md](client/docs/bt-proxy.md).
- **Wake word**: [server TFLite](core/docs/wake-tflite.md) uses `YAGPT_WAKE_TFLITE_URL`; the UI selects a server, checks readiness and sets a minimum name score, not a model file. For optional [on-station detection](client/docs/wake-local.md), use `local_wake_model` in the client config. Verify the bundled model first with `wake-test`. Set `"disable_wake":true` in the updated client's config to stop automatic listening, including alarm keywords. This is not a hardware mute.
- **Home Assistant ESPHome / Music Assistant** (`internal/esphomeapi`, `internal/esphomevoice`, `internal/sendspin`, `cmd/station-esphome`): Go foundations for an ESPHome voice satellite (phase 2: plaintext/Noise, audio bridge) and Music Assistant Sendspin player (PCM transport and playback tested against a mock server; no FLAC/Opus decoding yet). Details, roadmap and limits: [client/docs/pulsar.md](client/docs/pulsar.md).

### Related projects and no duplication

- **[Quasar Bridge](https://github.com/skrashevich/quasar-bridge)** (Apache-2.0, Go) — hybrid bridge keeping Yandex Alice voice and routing to your LLM/Home Assistant. Since v0.6.0 it embeds an AirPlay receiver (`station-airplay` v0.3.0) with PCM player, realtime ALAC and Alice voice commands. Do not run our standalone `station-airplay` with it: same ports; our command refuses when it detects `quasar-bridge`.
- **[Alisa-ChatGPT-voice-assistant](https://github.com/rison1337/Alisa-ChatGPT-voice-assistant)** — ChatGPT Voice via ChatGPT account without API key: native mode on the station (Mini 2/3, Lite 1/2, Station 2) or browser bridge on a Linux PC; Free/Plus verified by its authors. Uses stock Quasar; do not combine with our voice stack on the same microphone.
- **[station-custom-wake-word](https://github.com/megataganrogchatgpt-lgtm/station-custom-wake-word)** (Apache-2.0) — trains a native TFLite wake-word model for the stock Mini 2 engine (“Сонет” + “Алиса”). Our server-side Vosk/Whisper wake is for standalone YaGPT with Quasar disabled; choose one.
- Recipes: [LLM / ChatGPT Web](https://hackalice.me/recipes/llm/#chatgpt-web), [AirPlay](https://hackalice.me/recipes/airplay/), [bt-proxy](https://hackalice.me/recipes/bt-proxy/). Detailed comparison: [core/docs/realtime-voice.md](core/docs/realtime-voice.md), [core/docs/wake-server.md](core/docs/wake-server.md), [client/docs/airplay.md](client/docs/airplay.md).

### Releases

Prebuilt artifacts are attached to [GitHub Releases](https://github.com/vlabaturin/YaGPT/releases/latest): Core server binaries (`linux-amd64`, `linux-arm64`) and the ARM64 station client bundle (station daemon/display/buttons/wake-router, ESPHome satellite, packaged AirPlay receiver) with `SHA256SUMS.txt`. Use the source archives or Docker build from `core/` if you prefer.

### Donations

YaGPT is free and open-source (MIT). Donations are voluntary and help cover development time, home-server costs and provider quotas.
- Crypto via **xRocket Pay**: open-amount invoice, minimum **1 USDT**, no expiry — <https://t.me/xrocket?start=inv_Rn6wyWlTQZn4oxO>
- Details: [DONATE.md](DONATE.md).

### Security

- Admin API listens only on `127.0.0.1`; do not expose it to the internet. Device HTTPS uses its own certificate and token.
- Keys, tokens, accounts/sessions, station state and logs stay local and are not published; documentation uses placeholders.
- The station client validates the core certificate, blocks redirects and never proxies admin requests to the LAN.

### License

This project is released under the **MIT License** (free and open source). See [LICENSE](LICENSE) for the full text. Third-party code, binaries, protocol specifications and services are listed in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

### Links

- [Core README](core/README.md)
- [Client README](client/README.md)
- [Documentation](core/docs/)
- [AirPlay](client/docs/airplay.md)
- [bt-proxy](client/docs/bt-proxy.md)
- [Pulsar / ESPHome / Sendspin roadmap](client/docs/pulsar.md)
- [Third-party notices](THIRD_PARTY_NOTICES.md)
- [Back to top](#yagpt--local-voice-assistant-core--client)

---

---

<a id="russian"></a>
## Русский

YaGPT превращает колонку Яндекс Станция Мини 2 (модель **YA00020**) в приватного голосового ассистента на вашем оборудовании: станция отвечает за звук, дисплей и кнопки, а ядро на Go работает на вашем сервере или домашнем ПК и общается со станцией по HTTPS.

### Содержание

- [О продукте](#о-продукте)
- [Минимальные системные требования](#минимальные-системные-требования)
- [Структура репозитория](#структура-репозитория)
- [Установка](#установка)
- [Ядро (сервер)](#ядро-сервер)
- [Клиент (станция)](#клиент-станция)
- [Что нового](#что-нового)
- [Обновление](#обновление)
- [Опциональные компоненты](#опциональные-компоненты)
- [Смежные проекты и отсутствие дублирования](#смежные-проекты-и-отсутствие-дублирования)
- [Релизы](#релизы)
- [Донаты](#донаты)
- [Безопасность](#безопасность)
- [Лицензия](#лицензия)
- [English version](#english)

### О продукте

**Для кого**
- для тех, кому нужен голосовой ассистент без привязки к облачной экосистеме и без сервисов Яндекс Quasar;
- для владельцев домашних серверов, которые уже используют Docker, Home Assistant и локальную автоматизацию;
- для семьи, которой нужно простое голосовое управление: будильники, таймеры, напоминания, заметки, погода, радио и умный дом.

**Какие задачи решает**
- **Своё ядро вместо облачного ассистента**: голосовой диалог через официальные API (Gemini Live, ChatGPT Voice / OpenAI Realtime) или локальный mock, с выбором моделей и ручной [проверкой подключения к Gemini Live](core/docs/gemini-live.md).
- **Контроль и приватность**: станция общается с ядром по HTTPS с отдельным сертификатом и токеном устройства; административный UI/API слушает только localhost; ключи, состояние и логи остаются локально и не входят в репозиторий.
- **Повседневные сценарии**: будильники и таймеры с голосовыми «стоп» и «пауза», напоминания, заметки, погода на сегодня и неделю (Open-Meteo / Meteosource), интернет-радио, управление Home Assistant, воспроизведение музыки (локальная медиатека, радио, SoundCloud, YouTube Music), приёмник AirPlay 2.
- **Работа на встраиваемом железе**: ARM64-клиент, индикация состояний на часах, кнопки и категории громкости. Для слова активации доступны серверные Vosk/Whisper и TFLite либо отдельный Go-детектор на станции.
- **Открытость и воспроизводимость**: лицензия MIT, Go + Docker, OpenAPI/Swagger и тесты ядра и клиента.

**Как это работает**
1. Клиент на станции захватывает звук, применяет VAD и отправляет короткие речевые фрагменты в ядро.
2. Ядро распознаёт запрос и выбирает действие (голосовой провайдер, будильник, заметка, погода, радио, Home Assistant), выполняет инструмент и возвращает аудио или команду.
3. Клиент воспроизводит ответ, показывает фазу на дисплее часов и реагирует на кнопки.

### Минимальные системные требования

**Сервер (ядро)**
- ОС: Linux x86_64 или ARM64 с Docker Engine 20+ и Docker Compose v2 (или Go 1.26 для сборки из исходников).
- Процессор: 1 vCPU; память: 128 МиБ для контейнера ядра (лимит в конфигурации); диск: ~50 МБ под Docker-образ плюс место под `state/` и кэш сборки.
- Сеть: loopback-порты `18780` (админ-API) и `1455` (OAuth callback), доступ из LAN к HTTPS-порту станции `18781` (`YAGPT_DEVICE_LISTEN`).
- Опционально: сокет PulseAudio для браузерного голосового моста ChatGPT и ключи провайдеров (Gemini Live, OpenAI Realtime); mock-режим работает без ключей.

**Станция (клиент)**
- Железо: **Яндекс Станция Мини 2, модель YA00020** (ARM64 Linux) — клиент сделан для этой модели.
- Среда: Linux aarch64 с аудио ALSA/PDM и кнопками `/dev/input`; Go 1.26 нужен только для кросс-компиляции.
- Занимаемое место: статические бинарники без CGO (демон станции ~7 МБ); конфигурация, состояние и логи хранятся на станции.
- Сеть: HTTPS-доступ к порту устройства в ядре `18781`.
- Опционально AirPlay 2: root, glibc/ALSA `default`, свободные TCP `7000` и UDP `319/320/5353`, разрешён multicast mDNS.
- Опционально bt-proxy: root, Bluetooth-стек прошивки BlueZ/bluealsa, D-Bus; статический ARMv7-бинарник лежит в `client/btproxy/`.
- Опционально ESPHome-спутник: TCP `6053`; микрофон/динамик через arecord/aplay или свои команды.

**Web UI**: любой современный браузер по адресу `http://127.0.0.1:18780/ui/`.

### Структура репозитория

```
.
├── README.md
├── LICENSE
├── DONATE.md
├── THIRD_PARTY_NOTICES.md
├── core/          # ядро (Go 1.26, Docker, Web UI, assets)
│   ├── cmd/       # yagpt-backup, yagpt-doctor, yagpt-provision
│   ├── assets/    # Web UI, Swagger, OpenAPI
│   ├── docs/      # документация (технические заметки на русском)
│   ├── scripts/   # серверные скрипты и проверки
│   ├── vendor/    # зависимости Go
│   ├── compose.yaml
│   └── Dockerfile
└── client/        # клиент станции (Go, ARM64)
    ├── cmd/       # station-client, station-display, station-button-input, wake-router, tap-fixture-recv, station-airplay, station-esphome, station-sendspin
    ├── internal/  # wakediag, esphomeapi, esphomevoice, sendspin
    ├── station/   # init-скрипты и служебные скрипты станции
    ├── scripts/   # build-airplay.sh и лабораторные/сервисные скрипты
    ├── btproxy/   # бинарник bt-proxy, bus.conf, S55zbtproxy, install/uninstall
    ├── docs/      # airplay.md, bt-proxy.md, pulsar.md
    └── licenses/  # тексты лицензий сторонних компонентов (airplay, btproxy)
```

### Установка

#### Сервер (ядро)

1. Требования: Docker Engine 20+ и Docker Compose v2 (или Go 1.26 для запуска из исходников).
2. Клонируйте репозиторий и перейдите в каталог ядра:

   ```sh
   git clone https://github.com/vlabaturin/YaGPT.git
   cd YaGPT/core
   ```

3. Подготовьте приватные каталоги состояния и административный токен API (64 hex-символа):

   ```sh
   mkdir -p state/secrets state/device-tls
   chmod 700 state state/secrets state/device-tls
   openssl rand -hex 32 > state/api-token
   chmod 600 state/api-token
   ```

4. Подготовьте шлюз станции: сгенерируйте TLS-сертификат и ключ, создайте `state/device.json` и укажите LAN-адрес в `.env`. SAN сертификата должен совпадать с адресом, по которому подключается станция:

   ```sh
   SERVER_IP=192.0.2.10   # замените на LAN-IP вашего сервера
   openssl req -x509 -newkey rsa:2048 -nodes -days 3650 \
     -keyout state/device-tls/server.key -out state/device-tls/server.crt \
     -subj "/CN=YaGPT Core" -addext "subjectAltName=IP:$SERVER_IP"
   chmod 600 state/device-tls/server.key state/device-tls/server.crt
   DEVICE_TOKEN=$(openssl rand -hex 32)
   cat > state/device.json <<JSON
   {
     "id": "station-mini2",
     "token": "$DEVICE_TOKEN",
     "provider": "mock",
     "timezone": "Europe/Moscow"
   }
   JSON
   chmod 600 state/device.json
   echo "YAGPT_DEVICE_LISTEN=$SERVER_IP" >> .env
   ```

5. Запустите ядро и проверьте:

   ```sh
   docker compose up -d --build
   docker compose ps
   curl -fsS http://127.0.0.1:18780/healthz
   ```

6. Откройте `http://127.0.0.1:18780/ui/` и войдите значением из `state/api-token` (без префикса Bearer). Ключи провайдеров (Gemini Live, OpenAI Realtime, SoundCloud, Home Assistant) задаются в UI или в `state/secrets/`; без ключа работает mock-провайдер.

#### Клиент (станция, Станция Мини 2 YA00020)

1. Соберите ARM64-бинарники на ПК разработчика (Go 1.26):

   ```sh
   cd YaGPT/client
   for c in station-client station-display station-button-input wake-router; do
     GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /tmp/yagpt-$c ./cmd/$c
   done
   ```

2. Скопируйте бинарники на станцию в `/data/opt/bin/` (например `yagpt-station`, `yagpt-station-display`, `yagpt-station-button-input`, `yagpt-wake-router`, режим 0755) и положите `client/station/control.sh` как `/data/opt/etc/yagpt-client/control` (0755).
3. Создайте `/data/opt/etc/yagpt-client/config.json` (0600), скопируйте сертификат ядра `state/device-tls/server.crt` в `/data/opt/etc/yagpt-client/server.crt` (0600) и используйте тот же ID и токен устройства, что и в `state/device.json`:

   ```json
   {
     "server": "https://192.0.2.10:18781",
     "id": "station-mini2",
     "token": "<тот же 64-hex токен устройства>",
     "certificate": "/data/opt/etc/yagpt-client/server.crt",
     "state_dir": "/data/opt/etc/yagpt-client/state"
   }
   ```

4. (Опционально) установите `client/station/S99zyagpt` как `/etc/init.d/S99zyagpt` (при копировании временно перемонтируйте rootfs в rw, затем верните ro).
5. Запустите и проверьте службу:

   ```sh
   /data/opt/etc/yagpt-client/control start
   /data/opt/etc/yagpt-client/control status
   /data/opt/bin/yagpt-station status
   /data/opt/bin/yagpt-station doctor
   ```

6. Опционально приёмник AirPlay 2: `VERSION=0.3.0 sh scripts/build-airplay.sh /tmp/yagpt-station-airplay`; скопируйте в `/data/opt/bin/yagpt-station-airplay` и сначала выполните `-check`. См. [client/docs/airplay.md](client/docs/airplay.md).
7. Опционально Bluetooth-прокси: скопируйте `client/btproxy/` на станцию, выполните `./install.sh --yes` от root и перезагрузитесь. См. [client/docs/bt-proxy.md](client/docs/bt-proxy.md).
8. Опционально ESPHome-спутник: `go build -o /tmp/yagpt-station-esphome ./cmd/station-esphome`; запуск `-listen :6053 -name yagpt-station -mac AA:BB:CC:DD:EE:FF` (добавьте `-api-key <base64>` для Noise; триггер — SIGUSR1 или `-trigger-stdin`). Опционально Sendspin-плеер: `go build -o /tmp/yagpt-station-sendspin ./cmd/station-sendspin` (PCM, фаза 3). См. [client/docs/pulsar.md](client/docs/pulsar.md).
9. Опционально офлайн-комплект станции: `go build -o /tmp/yagpt-provision ./cmd/yagpt-provision` и `prepare`/`check` — см. `core/docs/provisioning.md`.

### Ядро (сервер)

Docker-образ на Alpine, два слушателя: административный HTTP на `127.0.0.1:18780` и HTTPS устройства на `${YAGPT_DEVICE_LISTEN}:18781`. Основные возможности: маршрутизация провайдеров (Gemini Live, OpenAI Realtime / браузерный мост, mock), будильники/таймеры/напоминания/заметки/секундомер, погода (Open-Meteo, Meteosource), каталог радио, SoundCloud API, YouTube Music (поиск + URL потока), управление Home Assistant, голос через Realtime/браузер, задания станции и диалоговые сессии.

Подробнее: [core/README.md](core/README.md) и [core/docs/](core/docs/).

### Клиент (станция)

Демон станции (`station-client`), дисплей часов (`station-display`), кнопки, wake-роутер, Go-приёмник AirPlay 2, ESPHome-спутник, файлы bt-proxy и скрипты станции. Сборка: `go test ./...` и `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build ...`.

Подробнее: [client/README.md](client/README.md).

### Что нового

**Сервер (ядро)**
- Голосовые провайдеры: серверный Gemini Live API (WebSocket, выбор модели, проверка подключения без аудио), ChatGPT Voice через официальный Realtime API или браузерный мост; mock-провайдер; локальные Whisper/Piper/TTS удалены (~48 МБ образ).
- Инструменты и сценарии: будильники, таймеры, напоминания, заметки, секундомер, погода (сегодня/неделя, ключ Meteosource), радио, управление музыкой (что играет, повтор, перемешивание, лайк), SoundCloud, YouTube Music (фразы «включи на ютубе …»), Home Assistant (свет, розетки, медиаплееры).
- Распознавание имени: [серверный режим](core/docs/wake-server.md) передаёт короткие речевые фрагменты в Core до активации, [режим Go](client/docs/wake-local.md) ищет имя на станции. Сам вопрос после активации по-прежнему уходит в Core и голосовому провайдеру.
- Протокол и безопасность: аутентифицированный HTTPS-API устройства, очередь заданий/long polling, потоковый ход, диалоговые сессии, админ-API только localhost, security-заголовки/CSP, лимит входа, gzip-кэш статики, лимит памяти 128 МиБ.
- OAuth-подписка ChatGPT (PKCE, `/v1/models`, `/v1/responses`) и адаптивный Web UI с выбором моделей. Проверка подключения не измеряет остаток квоты.
- Настройки компонентов API/UI (`/v1/components`): AirPlay, bt-proxy, ESPHome, Sendspin и wake-движок (серверный Vosk или TFLite); ключ ESPHome API и PSK Sendspin хранятся в `state/secrets/`.

**Клиент (станция)**
- Демон станции: HTTPS, локальный детектор речи, один вопрос по обращению. После отдельного имени ждёт вопрос до шести секунд. Не повторяет прерванный запрос и не открывает новое окно диалога после ответа.
- Дисплей/кнопки/громкость: часы, фазы LISTENING/THINKING/SPEAKING, splash, категории громкости (музыка/будильник/речь/таймер), плавный будильник, физические кнопки.
- Будильники/таймеры/напоминания, медиа/радио/SoundCloud/YouTube через GStreamer (AAC/MP4 через qtdemux+faad, диапазоны googlevideo с обновлением URL), Spotifyd по требованию, подписанные Ed25519 обновления и doctor.
- Приёмник AirPlay 2: встроенный station-airplay v0.3.0 (RTSP/mDNS/PTP, AAC-LC, realtime ALAC, ALSA PCM-хелпер), упакованный как `yagpt-station-airplay`; отказывается работать рядом с quasar-bridge.
- bt-proxy: статический ARMv7-бинарник, bus.conf, S55zbtproxy, скрипты установки/удаления — MPRIS-плееры выглядят для Алисы как Bluetooth-источники.
- ESPHome-спутник (фаза 2): сервер plaintext/Noise_NNpsk0, конвейер спутника, поток PCM микрофона и воспроизведение TTS настраиваемыми командами.
- Sendspin-плеер (фаза 3, PCM): идентичность, Sentinel PSK, транспорт WebSocket/Noise KKpsk2, состояние player@v1, синхронизация времени и приём PCM (`cmd/station-sendspin`); декодирование FLAC/Opus — дальше.

### Обновление

**[Core 0.23.0 + клиент 0.9.0](https://github.com/vlabaturin/YaGPT/releases/tag/v0.23.0).**
Сначала обновите Core и скрипты распознавания на хосте. Колонка обновляется
отдельно. Для голосовых инструментов теперь нужен явный `execute=true`, для
разовой громкости и режимов распознавания — новый клиент. Модель и пороги TFLite
не менялись, см. [результаты испытаний и ограничения](STATUS.md).

#### Сервер (ядро)
1. Сделайте резервную копию `state/` и запомните текущий тег образа.
2. Получите и проверьте: `cd YaGPT && git pull && cd core && go test ./...`.
3. Пересоберите и перезапустите: `docker compose up -d --build --no-deps core`, проверьте `/healthz`.
4. Откат: запустите предыдущий проверенный образ через override (`docker compose -f compose.yaml -f rollback.yaml up -d --no-build --pull never core`); не понижайте версию поверх несовместимого состояния.

#### Клиент (станция)
1. Пересоберите ARM64-бинарники (AirPlay: `scripts/build-airplay.sh`).
2. Подписанное обновление: `yagpt-station update-verify --file new --manifest manifest.json --pubkey pub.key`, затем `update-apply ... --target /data/opt/bin/yagpt-station`; откат — `update-rollback`.
3. Вручную: `control stop`, копия нового бинарника, старый в `.prev`, `install -m 755`, `control start`, `control status`, `yagpt-station doctor`.
4. Обновление клиента не меняет `config.json`, `state`, сертификаты и штатную прошивку; останавливайте только службу YaGPT и не трогайте Quasar/Алису.

### Опциональные компоненты

- **Приёмник AirPlay 2** (`cmd/station-airplay`, `client/scripts/build-airplay.sh`): для автономного YaGPT/отключённого Quasar. В quasar-bridge v0.6.0+ уже встроен тот же приёмник с голосовыми командами Алисы — не запускайте оба (те же порты TCP 7000 / UDP 319/320). Команда обнаруживает работающий `quasar-bridge`/`station-airplay` и отказывается стартовать. Подробности: [client/docs/airplay.md](client/docs/airplay.md).
- **bt-proxy** (`client/btproxy/`): показывает MPRIS-плееры как подключённые Bluetooth-телефоны штатной Алисе/maind через приватную шину D-Bus и виртуальные устройства BlueZ. Установка: `./install.sh --yes` на станции и перезагрузка; откат: `./uninstall.sh --yes`. Подробности: [client/docs/bt-proxy.md](client/docs/bt-proxy.md).
- **Слово активации**: [серверный TFLite](core/docs/wake-tflite.md) использует `YAGPT_WAKE_TFLITE_URL`. В UI можно выбрать серверный движок, проверить его и задать порог, но не заменить файл модели. Для [локальной проверки имени на станции](client/docs/wake-local.md) есть `local_wake_model` в конфиге клиента и офлайн-тест `wake-test`. Чтобы отключить фоновое прослушивание (включая команды звонка), задайте `"disable_wake":true` в конфиге обновлённого клиента. Это не аппаратный mute.
- **Home Assistant ESPHome / Music Assistant** (`internal/esphomeapi`, `internal/esphomevoice`, `internal/sendspin`, `cmd/station-esphome`): Go-основы для ESPHome-спутника (фаза 2: plaintext/Noise, аудиомост) и Sendspin-плеера Music Assistant (передача и воспроизведение PCM проверены с имитатором сервера; декодирования FLAC/Opus пока нет). Подробности, план и ограничения: [client/docs/pulsar.md](client/docs/pulsar.md).

### Смежные проекты и отсутствие дублирования

- **[Quasar Bridge](https://github.com/skrashevich/quasar-bridge)** (Apache-2.0, Go) — гибридный мост: оставляет голос Алисы и маршрутизирует запросы в вашу LLM/Home Assistant. С v0.6.0 встраивает AirPlay-приёмник (`station-airplay` v0.3.0) с PCM-плеером, realtime ALAC и голосовыми командами Алисы. Не запускайте наш отдельный `station-airplay` вместе с ним: те же порты; наша команда отказывается стартовать при обнаружении `quasar-bridge`.
- **[Alisa-ChatGPT-voice-assistant](https://github.com/rison1337/Alisa-ChatGPT-voice-assistant)** — ChatGPT Voice через аккаунт без API-ключа: нативный режим на колонке (Мини 2/3, Лайт 1/2, Станция 2) или браузерный мост на Linux-ПК; Free/Plus проверены авторами. Работает со штатным Quasar; не сочетайте с нашим голосовым стеком на одном микрофоне.
- **[station-custom-wake-word](https://github.com/megataganrogchatgpt-lgtm/station-custom-wake-word)** (Apache-2.0) — обучает нативную TFLite-модель слова вызова для штатного движка Мини 2 («Сонет» + «Алиса»). Наш серверный Vosk/Whisper — для автономного YaGPT с отключённым Quasar; выбирайте один подход.
- Рецепты: [LLM / ChatGPT Web](https://hackalice.me/recipes/llm/#chatgpt-web), [AirPlay](https://hackalice.me/recipes/airplay/), [bt-proxy](https://hackalice.me/recipes/bt-proxy/). Детальное сравнение: [core/docs/realtime-voice.md](core/docs/realtime-voice.md), [core/docs/wake-server.md](core/docs/wake-server.md), [client/docs/airplay.md](client/docs/airplay.md).

### Релизы

Собранные артефакты прикреплены к [GitHub Releases](https://github.com/vlabaturin/YaGPT/releases/latest): бинарники ядра (`linux-amd64`, `linux-arm64`) и ARM64-комплект клиента станции (демон/дисплей/кнопки/wake-роутер, ESPHome-спутник, упакованный AirPlay-приёмник) с `SHA256SUMS.txt`. При желании используйте архивы исходников или сборку Docker из `core/`.

### Донаты

YaGPT — бесплатное открытое ПО (MIT). Донаты добровольны и помогают покрывать время разработки, расходы на домашний сервер и квоты провайдеров.
- Криптовалюта через **xRocket Pay**: инвойс с открытой суммой, минимум **1 USDT**, бессрочный — <https://t.me/xrocket?start=inv_Rn6wyWlTQZn4oxO>
- Подробности: [DONATE.md](DONATE.md).

### Безопасность

- Админ-API слушает только `127.0.0.1`; не открывайте его в интернет. HTTPS устройства использует отдельный сертификат и токен.
- Ключи, токены, аккаунты/сессии, состояние станции и логи остаются локально и не публикуются; в документации используются плейсхолдеры.
- Клиент станции проверяет сертификат ядра, не следует редиректам и не проксирует административные запросы в LAN.

### Лицензия

Проект распространяется под **лицензией MIT** (бесплатная, открытая). Полный текст — в файле [LICENSE](LICENSE). Сторонний код, бинарники, спецификации протоколов и сервисы перечислены в [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

### Ссылки

- [README ядра](core/README.md)
- [README клиента](client/README.md)
- [Документация](core/docs/)
- [AirPlay](client/docs/airplay.md)
- [bt-proxy](client/docs/bt-proxy.md)
- [Pulsar / ESPHome / Sendspin план](client/docs/pulsar.md)
- [Уведомления о сторонних компонентах](THIRD_PARTY_NOTICES.md)
- [Наверх](#yagpt--local-voice-assistant-core--client)
