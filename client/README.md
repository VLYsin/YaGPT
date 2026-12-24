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
- `internal/wakediag` — wake diagnostics.
- `station/` — init scripts and station service scripts.
- `scripts/` — station lab and service scripts.

<a id="build"></a>
### Build

```sh
cd client
go test ./...
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /tmp/yagpt-station ./cmd/station-client
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /tmp/yagpt-station-display ./cmd/station-display
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /tmp/yagpt-station-button-input ./cmd/station-button-input
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /tmp/yagpt-wake-router ./cmd/wake-router
```

Station installation (paths, `config.json`, init script) and update steps: [Root README → Installation](../README.md#installation) · [Updating](../README.md#updating).

<a id="station-data"></a>
### Station data

Device configuration and state (`/data/opt/etc/yagpt-client/config.json` and neighbors) live only on the device and are not part of this repository.

### License

MIT License — see [LICENSE](../LICENSE).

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
- `internal/wakediag` — диагностика wake-событий.
- `station/` — init-скрипты и служебные скрипты станции.
- `scripts/` — лабораторные и сервисные скрипты станции.

<a id="сборка"></a>
### Сборка

```sh
cd client
go test ./...
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /tmp/yagpt-station ./cmd/station-client
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /tmp/yagpt-station-display ./cmd/station-display
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /tmp/yagpt-station-button-input ./cmd/station-button-input
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /tmp/yagpt-wake-router ./cmd/wake-router
```

Установка станции (пути, `config.json`, init-скрипт) и шаги обновления: [Root README → Установка](../README.md#установка) · [Обновление](../README.md#обновление).

<a id="данные-станции"></a>
### Данные станции

Конфигурация и состояние устройства (`/data/opt/etc/yagpt-client/config.json` и рядом) хранятся только на станции и в репозиторий не входят.

### Лицензия

Лицензия MIT — см. [LICENSE](../LICENSE).

### Ссылки

- [Корневой README](../README.md)
- [README ядра](../core/README.md)
- [Наверх](#yagpt-client-station)
