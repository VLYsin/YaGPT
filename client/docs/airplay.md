# AirPlay 2 receiver on the station

**Language:** [English](#english) · [Русский](#russian)

<a id="english"></a>
## English

`cmd/station-airplay` is a Go AirPlay 2 audio receiver for Yandex Station Mini 2 (YA00020). It embeds the open-source Go library [`github.com/skrashevich/station-airplay`](https://github.com/skrashevich/station-airplay) v0.3.0 (Apache-2.0) and adds YaGPT defaults, lifecycle handling and playback status logging. See [THIRD_PARTY_NOTICES.md](../../THIRD_PARTY_NOTICES.md) for licenses.

### How it works (analysis of station-airplay)

- **Discovery**: Bonjour/mDNS advertisement (`_airplay._tcp`, `_raop._tcp`) with a persistent HomeKit identity (UUID and random MAC) stored in `DataDir/identity.json`.
- **Control**: RTSP server on TCP 7000; HomeKit pairing and encrypted RTSP/event channels; the sender's event channel carries pause/resume/next/previous/volume commands.
- **Audio transports**: buffered AAC-LC stereo over TCP (stream type 103, 44.1/48 kHz) and realtime ALAC S16 stereo 44.1 kHz over UDP/RTP (stream type 96, 352 samples) with PTP timing (UDP 319/320); retransmission is best-effort.
- **Decoders**: AAC-LC via `skrashevich/go-aac`, ALAC via `mycophonic/saprobe-alac` (port of the Apple ALAC reference, Apache-2.0).
- **Output**: the receiver is a static CGO-disabled Go binary. A native helper (`station-pcm`, using `ebitengine/purego`) is embedded as a compressed payload appended to the executable, extracted at runtime to `DataDir/pcm/<sha256>/` and started as a separate process; it selects the ARMv7/ARM64 ABI of the firmware ALSA library and plays S16_LE 44.1/48 kHz through ALSA `default`. No `aplay`, FFmpeg, PulseAudio or PortAudio is required.
- **Volume**: software gain only (-144..0 dB, default -20 dB); global mixer settings are not changed.
- **Quasar/Alice**: the receiver does not modify init scripts, firmware, ALSA config, or Quasar processes.

### Usage in this repository

Build the packaged ARM64 receiver (the packaging step appends the PCM helper; a plain `go build` binary cannot start playback):

```sh
cd client
VERSION=0.1.0 sh scripts/build-airplay.sh /tmp/yagpt-station-airplay
```

Copy `/tmp/yagpt-station-airplay` to the station (for example `/data/opt/bin/yagpt-station-airplay`, mode 0755) and run as root:

```sh
/data/opt/bin/yagpt-station-airplay -check
/data/opt/bin/yagpt-station-airplay -name "YaGPT AirPlay" -data-dir /data/opt/etc/yagpt-client/airplay
```

Flags: `-name`, `-interface`, `-listen` (default `:7000`), `-data-dir`, `-device` (ALSA PCM name, default `default`), `-volume` (dB, default -20), `-output-delay` (default 160ms), `-check`, `-version`.

### Requirements and ports

- Linux ARM64 or ARMv7 with root access, glibc, ALSA `default` playback.
- iPhone and the receiver on the same network with mDNS multicast and direct TCP/UDP allowed.
- TCP 7000 (RTSP), dynamically allocated TCP event/media ports, UDP 319/320 (PTP), UDP 5353 (mDNS). Port conflicts fail without touching other services.
- One receiver instance per IP (PTP ports are fixed).

### Coexistence and avoiding duplicate receivers

- **quasar-bridge v0.6.0+ already embeds AirPlay** (the same `station-airplay` v0.3.0 library, Apache-2.0) with its built-in PCM player, realtime ALAC support and Alice voice commands: «Алиса, включи/выключи/статус эйрплей», plus pause/resume/stop/volume while a sender is connected. In `hybrid` mode it needs no extra setup.
- Do not run this standalone receiver together with quasar-bridge or another `station-airplay`/AirPlay instance on one IP: they conflict on TCP 7000 and UDP 319/320 (PTP). `cmd/station-airplay` refuses to start when it detects a running `quasar-bridge`, `station-airplay` or another `yagpt-station-airplay` process (override only for debugging with `-allow-concurrent`).
- Use this receiver for a YaGPT standalone station (Quasar/Alice disabled) or when quasar-bridge is not installed. If you use quasar-bridge, use its built-in AirPlay and its voice commands instead; voice control for our standalone receiver is not wired yet.
### Limitations

- AirPlay 1, video playback and screen mirroring are not supported.
- Supported profiles: AAC-LC stereo 44.1/48 kHz buffered TCP and ALAC S16 stereo 44.1 kHz realtime UDP; unsupported codecs/transports return explicit errors.
- Realtime ALAC has typical ~2 second latency; sample-accurate multiroom sync is not claimed.
- Not yet wired to YaGPT Core voice commands or Web UI; it runs as a standalone station receiver controlled by the iPhone's AirPlay controls.

<a id="russian"></a>
## Русский

`cmd/station-airplay` — Go-приёмник AirPlay 2 для Станции Мини 2 (YA00020). Он встраивает открытую Go-библиотеку [`github.com/skrashevich/station-airplay`](https://github.com/skrashevich/station-airplay) v0.3.0 (Apache-2.0), добавляя настройки YaGPT по умолчанию, управление жизненным циклом и логирование состояния воспроизведения. Лицензии — в [THIRD_PARTY_NOTICES.md](../../THIRD_PARTY_NOTICES.md).

### Как это работает (анализ station-airplay)

- **Обнаружение**: анонс Bonjour/mDNS (`_airplay._tcp`, `_raop._tcp`) с постоянной HomeKit-идентичностью (UUID и случайный MAC) в `DataDir/identity.json`.
- **Управление**: RTSP-сервер на TCP 7000; сопряжение HomeKit и шифрованные RTSP/event-каналы; по event-каналу отправителя идут pause/resume/next/previous/громкость.
- **Аудиотранспорт**: буферизованный AAC-LC stereo по TCP (тип потока 103, 44,1/48 кГц) и realtime ALAC S16 stereo 44,1 кГц по UDP/RTP (тип 96, 352 сэмпла) с PTP-таймингом (UDP 319/320); retransmit — best-effort.
- **Декодеры**: AAC-LC через `skrashevich/go-aac`, ALAC через `mycophonic/saprobe-alac` (порт Apple ALAC reference, Apache-2.0).
- **Вывод**: приёмник — статический Go-бинарник без CGO. Нативный хелпер (`station-pcm`, на `ebitengine/purego`) вшит сжатым модулем в конец исполняемого файла, при запуске извлекается в `DataDir/pcm/<sha256>/` и запускается отдельным процессом; он выбирает ABI ARMv7/ARM64 библиотеки ALSA прошивки и играет S16_LE 44,1/48 кГц через ALSA `default`. Не нужны `aplay`, FFmpeg, PulseAudio или PortAudio.
- **Громкость**: только программное усиление (-144..0 дБ, по умолчанию -20 дБ); глобальный микшер не изменяется.
- **Quasar/Алиса**: приёмник не меняет init-скрипты, прошивку, конфиг ALSA и процессы Quasar.

### Использование в репозитории

Соберите упакованный ARM64-приёмник (шаг упаковки дописывает PCM-хелпер; обычный `go build` не сможет запустить воспроизведение):

```sh
cd client
VERSION=0.1.0 sh scripts/build-airplay.sh /tmp/yagpt-station-airplay
```

Скопируйте `/tmp/yagpt-station-airplay` на станцию (например, `/data/opt/bin/yagpt-station-airplay`, режим 0755) и запускайте от root:

```sh
/data/opt/bin/yagpt-station-airplay -check
/data/opt/bin/yagpt-station-airplay -name "YaGPT AirPlay" -data-dir /data/opt/etc/yagpt-client/airplay
```

Флаги: `-name`, `-interface`, `-listen` (по умолчанию `:7000`), `-data-dir`, `-device` (ALSA PCM, по умолчанию `default`), `-volume` (дБ, по умолчанию -20), `-output-delay` (по умолчанию 160 мс), `-check`, `-version`.

### Требования и порты

- Linux ARM64 или ARMv7 с root-доступом, glibc, воспроизведением ALSA `default`.
- iPhone и приёмник в одной сети, разрешены multicast mDNS и прямые TCP/UDP-соединения.
- TCP 7000 (RTSP), динамически выделяемые TCP-порты событий/медиа, UDP 319/320 (PTP), UDP 5353 (mDNS). Конфликт портов приводит к ошибке без изменения других служб.
- Один экземпляр приёмника на IP (порты PTP фиксированы).

### Совместимость и отсутствие дублирования

- **В quasar-bridge v0.6.0+ уже встроен AirPlay** (та же библиотека `station-airplay` v0.3.0, Apache-2.0) со встроенным PCM-плеером, поддержкой realtime ALAC и голосовыми командами Алисы: «Алиса, включи/выключи/статус эйрплей», а также пауза/продолжи/стоп/громкость при подключённом отправителе. В режиме `hybrid` это работает без настройки.
- Не запускайте этот отдельный приёмник одновременно с quasar-bridge или другим `station-airplay`/AirPlay на одном IP: конфликт по TCP 7000 и UDP 319/320 (PTP). `cmd/station-airplay` отказывается стартовать, если обнаружил запущенный `quasar-bridge`, `station-airplay` или другой `yagpt-station-airplay` (обойти только для отладки: `-allow-concurrent`).
- Используйте этот приёмник для автономной станции YaGPT (Quasar/Алиса отключены) или когда quasar-bridge не установлен. Если используется quasar-bridge — берите его встроенный AirPlay и его голосовые команды; голосовое управление нашего отдельного приёмника пока не подключено.
### Ограничения

- AirPlay 1, видео и повтор экрана не поддерживаются.
- Поддерживаемые профили: AAC-LC stereo 44,1/48 кГц (буферизованный TCP) и ALAC S16 stereo 44,1 кГц (realtime UDP); неподдерживаемые кодеки/транспорты дают явную ошибку.
- В realtime ALAC типичная задержка ~2 секунды; точная мультирум-синхронизация не заявляется.
- Пока не подключён к голосовым командам ядра и Web UI: работает как отдельный приёмник станции, управляется из AirPlay на iPhone.
