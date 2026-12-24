# YaGPT — Local Voice Assistant (Core + Client)

**Language:** [English](#english) · [Русский](#russian)

<a id="english"></a>
## English

YaGPT is a local voice-assistant platform made of two parts: a server **Core** and a station **Client** (Yandex Station Mini 2, ARM64 Linux).

### Navigation

| Block | Description | README |
|---|---|---|
| [Core (server)](#core-server) | HTTP API, Web UI, voice providers, alarms, weather, radio, Home Assistant | [core/README.md](core/README.md) |
| [Client (station)](#client-station) | Station daemon, clock display, buttons, wake router, station scripts | [client/README.md](client/README.md) |
| Documentation | Detailed technical notes for the core and the station | [core/docs/](core/docs/) |

- [Repository structure](#repository-structure)
- [Core (server)](#core-server)
- [Client (station)](#client-station)
- [Security](#security)
- [License](#license)
- [Русская версия](#russian)

### Repository structure

```
.
├── README.md
├── LICENSE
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
- [Back to top](#yagpt--local-voice-assistant-core--client)

---

<a id="russian"></a>
## Русский

YaGPT — локальная платформа голосового ассистента из двух частей: серверное **ядро** и **клиент станции** (Станция Мини 2, ARM64 Linux).

**Язык:** [English](#english) · [Русский](#russian)

### Навигация

| Блок | Описание | README |
|---|---|---|
| [Ядро (сервер)](#ядро-сервер) | HTTP API, Web UI, голосовые провайдеры, будильники, погода, радио, Home Assistant | [core/README.md](core/README.md) |
| [Клиент (станция)](#клиент-станция) | Демон станции, дисплей часов, кнопки, wake-роутер, скрипты станции | [client/README.md](client/README.md) |
| Документация | Подробные технические заметки по ядру и станции | [core/docs/](core/docs/) |

- [Структура репозитория](#структура-репозитория)
- [Ядро (сервер)](#ядро-сервер)
- [Клиент (станция)](#клиент-станция)
- [Безопасность](#безопасность)
- [Лицензия](#лицензия)
- [English version](#english)

### Структура репозитория

```
.
├── README.md
├── LICENSE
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
- [Наверх](#yagpt--local-voice-assistant-core--client)
