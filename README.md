# YaGPT — Local Voice Assistant (Core + Client)

> ⚠️ **Status: work in progress (WIP).** The project is under active development: features, APIs, configuration and station behaviour may change, and some parts are not yet fully verified on real hardware. Use at your own risk.
>
> ⚠️ **Статус: проект в разработке.** Проект активно дорабатывается: функции, API, конфигурация и поведение станции могут меняться, часть возможностей ещё не проверена на реальном оборудовании. Используйте на свой риск.

**Language:** [English](#english) · [Русский](#russian)

<a id="english"></a>
## English

YaGPT is a local voice-assistant platform made of two parts: a server **Core** and a station **Client** (Yandex Station Mini 2, ARM64 Linux).

### About the product

**YaGPT** turns a Yandex Station Mini 2 speaker into a private, self-hosted voice assistant: the station handles audio, display and buttons, while the Go core runs on your own server or home PC and talks to the station over HTTPS.

**Who it is for**

- people who want a voice assistant without cloud-ecosystem lock-in and without Yandex Quasar services;
- home-server owners who already use Docker, Home Assistant and local automation;
- families that need simple everyday voice control: alarms, timers, reminders, notes, weather, radio and smart-home devices.

**What it solves**

- **Own core instead of a cloud assistant**: voice dialogue through official APIs (Gemini Live, ChatGPT Voice) or a local mock, with selectable models and quota checks.
- **Control and privacy**: the station talks to the core over HTTPS with its own certificate and device token; the admin UI/API listens only on localhost; keys, state and logs stay local.
- **Everyday scenarios**: alarms and timers with voice stop/snooze, reminders, notes, current and weekly weather (Open-Meteo / Meteosource), internet radio, Home Assistant control, music playback, and an **AirPlay 2 audio receiver** on the station for streaming from iPhone.
- **Bluetooth MPRIS proxy (optional)**: bt-proxy exposes MPRIS players on the station to the stock Alice/`maind` as connected Bluetooth phones through a private D-Bus bus and virtual BlueZ devices.
- **Home Assistant / Music Assistant foundations (phase 1–2)**: original Go ESPHome Native API voice satellite with Noise encryption and audio bridge (`internal/esphomeapi`, `internal/esphomevoice`, `cmd/station-esphome`), plus Sendspin wire primitives (`internal/sendspin`).
- **Embedded-hardware friendly**: ARM64 client, clock display with LISTENING/THINKING/SPEAKING indication, splash screen, physical buttons and volume control, server-side wake-word detection.
- **Open and reproducible**: MIT license, Go + Docker, documented API (OpenAPI/Swagger) and tests for core and client.

**How it works**

1. The client on the station captures audio, runs VAD and sends short speech fragments to the core.
2. The core recognises and routes the request (voice provider, alarm, note, weather, radio, Home Assistant), runs tools and returns audio or a command.
3. The client plays the answer, shows the phase on the clock display and reacts to buttons.

### Minimal system requirements

**Server (Core)**

- OS: Linux x86_64 or ARM64 with Docker Engine 20+ and Docker Compose v2 (or Go 1.26 to build and run from source).
- CPU: 1 vCPU; RAM: 128 MiB for the core container (configured limit); disk: ~50 MB for the Docker image plus space for `state/` and build cache.
- Network: loopback ports `18780` (admin) and `1455` (OAuth callback), LAN access to the station HTTPS port `18781` (`YAGPT_DEVICE_LISTEN`).
- Optional: PulseAudio socket for the ChatGPT Voice bridge, and provider keys (Gemini Live / ChatGPT Voice); mock mode works without any keys.

**Station (Client)**

- Hardware: **Yandex Station Mini 2, model YA00020** (ARM64 Linux) — the client is made for this model.
- Runtime: Linux aarch64 with ALSA/PDM audio and `/dev/input` buttons; Go 1.26 is needed only for cross-compiling.
- Footprint: static CGO-disabled binaries (station daemon is ~7 MB); configuration, state and logs are stored on the station.
- Network: HTTPS access to the core device port `18781`.
- AirPlay 2 receiver (optional): root access, glibc/ALSA `default`, Linux ARM64 or ARMv7, free TCP `7000` and UDP `319/320/5353` ports, mDNS multicast allowed.
- Bluetooth proxy bt-proxy (optional): root access, firmware BlueZ/bluealsa stack and D-Bus; static ARMv7 binary is bundled in `client/btproxy/`.

**Web UI**: any modern browser at `http://127.0.0.1:18780/ui/`.

### Navigation

| Block | Description | README |
|---|---|---|
| [Core (server)](#core-server) | HTTP API, Web UI, voice providers, alarms, weather, radio, Home Assistant | [core/README.md](core/README.md) |
| [Client (station)](#client-station) | Station daemon, clock display, buttons, wake router, station scripts | [client/README.md](client/README.md) |
| Documentation | Detailed technical notes for the core and the station | [core/docs/](core/docs/) |

- [About the product](#about-the-product)
- [Minimal system requirements](#minimal-system-requirements)
- [Repository structure](#repository-structure)
- [Core (server)](#core-server)
- [Client (station)](#client-station)
- [Donations](#donations)
- [Installation](#installation)
- [What's new](#whats-new)
- [Updating](#updating)
- [Related projects](#related-projects-and-no-duplication)
- [Security](#security)
- [License](#license)
- [Русская версия](#russian)

### Repository structure

```
.
├── README.md
├── LICENSE
├── DONATE.md
├── core/        # server (Go 1.26, Docker, Web UI, assets)
│   ├── cmd/     # yagpt-backup, yagpt-doctor, yagpt-provision
│   ├── assets/  # Web UI, Swagger, OpenAPI
│   ├── docs/    # documentation
│   ├── scripts/ # server scripts and checks
│   ├── vendor/  # Go dependencies
│   ├── compose.yaml
│   └── Dockerfile
└── client/      # station client (Go, ARM64)
    ├── cmd/     # station-client, station-display, station-button-input, wake-router, tap-fixture-recv, station-airplay, station-esphome
    ├── btproxy/ # bt-proxy binary, bus.conf, S55zbtproxy, install/uninstall
    ├── internal/wakediag/
    ├── station/ # init scripts and station service scripts
    ├── scripts/ # station lab/service scripts
```

### Installation

#### Server (Core)

1. Requirements: Docker Engine 20+ and Docker Compose v2 (or Go 1.26 to run from source).
2. Clone the repository and enter the core directory:

   ```sh
   git clone https://github.com/VLYsin/YaGPT.git
   cd YaGPT/core
   ```

3. Prepare private state directories and the admin API token (64 hex characters):

   ```sh
   mkdir -p state/secrets state/device-tls
   chmod 700 state state/secrets state/device-tls
   openssl rand -hex 32 > state/api-token
   chmod 600 state/api-token
   ```

4. Prepare the station gateway: generate a TLS certificate and key for the device listener, create `state/device.json`, and set the LAN address in `.env`. The certificate must have a SAN matching the address the station connects to:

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

5. Start the core:

   ```sh
   docker compose up -d --build
   docker compose ps
   curl -fsS http://127.0.0.1:18780/healthz
   ```

6. Open `http://127.0.0.1:18780/ui/` and sign in with the value from `state/api-token` (without the Bearer prefix). Provider keys (Gemini Live, ChatGPT Voice, SoundCloud, Home Assistant) are set in the UI or in `state/secrets/`; they never go to git. Without a station, the admin UI and mock provider work standalone.

#### Client (station, Yandex Station Mini 2 YA00020)

1. Build the ARM64 binaries on the development PC (Go 1.26):

   ```sh
   cd YaGPT/client
   for c in station-client station-display station-button-input wake-router; do
     GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /tmp/yagpt-$c ./cmd/$c
   done
   ```

2. Copy the binaries to the station `/data/opt/bin/` (for example `yagpt-station`, `yagpt-station-display`, `yagpt-station-button-input`, `yagpt-wake-router`, mode 0755) and place `client/station/control.sh` as `/data/opt/etc/yagpt-client/control` (0755).
3. Create the private station config `/data/opt/etc/yagpt-client/config.json` (mode 0600), copy the core certificate `state/device-tls/server.crt` to `/data/opt/etc/yagpt-client/server.crt` (0600), and reuse the same ID and device token as in `state/device.json`:

   ```json
   {
     "server": "https://192.0.2.10:18781",
     "id": "station-mini2",
     "token": "<same 64-hex device token>",
     "certificate": "/data/opt/etc/yagpt-client/server.crt",
     "state_dir": "/data/opt/etc/yagpt-client/state"
   }
   ```

4. (Optional) install the init script `client/station/S99zyagpt` as `/etc/init.d/S99zyagpt` (remount rootfs read-write for the copy, then remount read-only back).
5. Start and verify the service:

   ```sh
   /data/opt/etc/yagpt-client/control start
   /data/opt/etc/yagpt-client/control status
   /data/opt/bin/yagpt-station status
   /data/opt/bin/yagpt-station doctor
   ```

6. Offline bundle helper (optional): build `go build -o /tmp/yagpt-provision ./cmd/yagpt-provision` and use `prepare`/`check` to prepare masked config files and registration data — see `docs/provisioning.md`.
7. Optional AirPlay 2 receiver: in `client/` run `VERSION=0.1.0 sh scripts/build-airplay.sh /tmp/yagpt-station-airplay`, copy the packaged binary to `/data/opt/bin/yagpt-station-airplay` (0755), check with `/data/opt/bin/yagpt-station-airplay -check` and start as root with `-data-dir /data/opt/etc/yagpt-client/airplay`. Details: [client/docs/airplay.md](client/docs/airplay.md).
8. Optional Bluetooth proxy: copy `client/btproxy/` to the station, run `./install.sh --yes` as root and reboot; rollback with `./uninstall.sh --yes`. Details: [client/docs/bt-proxy.md](client/docs/bt-proxy.md).

<a id="core-server"></a>
### Core (server)

Requirements: Go 1.26, Docker Compose.

```sh
cd core
go test ./...
go build ./...
```

Run in Docker:

```sh
cd core
# Set the LAN address for the station HTTPS port, e.g. in .env:
# YAGPT_DEVICE_LISTEN=192.0.2.10
docker compose up -d --build
docker compose ps
```

Ports:

- `127.0.0.1:18780` — admin HTTP only on localhost (Web UI `/ui/`, Swagger `/swagger/`, OpenAPI `/openapi.json`).
- `18781` — device HTTPS port for stations, bound to `YAGPT_DEVICE_LISTEN`.
- `127.0.0.1:1455` — ChatGPT OAuth callback.

More: [core/README.md](core/README.md) and [core/docs/](core/docs/).

<a id="client-station"></a>
### Client (station)

Requirements for cross-compilation: Go 1.26.

```sh
cd client
go test ./...
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /tmp/yagpt-station ./cmd/station-client
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /tmp/yagpt-station-display ./cmd/station-display
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /tmp/yagpt-station-button-input ./cmd/station-button-input
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /tmp/yagpt-wake-router ./cmd/wake-router
```

Station configuration and state (`/data/opt/etc/yagpt-client/`) live only on the device and are not part of this repository.

More: [client/README.md](client/README.md).

### Donations

YaGPT is free and open-source (MIT). Donations are voluntary and help cover development time, home-server costs and provider quotas (Gemini Live, ChatGPT Voice).

- Crypto via **xRocket Pay**: open-amount invoice, minimum **1 USDT**, no expiry — <https://t.me/xrocket?start=inv_Rn6wyWlTQZn4oxO>
- Details and notes: [DONATE.md](DONATE.md)

### What's new

#### Server (Core)

- **Voice providers**: server-side Gemini Live API (WebSocket, model selection, quota check), ChatGPT Voice through the official Realtime API or the browser bridge; mock provider works offline; local Whisper/Piper/TTS were removed to keep the core lightweight (~48 MB Docker image).
- **Voice scenarios and tools**: alarms, timers, reminders, notes, stopwatch, current and weekly weather (Open-Meteo, optional Meteosource key), radio catalog, music control (play, pause, next, previous, like, volume), SoundCloud via the official API, Home Assistant control for lights, switches and TVs/media players.
- **Wake and speech checks**: server-side Vosk recognition with Whisper verification, device wake check, speech check that filters background music and ASR hallucinations before a follow-up question reaches the voice provider.
- **Station protocol**: authenticated HTTPS device API with its own certificate and token, jobs queue and long polling, streaming voice turn, bounded dialog sessions, media EOF receipts.
- **Web UI**: redesigned responsive interface, separate login page by token, grouped navigation, voice/provider status, model selection, token/quota check, Home Assistant and Spotify instructions, Swagger/OpenAPI.
- **Security and resources**: admin API on localhost only, security headers, strict CSP for the UI, login rate limit, gzip with conditional caching for static assets, 128 MiB memory limit and read-only container.
- **Operations**: Docker Compose deployment, doctor, backup and provisioning tools, detailed documentation in `core/docs/`.

#### Client (station)

- **Station daemon**: HTTPS connection to the core, VAD-based audio capture, pre-roll, bounded explicit dialog with follow-up listening, retries, per-turn timeout and background gate.
- **Clock display**: clock faces, LISTENING/THINKING/SPEAKING indication, splash sequence, volume glyphs, brightness control and `--no-ring` mode for models without the light ring.
- **Audio focus and volume**: separate volume categories (music, alarm, speech, timer), queue priorities (alarm > voice > music), voice replies preempt only our own music, monotonic alarm ramp, physical buttons and volume control.
- **Alarms, timers and reminders**: local scheduler, repeat modes, snooze/stop, distinct alarm and timer tones.
- **Media and radio**: GStreamer playback, approved radio catalog, SoundCloud streams, media queue, playback receipts, Spotifyd launched on demand and stopped by idle timeout.
- **Wake subsystem**: PDM capture, dual-KWS router for Gemini/GPT phrases, wake display phases, wake diagnostics.
- **AirPlay 2 receiver**: Go receiver embedded from station-airplay (RTSP/mDNS/PTP, AAC-LC and ALAC, embedded ALSA PCM helper), packaged as `yagpt-station-airplay`.
- **Bluetooth proxy (bt-proxy)**: bundled static ARMv7 binary, private bus config, init script and install/uninstall scripts to expose MPRIS players to Alice as Bluetooth sources.
- **ESPHome voice satellite (phase 2)**: dependency-free ESPHome Native API server with plaintext/Noise encryption, satellite pipeline (`internal/esphomevoice`), `cmd/station-esphome` audio bridge with manual trigger.
- **Sendspin primitives (phase 1)**: pure-Go identity, Sentinel PSK, JSON messages, binary framing and audio chunk parsing for Music Assistant Sendspin.
- **Updates and diagnostics**: read-only doctor checks, Ed25519-signed update verification/apply/rollback with SHA-256, local metrics and telemetry.

### Updating

#### Server (Core)

1. Back up `state/` and remember the current image tag before updating.
2. Pull the new sources and run tests:

   ```sh
   cd YaGPT
   git pull
   cd core
   go test ./...
   ```

3. Rebuild and restart the container (state is kept in the bind-mounted `./state`):

   ```sh
   docker compose up -d --build --remove-orphans
   curl -fsS http://127.0.0.1:18780/healthz
   ```

4. Rollback: run the previous verified image instead of the new one, for example with an override file:

   ```sh
   docker compose -f compose.yaml -f rollback.yaml up -d --no-build --pull never core
   ```

   where `rollback.yaml` sets `services.core.image` to the previous image ID. Do not downgrade over incompatible state schemas.

#### Client (station)

1. Build the new ARM64 binaries with the same commands as for installation (for AirPlay use `scripts/build-airplay.sh` and update `/data/opt/bin/yagpt-station-airplay` the same way).
2. Signed update on the station (Ed25519 manifest, SHA-256 and size checks, atomic replace):

   ```sh
   yagpt-station update-verify --file new --manifest manifest.json --pubkey pub.key
   yagpt-station update-apply --file new --manifest manifest.json --pubkey pub.key --target /data/opt/bin/yagpt-station
   ```

   The previous binary is kept as `/data/opt/bin/yagpt-station.rollback`; roll back with:

   ```sh
   yagpt-station update-rollback --target /data/opt/bin/yagpt-station
   ```

3. Manual update if no signing key is used:

   ```sh
   /data/opt/etc/yagpt-client/control stop
   cp /data/opt/bin/yagpt-station /data/opt/bin/yagpt-station.prev
   install -m 755 yagpt-station /data/opt/bin/yagpt-station
   /data/opt/etc/yagpt-client/control start
   /data/opt/etc/yagpt-client/control status
   /data/opt/bin/yagpt-station doctor
   ```

4. Updating the client does not change `config.json`, `state`, certificates or the stock firmware; stop only the YaGPT service and do not touch Quasar/Alice.

### Related projects and no duplication

- **[Quasar Bridge](https://github.com/skrashevich/quasar-bridge)** (Apache-2.0, Go) — hybrid bridge that keeps Yandex Alice voice and routes requests to your LLM and Home Assistant. Since v0.6.0 it **embeds an AirPlay receiver** (`station-airplay` v0.3.0) with built-in PCM player, realtime ALAC and Alice voice commands («включи/выключи/статус эйрплей», pause/resume/stop/volume). Do not run our standalone `station-airplay` together with quasar-bridge: it uses the same TCP 7000 / UDP 319-320 ports. Our command detects a running `quasar-bridge` and refuses to start; use the built-in receiver instead.
- **[Alisa-ChatGPT-voice-assistant](https://github.com/rison1337/Alisa-ChatGPT-voice-assistant)** — ChatGPT Voice via a ChatGPT account without an API key: native mode on the station (Mini 2/3, Lite 1/2, Station 2) or a browser bridge on a Linux PC (required for Mini 2/Lite 2 bridge). Uses stock Quasar; do not combine it with our voice stack on the same microphone. Our Core implements the same account-based ChatGPT subscription login (OAuth PKCE, `/v1/models`, `/v1/responses`) and a browser bridge, plus the paid-key Realtime API; see [core/docs/realtime-voice.md](core/docs/realtime-voice.md) for the exact comparison.
- **[station-custom-wake-word](https://github.com/megataganrogchatgpt-lgtm/station-custom-wake-word)** (Apache-2.0) — trains a native TFLite wake-word model for the stock Mini 2 engine (e.g. «Сонет» together with «Алиса»). Our server-side Vosk/Whisper wake detection is for standalone YaGPT with Quasar disabled; choose one approach per station, see [core/docs/wake-server.md](core/docs/wake-server.md).
- Recipes: [LLM / ChatGPT Web](https://hackalice.me/recipes/llm/#chatgpt-web), [AirPlay](https://hackalice.me/recipes/airplay/), [bt-proxy](https://hackalice.me/recipes/bt-proxy/).
- Details: [client/docs/airplay.md](client/docs/airplay.md) · [core/docs/wake-server.md](core/docs/wake-server.md) · [core/docs/realtime-voice.md](core/docs/realtime-voice.md).

<a id="security"></a>
### Security

- The admin API listens only on `127.0.0.1`; do not expose it to the internet.
- The station HTTPS port uses a separate certificate and device token.
- Real addresses, credentials and keys are not in the repository; documentation uses placeholders.

### License

This project is released under the **MIT License** (free and open source). See [LICENSE](LICENSE) for the full text. Third-party components and services are listed in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

### Links

- [Core README](core/README.md)
- [Client README](client/README.md)
- [Documentation](core/docs/)
- [Donations](DONATE.md)
- [Third-party notices](THIRD_PARTY_NOTICES.md)
- [Back to top](#yagpt--local-voice-assistant-core--client)

---

<a id="russian"></a>
## Русский

YaGPT — локальная платформа голосового ассистента из двух частей: серверное **ядро** и **клиент станции** (Станция Мини 2, ARM64 Linux).

**Язык:** [English](#english) · [Русский](#russian)

### О продукте

**YaGPT** превращает колонку Станция Мини 2 в приватного голосового ассистента, работающего на вашем оборудовании: колонка отвечает за звук, дисплей и кнопки, а ядро на Go работает на вашем сервере или домашнем ПК и общается со станцией по HTTPS.

**Для кого**

- для тех, кому нужен голосовой ассистент без привязки к облачной экосистеме и без сервисов Яндекс Quasar;
- для владельцев домашних серверов, которые уже используют Docker, Home Assistant и локальную автоматизацию;
- для семьи, которой нужно простое голосовое управление: будильники, таймеры, напоминания, заметки, погода, радио и умный дом.

**Какие задачи решает**

- **Своё ядро вместо облачного ассистента**: голосовой диалог через официальные API (Gemini Live, ChatGPT Voice) или локальный mock, с выбором моделей и проверкой квот.
- **Контроль и приватность**: станция общается с ядром по HTTPS с отдельным сертификатом и токеном устройства; административный UI/API слушает только localhost; ключи, состояние и логи остаются локально.
- **Повседневные сценарии**: будильники и таймеры с голосовыми «стоп» и «пауза», напоминания, заметки, погода на сегодня и неделю (Open-Meteo / Meteosource), интернет-радио, управление Home Assistant, воспроизведение музыки и **приёмник AirPlay 2** на станции для трансляции с iPhone.
- **Bluetooth-прокси MPRIS (опционально)**: bt-proxy показывает MPRIS-плееры станции штатной Алисе/`maind` как подключённые Bluetooth-телефоны через приватную шину D-Bus и виртуальные устройства BlueZ.
- **Основы Home Assistant / Music Assistant (фаза 1–2)**: собственный Go-спутник ESPHome Native API с Noise-шифрованием и аудиомостом (`internal/esphomeapi`, `internal/esphomevoice`, `cmd/station-esphome`) и примитивы Sendspin (`internal/sendspin`).
- **Работа на встраиваемом железе**: ARM64-клиент, дисплей часов с индикацией LISTENING/THINKING/SPEAKING, splash-экран, физические кнопки и регулировка громкости, серверное распознавание wake-слов.
- **Открытость и воспроизводимость**: лицензия MIT, Go + Docker, документированный API (OpenAPI/Swagger) и тесты для ядра и клиента.

**Как это работает**

1. Клиент на станции захватывает звук, применяет VAD и отправляет короткие речевые фрагменты в ядро.
2. Ядро распознаёт запрос и выбирает действие (голосовой провайдер, будильник, заметка, погода, радио, Home Assistant), выполняет инструмент и возвращает аудио или команду.
3. Клиент воспроизводит ответ, показывает фазу на дисплее часов и реагирует на кнопки.

### Минимальные системные требования

**Сервер (ядро)**

- ОС: Linux x86_64 или ARM64 с Docker Engine 20+ и Docker Compose v2 (или Go 1.26 для сборки и запуска из исходников).
- Процессор: 1 vCPU; память: 128 МиБ для контейнера ядра (лимит в конфигурации); диск: ~50 МБ под Docker-образ плюс место под `state/` и кэш сборки.
- Сеть: loopback-порты `18780` (админ-API) и `1455` (OAuth callback), доступ из LAN к HTTPS-порту станции `18781` (`YAGPT_DEVICE_LISTEN`).
- Опционально: сокет PulseAudio для моста ChatGPT Voice и ключи провайдеров (Gemini Live / ChatGPT Voice); mock-режим работает вообще без ключей.

**Станция (клиент)**

- Железо: **Яндекс Станция Мини 2, модель YA00020** (ARM64 Linux) — клиент сделан для этой модели.
- Среда: Linux aarch64 с аудио ALSA/PDM и кнопками `/dev/input`; Go 1.26 нужен только для кросс-компиляции.
- Занимаемое место: статические бинарники без CGO (демон станции ~7 МБ); конфигурация, состояние и логи хранятся на станции.
- Сеть: HTTPS-доступ к порту устройства в ядре `18781`.
- Приёмник AirPlay 2 (опционально): root-доступ, glibc/ALSA `default`, Linux ARM64 или ARMv7, свободные TCP `7000` и UDP `319/320/5353`, разрешён multicast mDNS.
- Bluetooth-прокси bt-proxy (опционально): root-доступ, Bluetooth-стек прошивки BlueZ/bluealsa и D-Bus; статический ARMv7-бинарник лежит в `client/btproxy/`.

**Web UI**: любой современный браузер по адресу `http://127.0.0.1:18780/ui/`.

### Навигация

| Блок | Описание | README |
|---|---|---|
| [Ядро (сервер)](#ядро-сервер) | HTTP API, Web UI, голосовые провайдеры, будильники, погода, радио, Home Assistant | [core/README.md](core/README.md) |
| [Клиент (станция)](#клиент-станция) | Демон станции, дисплей часов, кнопки, wake-роутер, скрипты станции | [client/README.md](client/README.md) |
| Документация | Подробные технические заметки по ядру и станции | [core/docs/](core/docs/) |

- [О продукте](#о-продукте)
- [Минимальные системные требования](#минимальные-системные-требования)
- [Структура репозитория](#структура-репозитория)
- [Ядро (сервер)](#ядро-сервер)
- [Клиент (станция)](#клиент-станция)
- [Донаты](#донаты)
- [Установка](#установка)
- [Что нового](#что-нового)
- [Обновление](#обновление)
- [Смежные проекты](#смежные-проекты-и-отсутствие-дублирования)
- [Безопасность](#безопасность)
- [Лицензия](#лицензия)
- [English version](#english)

### Структура репозитория

```
.
├── README.md
├── LICENSE
├── DONATE.md
├── core/        # ядро (Go 1.26, Docker, Web UI, assets)
│   ├── cmd/     # yagpt-backup, yagpt-doctor, yagpt-provision
│   ├── assets/  # Web UI, Swagger, OpenAPI
│   ├── docs/    # документация
│   ├── scripts/ # серверные скрипты и проверки
│   ├── vendor/  # зависимости Go
│   ├── compose.yaml
│   └── Dockerfile
└── client/      # клиент станции (Go, ARM64)
    ├── cmd/     # station-client, station-display, station-button-input, wake-router, tap-fixture-recv
    ├── internal/wakediag/
    ├── station/ # init-скрипты и служебные скрипты станции
    ├── scripts/ # лабораторные/сервисные скрипты станции
```

### Установка

#### Сервер (ядро)

1. Требования: Docker Engine 20+ и Docker Compose v2 (или Go 1.26 для запуска из исходников).
2. Клонируйте репозиторий и перейдите в каталог ядра:

   ```sh
   git clone https://github.com/VLYsin/YaGPT.git
   cd YaGPT/core
   ```

3. Подготовьте приватные каталоги состояния и административный токен API (64 hex-символа):

   ```sh
   mkdir -p state/secrets state/device-tls
   chmod 700 state state/secrets state/device-tls
   openssl rand -hex 32 > state/api-token
   chmod 600 state/api-token
   ```

4. Подготовьте шлюз станции: сгенерируйте TLS-сертификат и ключ для device-listener, создайте `state/device.json` и укажите LAN-адрес в `.env`. В сертификате SAN должен совпадать с адресом, к которому подключается станция:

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

5. Запустите ядро:

   ```sh
   docker compose up -d --build
   docker compose ps
   curl -fsS http://127.0.0.1:18780/healthz
   ```

6. Откройте `http://127.0.0.1:18780/ui/` и войдите значением из `state/api-token` (без префикса Bearer). Ключи провайдеров (Gemini Live, ChatGPT Voice, SoundCloud, Home Assistant) задаются в UI или в `state/secrets/` и никогда не попадают в git. Без станции админ-UI и mock-провайдер работают самостоятельно.

#### Клиент (станция, Станция Мини 2 YA00020)

1. Соберите ARM64-бинарники на ПК разработчика (Go 1.26):

   ```sh
   cd YaGPT/client
   for c in station-client station-display station-button-input wake-router; do
     GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /tmp/yagpt-$c ./cmd/$c
   done
   ```

2. Скопируйте бинарники на станцию в `/data/opt/bin/` (например `yagpt-station`, `yagpt-station-display`, `yagpt-station-button-input`, `yagpt-wake-router`, режим 0755) и положите `client/station/control.sh` как `/data/opt/etc/yagpt-client/control` (0755).
3. Создайте приватный конфиг станции `/data/opt/etc/yagpt-client/config.json` (режим 0600), скопируйте сертификат ядра `state/device-tls/server.crt` в `/data/opt/etc/yagpt-client/server.crt` (0600) и используйте тот же ID и токен устройства, что и в `state/device.json`:

   ```json
   {
     "server": "https://192.0.2.10:18781",
     "id": "station-mini2",
     "token": "<тот же 64-hex токен устройства>",
     "certificate": "/data/opt/etc/yagpt-client/server.crt",
     "state_dir": "/data/opt/etc/yagpt-client/state"
   }
   ```

4. (Опционально) установите init-скрипт `client/station/S99zyagpt` как `/etc/init.d/S99zyagpt` (при копировании временно перемонтируйте rootfs в rw, затем верните ro).
5. Запустите и проверьте службу:

   ```sh
   /data/opt/etc/yagpt-client/control start
   /data/opt/etc/yagpt-client/control status
   /data/opt/bin/yagpt-station status
   /data/opt/bin/yagpt-station doctor
   ```

6. Офлайн-комплект (опционально): соберите `go build -o /tmp/yagpt-provision ./cmd/yagpt-provision` и используйте `prepare`/`check` для подготовки закрытых файлов конфигурации и данных регистрации — см. `docs/provisioning.md`.
7. Приёмник AirPlay 2 (опционально): в `client/` выполните `VERSION=0.1.0 sh scripts/build-airplay.sh /tmp/yagpt-station-airplay`, скопируйте упакованный бинарник в `/data/opt/bin/yagpt-station-airplay` (0755), проверьте `/data/opt/bin/yagpt-station-airplay -check` и запускайте от root с `-data-dir /data/opt/etc/yagpt-client/airplay`. Подробности: [client/docs/airplay.md](client/docs/airplay.md).
8. Bluetooth-прокси (опционально): скопируйте `client/btproxy/` на станцию, выполните `./install.sh --yes` от root и перезагрузитесь; откат — `./uninstall.sh --yes`. Подробности: [client/docs/bt-proxy.md](client/docs/bt-proxy.md).

<a id="ядро-сервер"></a>
### Ядро (сервер)

Требования: Go 1.26, Docker Compose.

```sh
cd core
go test ./...
go build ./...
```

Запуск через Docker:

```sh
cd core
# Задайте LAN-адрес для HTTPS-порта станции, например в .env:
# YAGPT_DEVICE_LISTEN=192.0.2.10
docker compose up -d --build
docker compose ps
```

Порты:

- `127.0.0.1:18780` — административный HTTP-порт только на localhost (Web UI `/ui/`, Swagger `/swagger/`, OpenAPI `/openapi.json`).
- `18781` — HTTPS-порт устройства (станции), привязан к `YAGPT_DEVICE_LISTEN`.
- `127.0.0.1:1455` — callback OAuth ChatGPT.

Подробнее: [core/README.md](core/README.md) и [core/docs/](core/docs/).

<a id="клиент-станция"></a>
### Клиент (станция)

Требования для кросс-компиляции: Go 1.26.

```sh
cd client
go test ./...
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /tmp/yagpt-station ./cmd/station-client
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /tmp/yagpt-station-display ./cmd/station-display
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /tmp/yagpt-station-button-input ./cmd/station-button-input
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /tmp/yagpt-wake-router ./cmd/wake-router
```

Конфигурация и состояние станции (`/data/opt/etc/yagpt-client/`) хранятся только на устройстве и в репозиторий не входят.

Подробнее: [client/README.md](client/README.md).

### Донаты

YaGPT — бесплатное открытое ПО (MIT). Донаты добровольны и помогают покрывать время разработки, расходы на домашний сервер и квоты провайдеров (Gemini Live, ChatGPT Voice).

- Криптовалюта через **xRocket Pay**: инвойс с открытой суммой, минимум **1 USDT**, бессрочный — <https://t.me/xrocket?start=inv_Rn6wyWlTQZn4oxO>
- Подробности и примечания: [DONATE.md](DONATE.md)

### Что нового

#### Сервер (ядро)

- **Голосовые провайдеры**: серверный Gemini Live API (WebSocket, выбор модели, проверка квот), ChatGPT Voice через официальный Realtime API или браузерный мост; mock-провайдер работает без сети; локальные Whisper/Piper/TTS удалены — ядро стало лёгким (~48 МБ Docker-образ).
- **Голосовые сценарии и инструменты**: будильники, таймеры, напоминания, заметки, секундомер, погода на сегодня и неделю (Open-Meteo, опциональный ключ Meteosource), каталог радио, управление музыкой (воспроизведение, пауза, следующий/предыдущий, лайк, громкость), SoundCloud через официальный API, управление Home Assistant: свет, розетки, телевизоры и медиаплееры.
- **Wake и проверка речи**: серверное распознавание Vosk с проверкой Whisper, wake-check устройства, speech-check с отсечением фоновой музыки и галлюцинаций ASR до отправки follow-up вопроса голосовому провайдеру.
- **Протокол станции**: аутентифицированный HTTPS-API устройства с отдельным сертификатом и токеном, очередь заданий и long polling, потоковый голосовой ход, ограниченные диалоговые сессии, подтверждения завершения медиа (EOF receipts).
- **Web UI**: обновлённый адаптивный интерфейс, отдельная страница входа по токену, сгруппированная навигация, статус голоса и провайдеров, выбор моделей, проверка токенов и квот, инструкции Home Assistant и Spotify, Swagger/OpenAPI.
- **Безопасность и ресурсы**: админ-API только на localhost, security-заголовки, строгий CSP для UI, лимит попыток входа, gzip и условное кэширование статики, лимит памяти 128 МиБ и контейнер только для чтения.
- **Эксплуатация**: развёртывание через Docker Compose, утилиты doctor, backup и provision, подробная документация в `core/docs/`.

#### Клиент (станция)

- **Демон станции**: подключение к ядру по HTTPS, захват звука с VAD, предварительный буфер (pre-roll), ограниченный явный диалог с повторным прослушиванием, повторы, таймаут хода и фильтр фонового шума.
- **Дисплей часов**: циферблат, индикация LISTENING/THINKING/SPEAKING, splash-последовательность, отображение громкости, регулировка яркости и режим `--no-ring` для моделей без кольца подсветки.
- **Аудиофокус и громкость**: отдельные категории громкости (музыка, будильник, речь, таймер), приоритеты очереди (будильник > голос > музыка), голосовой ответ вытесняет только наш плеер, плавный набор громкости будильника, физические кнопки и управление громкостью.
- **Будильники, таймеры и напоминания**: локальный планировщик, повторы, пауза/стоп, разные сигналы для будильника и таймера.
- **Медиа и радио**: воспроизведение через GStreamer, разрешённый каталог радио, потоки SoundCloud, очередь медиа, подтверждения воспроизведения, запуск Spotifyd по требованию и остановка по простою.
- **Wake-подсистема**: PDM-захват, dual-KWS роутер для фраз Gemini/GPT, фазы индикации wake, диагностика wake.
- **Приёмник AirPlay 2**: Go-приёмник на основе station-airplay (RTSP/mDNS/PTP, AAC-LC и ALAC, встроенный ALSA PCM-хелпер), упакованный как `yagpt-station-airplay`.
- **Bluetooth-прокси (bt-proxy)**: встроенный статический ARMv7-бинарник, конфиг приватной шины, init-скрипт и скрипты установки/удаления, показывающие MPRIS-плееры Алисе как Bluetooth-источники.
- **Голосовой спутник ESPHome (фаза 2)**: сервер ESPHome Native API без зависимостей с plaintext/Noise-шифрованием, конвейер спутника (`internal/esphomevoice`), `cmd/station-esphome` с аудиомостом и ручным триггером.
- **Примитивы Sendspin (фаза 1)**: идентичность, Sentinel PSK, JSON-сообщения, бинарный фрейминг и разбор аудио-чанков для Music Assistant Sendspin.
- **Обновления и диагностика**: read-only проверки doctor, проверка/установка/откат обновлений с подписью Ed25519 и SHA-256, локальные метрики и телеметрия.

### Обновление

#### Сервер (ядро)

1. Сделайте резервную копию `state/` и запомните текущий тег образа.
2. Получите новые исходники и прогоните тесты:

   ```sh
   cd YaGPT
   git pull
   cd core
   go test ./...
   ```

3. Пересоберите и перезапустите контейнер (состояние остаётся в примонтированном `./state`):

   ```sh
   docker compose up -d --build --remove-orphans
   curl -fsS http://127.0.0.1:18780/healthz
   ```

4. Откат: запустите предыдущий проверенный образ вместо нового, например через override-файл:

   ```sh
   docker compose -f compose.yaml -f rollback.yaml up -d --no-build --pull never core
   ```

   где `rollback.yaml` задаёт `services.core.image` с предыдущим image ID. Не понижайте версию поверх несовместимых схем состояния.

#### Клиент (станция)

1. Соберите новые ARM64-бинарники теми же командами, что при установке (для AirPlay используйте `scripts/build-airplay.sh` и обновляйте `/data/opt/bin/yagpt-station-airplay` аналогично).
2. Подписанное обновление на станции (Ed25519-манифест, проверка SHA-256 и размера, атомарная замена):

   ```sh
   yagpt-station update-verify --file new --manifest manifest.json --pubkey pub.key
   yagpt-station update-apply --file new --manifest manifest.json --pubkey pub.key --target /data/opt/bin/yagpt-station
   ```

   Предыдущий бинарник сохраняется как `/data/opt/bin/yagpt-station.rollback`; откат:

   ```sh
   yagpt-station update-rollback --target /data/opt/bin/yagpt-station
   ```

3. Ручное обновление, если подпись не используется:

   ```sh
   /data/opt/etc/yagpt-client/control stop
   cp /data/opt/bin/yagpt-station /data/opt/bin/yagpt-station.prev
   install -m 755 yagpt-station /data/opt/bin/yagpt-station
   /data/opt/etc/yagpt-client/control start
   /data/opt/etc/yagpt-client/control status
   /data/opt/bin/yagpt-station doctor
   ```

4. Обновление клиента не меняет `config.json`, `state`, сертификаты и штатную прошивку; останавливайте только службу YaGPT и не трогайте Quasar/Алису.

### Смежные проекты и отсутствие дублирования

- **[Quasar Bridge](https://github.com/skrashevich/quasar-bridge)** (Apache-2.0, Go) — гибридный мост: оставляет голос Алисы и маршрутизирует запросы в вашу LLM и Home Assistant. С v0.6.0 **встраивает AirPlay-приёмник** (`station-airplay` v0.3.0) со встроенным PCM-плеером, realtime ALAC и голосовыми командами Алисы («включи/выключи/статус эйрплей», пауза/продолжи/стоп/громкость). Не запускайте наш отдельный `station-airplay` вместе с quasar-bridge: те же порты TCP 7000 / UDP 319-320. Наша команда обнаруживает запущенный `quasar-bridge` и отказывается стартовать — используйте встроенный приёмник.
- **[Alisa-ChatGPT-voice-assistant](https://github.com/rison1337/Alisa-ChatGPT-voice-assistant)** — ChatGPT Voice через аккаунт ChatGPT без API-ключа: нативный режим на колонке (Мини 2/3, Лайт 1/2, Станция 2) или браузерный мост на Linux-ПК (для моста Мини 2/Лайт 2 ПК обязателен). Работает со штатным Quasar; не сочетайте с нашим голосовым стеком на одном микрофоне. Наш Core реализует такой же вход по подписке ChatGPT (OAuth PKCE, `/v1/models`, `/v1/responses`) и браузерный мост, плюс Realtime API по платному ключу; точное сравнение — в [core/docs/realtime-voice.md](core/docs/realtime-voice.md).
- **[station-custom-wake-word](https://github.com/megataganrogchatgpt-lgtm/station-custom-wake-word)** (Apache-2.0) — обучает нативную TFLite-модель слова вызова для штатного движка Мини 2 (например «Сонет» вместе с «Алиса»). Наш серверный Vosk/Whisper wake работает для автономного YaGPT с отключённым Quasar; выбирайте один подход на колонку, см. [core/docs/wake-server.md](core/docs/wake-server.md).
- Рецепты: [LLM / ChatGPT Web](https://hackalice.me/recipes/llm/#chatgpt-web), [AirPlay](https://hackalice.me/recipes/airplay/), [bt-proxy](https://hackalice.me/recipes/bt-proxy/).
- Подробности: [client/docs/airplay.md](client/docs/airplay.md) · [core/docs/wake-server.md](core/docs/wake-server.md) · [core/docs/realtime-voice.md](core/docs/realtime-voice.md).

<a id="безопасность"></a>
### Безопасность

- Административный API слушает только `127.0.0.1`; не открывайте его в интернет.
- Станционный HTTPS-порт использует отдельный сертификат и токен устройства.
- Реальные адреса, учётные данные и ключи в репозиторий не добавлены; в документации используются плейсхолдеры.

### Лицензия

Проект распространяется под **лицензией MIT** (бесплатная, открытая). Полный текст — в файле [LICENSE](LICENSE). Сторонние компоненты и сервисы перечислены в [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

### Ссылки

- [README ядра](core/README.md)
- [README клиента](client/README.md)
- [Документация](core/docs/)
- [Донаты](DONATE.md)
- [Уведомления о сторонних компонентах](THIRD_PARTY_NOTICES.md)
- [Наверх](#yagpt--local-voice-assistant-core--client)
