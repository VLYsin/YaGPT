# YaGPT Core (server)

**Language:** [English](#english) · [Русский](#russian)

**Navigation:** [Root README](../README.md) · [Client (station) README](../client/README.md) · [Documentation](docs/)

<a id="english"></a>
## English

YaGPT Core is the server side of the local voice assistant: HTTP API, Web UI, voice providers, alarms and timers, notes, weather, radio, Home Assistant integration and the station HTTPS API.

### Contents

- [Requirements and build](#requirements-and-build)
- [Run with Docker](#run-with-docker)
- [Ports](#ports)
- [Data and secrets](#data-and-secrets)
- [Documentation](#documentation)
- [Русская версия](#russian)

<a id="requirements-and-build"></a>
### Requirements and build

- Go 1.26
- Docker / Docker Compose for the container image

```sh
cd core
go test ./...
go build ./...
```

Main commands: `make test`, `make build`, `make up`, `make down`, `make logs`, `make status`.

Full server installation (state, admin token, device TLS and station pairing) and update steps: [Root README → Installation](../README.md#installation) · [Updating](../README.md#updating).

<a id="run-with-docker"></a>
### Run with Docker

```sh
cd core
# Set the LAN address for the station HTTPS port, e.g. in .env:
# YAGPT_DEVICE_LISTEN=192.0.2.10
docker compose up -d --build
docker compose ps
```

<a id="ports"></a>
### Ports

- `127.0.0.1:18780` — admin HTTP (Web UI `/ui/`, Swagger `/swagger/`, OpenAPI `/openapi.json`), loopback only.
- `18781` — station HTTPS (device) port, bound to `YAGPT_DEVICE_LISTEN`.
- `127.0.0.1:1455` — ChatGPT OAuth callback.

<a id="data-and-secrets"></a>
### Data and secrets

Runtime data lives in `state/` and is never committed: API and device tokens, provider keys (`state/secrets/*`), OAuth sessions, certificates, alarms, notes, registry, weather and radio settings.

<a id="documentation"></a>
### Documentation

Detailed notes are in [docs/](docs/): Gemini Live, weather, radio, Home Assistant, alarms, wake server, station protocol, provisioning and others.

Key features:
- Voice: server-side Gemini Live API ([docs/gemini-live.md](docs/gemini-live.md)), OpenAI Realtime API ([docs/realtime-voice.md](docs/realtime-voice.md)) and the official ChatGPT Voice browser bridge ([docs/voice-bridge.md](docs/voice-bridge.md)) with virtual PulseAudio endpoints, dedicated Chromium stream routing and `POST /v1/voice/bridge/probe`; local Whisper/Piper are removed.
- Local TFLite wake recognizer: `scripts/wake-tflite.py` ([docs/wake-tflite.md](docs/wake-tflite.md)); the Web UI selects the server engine, enforces a minimum score for names and probes its readiness. Model selection belongs to the recognizer.
- YouTube Music: `POST /v1/youtube/search` and `GET /v1/youtube/stream/{id}` (InnerTube search + kkdai/youtube audio/mp4 URL, station streams from `*.googlevideo.com` with bounded Range chunks; see [docs/youtube.md](docs/youtube.md)).
- Jarvis layer: `POST /v1/announce` or scoped `POST /v1/ha/announce` (spoken announcements via station `say` job) and `POST /v1/tts` with an explicit, separate `YAGPT_TTS_ENGINE=gemini_live|realtime_api`; Gemini and ChatGPT engine routing is strict (no cross-assistant fallback). See [docs/jarvis.md](docs/jarvis.md).
- Logging: separate Core and station levels `debug/info/warn/error` via `YAGPT_LOG_LEVEL`, `state/logging.json`, `GET/PUT /v1/logging` and the Web UI «Логирование» page (see [docs/logging.md](docs/logging.md)).
- Station components: `GET/PUT /v1/components`, ESPHome API key and Sendspin PSK management (Web UI «Station components» page); values are stored in `state/components.json` (0600) and `state/secrets/`.

### License

MIT License — see [LICENSE](../LICENSE).

### Links

- [Root README](../README.md)
- [Client README](../client/README.md)
- [Back to top](#yagpt-core-server)

---

<a id="russian"></a>
## Русский

YaGPT Core — серверная часть локального голосового ассистента: HTTP API, Web UI, голосовые провайдеры, будильники и таймеры, заметки, погода, радио, интеграция Home Assistant и HTTPS-API станции.

**Язык:** [English](#english) · [Русский](#russian)

**Навигация:** [Корневой README](../README.md) · [README клиента](../client/README.md) · [Документация](docs/)

### Содержание

- [Требования и сборка](#требования-и-сборка)
- [Запуск через Docker](#запуск-через-docker)
- [Порты](#порты)
- [Данные и секреты](#данные-и-секреты)
- [Документация](#документация-1)
- [English version](#english)

<a id="требования-и-сборка"></a>
### Требования и сборка

- Go 1.26
- Docker / Docker Compose для контейнерной сборки

```sh
cd core
go test ./...
go build ./...
```

Основные команды: `make test`, `make build`, `make up`, `make down`, `make logs`, `make status`.

Полная установка сервера (state, админ-токен, TLS устройства и подключение станции) и шаги обновления: [Root README → Установка](../README.md#установка) · [Обновление](../README.md#обновление).

<a id="запуск-через-docker"></a>
### Запуск через Docker

```sh
cd core
# Задайте LAN-адрес для HTTPS-порта станции, например в .env:
# YAGPT_DEVICE_LISTEN=192.0.2.10
docker compose up -d --build
docker compose ps
```

<a id="порты"></a>
### Порты

- `127.0.0.1:18780` — административный HTTP (Web UI `/ui/`, Swagger `/swagger/`, OpenAPI `/openapi.json`), только loopback.
- `18781` — HTTPS-порт станции (устройства), привязан к `YAGPT_DEVICE_LISTEN`.
- `127.0.0.1:1455` — callback OAuth ChatGPT.

<a id="данные-и-секреты"></a>
### Данные и секреты

Рабочие данные лежат в `state/` и не коммитятся: токены API и устройств, ключи провайдеров (`state/secrets/*`), OAuth-сессии, сертификаты, будильники, заметки, реестр, настройки погоды и радио.

<a id="документация-1"></a>
### Документация

Подробные заметки — в [docs/](docs/): Gemini Live, погода, радио, Home Assistant, будильники, wake-сервер, протокол станции, подготовка устройств и другое.

Ключевые возможности:
- Голос: серверный Gemini Live API ([docs/gemini-live.md](docs/gemini-live.md)), OpenAI Realtime API ([docs/realtime-voice.md](docs/realtime-voice.md)) и браузерный мост официального ChatGPT Voice ([docs/voice-bridge.md](docs/voice-bridge.md)) с виртуальными устройствами PulseAudio, маршрутизацией потоков выделенного Chromium и `POST /v1/voice/bridge/probe`; локальные Whisper/Piper удалены.
- Локальный TFLite-распознаватель слова вызова: `scripts/wake-tflite.py` ([docs/wake-tflite.md](docs/wake-tflite.md)); в Web UI выбирается серверный движок, проверяется его готовность и задаётся минимальный балл имени. Файл модели задаётся в самом распознавателе.
- YouTube Music: `POST /v1/youtube/search` и `GET /v1/youtube/stream/{id}` (поиск InnerTube + `kkdai/youtube` для `audio/mp4`; станция качает с `*.googlevideo.com` диапазонами ≤1 МиБ; см. [docs/youtube.md](docs/youtube.md)).
- Jarvis-слой: `POST /v1/announce` или `POST /v1/ha/announce` с отдельным ключом (объявления через задание `say`) и `POST /v1/tts` с отдельным явным `YAGPT_TTS_ENGINE=gemini_live|realtime_api`; маршрутизация Gemini и ChatGPT строгая, без подмены ассистентов. См. [docs/jarvis.md](docs/jarvis.md).
- Логирование: раздельные уровни для Core и станции `debug/info/warn/error` через `YAGPT_LOG_LEVEL`, `state/logging.json`, `GET/PUT /v1/logging` и страницу Web UI «Логирование» (см. [docs/logging.md](docs/logging.md)).
- Компоненты станции: `GET/PUT /v1/components`, управление API-ключом ESPHome и PSK Sendspin (страница Web UI «Компоненты станции»); значения хранятся в `state/components.json` (0600) и `state/secrets/`.

### Лицензия

Лицензия MIT — см. [LICENSE](../LICENSE).

### Ссылки

- [Корневой README](../README.md)
- [README клиента](../client/README.md)
- [Наверх](#yagpt-core-server)
