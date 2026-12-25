# Station-lab QEMU smoke (release client 0.8.5, ARM64)

Локальная проверка ARM64-бинарников из релизного комплекта без реальной станции.
Стенд: копия из `runtime/station-lab` (вне репозитория) с `tools/qemu/usr/bin/qemu-aarch64`
(QEMU user-mode 10.2.1). Бинарники статические (`CGO_ENABLED=0`), поэтому запускаются
без sysroot. В sysroot стенда только ARMhf glibc, aarch64 loader отсутствует — это
ограничение стенда, а не бинарников.

## Проверено (2026-12-25)

| Бинарник | Команда | Результат |
| --- | --- | --- |
| `yagpt-station` | `-h` | справка, флаги `-config` и др. |
| `yagpt-station-display` | `selftest` | `INDICATOR_PATTERN_PASS`, exit 0 |
| `yagpt-station-button-input` | `-dry-run -key 28 -abi 64` (пустой stdin) | exit 0 |
| `yagpt-station-esphome` | `-listen 127.0.0.1:16053 -name yagpt-station -mac AA:BB:CC:DD:EE:FF -capture-cmd true -play-cmd true` | `ESPHOME_API_READY addr=127.0.0.1:16053 name=yagpt-station encryption=false`, порт слушается |
| `yagpt-station-sendspin` | `-h` | справка, флаги `-server`, `-psk`, `-identity`, `-out` и др. |
| `yagpt-wake-router` | `-h` | справка, флаги `-detector`, `-client` и др. |
| `yagpt-station-airplay` | `-check` | ожидаемо: `no compatible ARM ALSA library and glibc loader found` (в sysroot нет aarch64 loader); передайте `STATION_PCM_LIBRARY` и `QEMU_LD_PREFIX` с полным sysroot на машине с aarch64 glibc |

## Как повторить

```sh
Q=<station-lab>/tools/qemu/usr/bin/qemu-aarch64
B=<client-archive>/yagpt-client-0.8.5-linux-arm64/bin
$Q $B/yagpt-station-display selftest
$Q $B/yagpt-station-esphome -listen 127.0.0.1:16053 -name yagpt-station \
  -mac AA:BB:CC:DD:EE:FF -capture-cmd true -play-cmd true
```

## Что не проверялось здесь

- `yagpt-station` с реальным `config.json` и TLS до Core (нужен конфиг и ключи станции — не входят в репозиторий).
- Sendspin против Music Assistant, ESPHome против Home Assistant, AirPlay с реальным ALSA,
  wake-router с детектором и железом — нужны внешние сервисы/устройства.
