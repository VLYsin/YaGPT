# YaGPT — Local Voice Assistant (Core + Client)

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
- **Everyday scenarios**: alarms and timers with voice stop/snooze, reminders, notes, current and weekly weather (Open-Meteo / Meteosource), internet radio, Home Assistant control, music playback.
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
    ├── cmd/     # station-client, station-display, station-button-input, wake-router, tap-fixture-recv
    ├── internal/wakediag/
    ├── station/ # init scripts and station service scripts
    ├── scripts/ # station lab/service scripts
```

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

<a id="security"></a>
### Donations

YaGPT is free and open-source (MIT). Donations are voluntary and help cover development time, home-server costs and provider quotas (Gemini Live, ChatGPT Voice).

- Crypto via **xRocket Pay**: open-amount invoice, minimum **1 USDT**, no expiry — <https://t.me/xrocket?start=inv_Rn6wyWlTQZn4oxO>
- Details and notes: [DONATE.md](DONATE.md)

### Security

- The admin API listens only on `127.0.0.1`; do not expose it to the internet.
- The station HTTPS port uses a separate certificate and device token.
- Real addresses, credentials and keys are not in the repository; documentation uses placeholders.

### License

This project is released under the **MIT License** (free and open source). See [LICENSE](LICENSE) for the full text.

### Links

- [Core README](core/README.md)
- [Client README](client/README.md)
- [Documentation](core/docs/)
- [Donations](DONATE.md)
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
- **Повседневные сценарии**: будильники и таймеры с голосовыми «стоп» и «пауза», напоминания, заметки, погода на сегодня и неделю (Open-Meteo / Meteosource), интернет-радио, управление Home Assistant, воспроизведение музыки.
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

<a id="безопасность"></a>
### Донаты

YaGPT — бесплатное открытое ПО (MIT). Донаты добровольны и помогают покрывать время разработки, расходы на домашний сервер и квоты провайдеров (Gemini Live, ChatGPT Voice).

- Криптовалюта через **xRocket Pay**: инвойс с открытой суммой, минимум **1 USDT**, бессрочный — <https://t.me/xrocket?start=inv_Rn6wyWlTQZn4oxO>
- Подробности и примечания: [DONATE.md](DONATE.md)

### Безопасность

- Административный API слушает только `127.0.0.1`; не открывайте его в интернет.
- Станционный HTTPS-порт использует отдельный сертификат и токен устройства.
- Реальные адреса, учётные данные и ключи в репозиторий не добавлены; в документации используются плейсхолдеры.

### Лицензия

Проект распространяется под **лицензией MIT** (бесплатная, открытая). Полный текст — в файле [LICENSE](LICENSE).

### Ссылки

- [README ядра](core/README.md)
- [README клиента](client/README.md)
- [Документация](core/docs/)
- [Донаты](DONATE.md)
- [Наверх](#yagpt--local-voice-assistant-core--client)
