# Bluetooth proxy (bt-proxy) on the station

**Language:** [English](#english) · [Русский](#russian)

<a id="english"></a>
## English

`client/btproxy/` integrates the **bt-proxy** component: it makes any MPRIS player on the station look like a connected Bluetooth phone to the stock Alice/maind. Alice then handles Bluetooth audio focus, commands (next/previous/pause/resume/volume) and the Bluetooth ring animation. Tested upstream on Station Lite 2 (plum), firmware 0.369.1.50; not yet tested on Mini 2 (YA00020).

### How it works (analysis)

- `maind` talks Bluetooth over the system D-Bus (`org.bluez`, `org.bluealsa`). Only `bluetoothd` can own `org.bluez`, so `bluetoothd`, `bluealsa`, `bluealsa-aplay` and the pairing agent are moved to a private bus `/tmp/btbus/socket` via `DBUS_SYSTEM_BUS_ADDRESS`;
- `bt-proxy` owns `org.bluez` and `org.bluealsa` on the system bus and forwards all calls, replies, signals and file descriptors between the buses unchanged, including callbacks from `bluetoothd` to objects registered by clients;
- MPRIS players (`org.mpris.MediaPlayer2.*`) on the private bus are exposed to `maind` as virtual devices `/org/bluez/hci0/dev_02_A1_*` with `Device1`, `MediaControl1`, `MediaTransport1` (fd0) and `MediaPlayer1` (player0). The connection signal sequence mimics a real phone with ~400 ms gaps; properties map between MPRIS (`PlaybackStatus`, `Metadata`, `Volume`, `Play/Pause/Next/Previous/Stop`) and BlueZ (`Status`, `Track`, transport `State`/`Volume` 0..127);
- the last playing source wins: other MPRIS players and real Bluetooth phones are paused; when `maind` calls `Device1.Disconnect`, the old virtual device is removed and its player paused. A stopped device stays for 60 s; on `SIGTERM` virtual devices are removed;
- player audio is not routed through `bluealsa-aplay` — the player must output to ALSA `default` of the firmware; virtual devices are D-Bus-only and never go on air.

### Why the upstream binary is used

Upstream `bt-proxy` is written in Rust (`zbus`). A faithful Go port needs raw D-Bus message body and file-descriptor forwarding plus name ownership; `godbus/dbus/v5` re-encodes decoded bodies and does not expose raw passthrough, so a proxy with arbitrary signatures/fds would require implementing a D-Bus transport from scratch. Per the fallback instruction, this repository ships the official static ARMv7 musl binary from the upstream binaries repository:

- Source: <https://github.com/Marker284/yandex-station-extended/tree/main/contrib/bt-proxy> (CC-BY-4.0, author Марк Писаренко / hackalice);
- Binary: <https://github.com/Marker284/yandex-station-binaries/raw/main/bin/bt-proxy>, SHA-256 `7be9f99584e68b97a8b8f0bb372325911634d16031a9501a862f513fac070d27`, ~1.2 MB, ELF 32-bit ARM statically linked;
- Files here: `bt-proxy`, `bus.conf`, `S55zbtproxy`, plus our `install.sh` and `uninstall.sh`.

### Install on the station

Copy `client/btproxy/` to the station (for example `/tmp/btproxy`) and run as root:

```sh
cd /tmp/btproxy
./install.sh --yes
# reboot
```

The installer verifies the binary checksum, puts files into `/data/opt/btproxy`, disables D-Bus activation of `org.bluez` (`org.bluez.service` moved to `org.bluez.service.disabled`) and installs `/etc/init.d/S55zbtproxy`; the rootfs is remounted read-only back.

Verification after reboot:

```sh
dbus-send --system --print-reply --dest=org.freedesktop.DBus /org/freedesktop/DBus \
  org.freedesktop.DBus.GetNameOwner string:org.bluez
tr '\0' '\n' < /proc/$(pidof bluetoothd)/environ | grep DBUS   # unix:path=/tmp/btbus/socket
cat /tmp/bt-proxy.log
```

### Player requirements and aliases

- MPRIS `org.mpris.MediaPlayer2.<name>` with `PlaybackStatus`, `Metadata` (`xesam:title`, `xesam:artist`, `xesam:album`, `mpris:length`), `Volume` 0..1, methods `Play/Pause/Next/Previous/Stop` and `PropertiesChanged` signals;
- the player runs as root with `DBUS_SYSTEM_BUS_ADDRESS=unix:path=/tmp/btbus/socket` and writes audio to firmware ALSA `default`;
- device names shown by Alice are set in `S55zbtproxy` via `ALIASES` (default `ShairportSync=AirPlay,spotifyd=Spotify`), env vars: `BT_PRIVATE_BUS`, `MPRIS_BUS`, `BT_PROXY_ALIASES`, `BT_PROXY_FAKE` (debug: device Playing without a player).

### Rollback

```sh
cd /tmp/btproxy
./uninstall.sh --yes
# reboot
```

Removes `/etc/init.d/S55zbtproxy`, restores `org.bluez.service`, stops the supervisor; `/data/opt/btproxy` is kept for rollback. Manual rollback: delete the init script, restore `org.bluez.service.disabled` and reboot.

### Gotchas

- D-Bus activation can start a second `bluetoothd` if `bt-proxy` is down — keep `org.bluez.service` disabled and the supervisor loop in `S55zbtproxy`.
- `maind` subscribes to device signals only after `InterfacesAdded`; the connect sequence uses ~400 ms gaps.
- Without `MediaControl1 {Player}` in `PropertiesChanged`, `maind` sees the device but does not report `Bt source connected`.
- After `kill -9` virtual devices may remain as ghosts; restart `maind --platformd` (or reboot).
- Player audio goes past `bluealsa-aplay`; only one source is connected at a time (`Disconnect` removes the old virtual device).
- “Turn on Bluetooth” is not required: virtual devices do not go on air.
- Other models require the same BlueZ stack (`bluetoothd`, `bluealsa`, `BluezBluetoothImpl` in `maind`); init script names in `BT=...` may differ.

<a id="russian"></a>
## Русский

`client/btproxy/` добавляет компонент **bt-proxy**: любой MPRIS-плеер колонки выглядит для штатной Алисы/`maind` как подключённый Bluetooth-телефон. Дальше Алиса сама управляет звуком, фокусом, командами (дальше/назад/пауза/продолжи/громкость) и анимацией Bluetooth. Проверено автором на Станции Лайт 2 (plum), прошивка 0.369.1.50; на Мини 2 (YA00020) пока не проверялось.

### Как это работает (анализ)

- `maind` общается с Bluetooth через системную D-Bus (`org.bluez`, `org.bluealsa`). Имя `org.bluez` занято `bluetoothd`, поэтому `bluetoothd`, `bluealsa`, `bluealsa-aplay` и агент сопряжения переезжают на приватную шину `/tmp/btbus/socket` через `DBUS_SYSTEM_BUS_ADDRESS`;
- `bt-proxy` держит `org.bluez` и `org.bluealsa` на системной шине и пересылает вызовы, ответы, сигналы и файловые дескрипторы между шинами без изменений, включая обратные вызовы `bluetoothd` в объекты, зарегистрированные клиентами;
- MPRIS-плееры (`org.mpris.MediaPlayer2.*`) на приватной шине показываются `maind` как виртуальные устройства `/org/bluez/hci0/dev_02_A1_*` с `Device1`, `MediaControl1`, `MediaTransport1` (fd0) и `MediaPlayer1` (player0). Последовательность подключения имитирует реальный телефон с паузами ~400 мс; свойства отображаются между MPRIS (`PlaybackStatus`, `Metadata`, `Volume`, `Play/Pause/Next/Previous/Stop`) и BlueZ (`Status`, `Track`, `State`, `Volume` 0..127);
- побеждает последний заигравший источник: другие MPRIS-плееры и реальные телефоны ставятся на паузу; при `Device1.Disconnect` от `maind` старое виртуальное устройство снимается, плеер ставится на паузу. Остановленное устройство живёт 60 с; по `SIGTERM` виртуальные устройства снимаются;
- звук плеера идёт мимо `bluealsa-aplay` — плеер должен выводить в ALSA `default` прошивки; виртуальные устройства существуют только в D-Bus и в эфир не выходят.

### Почему используется готовый файл

Upstream `bt-proxy` написан на Rust (`zbus`). Честный порт на Go требует побайтовой пересылки тел сообщений D-Bus и file descriptors плюс владения именами; `godbus/dbus/v5` перекодирует разобранные тела и не даёт raw-passthrough, поэтому для прокси с произвольными сигнатурами/fd пришлось бы писать D-Bus-транспорт с нуля. По запасному варианту в репозитории лежит официальный статический ARMv7 musl бинарник из upstream:

- Исходники: <https://github.com/Marker284/yandex-station-extended/tree/main/contrib/bt-proxy> (CC-BY-4.0, автор Марк Писаренко / hackalice);
- Бинарник: <https://github.com/Marker284/yandex-station-binaries/raw/main/bin/bt-proxy>, SHA-256 `7be9f99584e68b97a8b8f0bb372325911634d16031a9501a862f513fac070d27`, ~1,2 МБ, ELF 32-bit ARM, статический;
- Здесь: `bt-proxy`, `bus.conf`, `S55zbtproxy`, наши `install.sh` и `uninstall.sh`.

### Установка на станцию

Скопируйте `client/btproxy/` на станцию (например в `/tmp/btproxy`) и выполните от root:

```sh
cd /tmp/btproxy
./install.sh --yes
# перезагрузка
```

Установщик проверяет SHA-256 бинарника, кладёт файлы в `/data/opt/btproxy`, отключает D-Bus-активацию `org.bluez` (`org.bluez.service` → `org.bluez.service.disabled`) и ставит `/etc/init.d/S55zbtproxy`; rootfs возвращается в read-only.

Проверка после перезагрузки:

```sh
dbus-send --system --print-reply --dest=org.freedesktop.DBus /org/freedesktop/DBus \
  org.freedesktop.DBus.GetNameOwner string:org.bluez
tr '\0' '\n' < /proc/$(pidof bluetoothd)/environ | grep DBUS   # unix:path=/tmp/btbus/socket
cat /tmp/bt-proxy.log
```

### Требования к плееру и имена

- MPRIS `org.mpris.MediaPlayer2.<имя>` с `PlaybackStatus`, `Metadata` (`xesam:title`, `xesam:artist`, `xesam:album`, `mpris:length`), `Volume` 0..1, методами `Play/Pause/Next/Previous/Stop` и сигналами `PropertiesChanged`;
- плеер запускается от root с `DBUS_SYSTEM_BUS_ADDRESS=unix:path=/tmp/btbus/socket` и пишет звук в ALSA `default` прошивки;
- имена «телефонов» у Алисы задаются в `S55zbtproxy` переменной `ALIASES` (по умолчанию `ShairportSync=AirPlay,spotifyd=Spotify`), переменные: `BT_PRIVATE_BUS`, `MPRIS_BUS`, `BT_PROXY_ALIASES`, `BT_PROXY_FAKE` (отладка: устройство Playing без плеера).

### Откат

```sh
cd /tmp/btproxy
./uninstall.sh --yes
# перезагрузка
```

Удаляет `/etc/init.d/S55zbtproxy`, возвращает `org.bluez.service`, останавливает супервизор; `/data/opt/btproxy` сохраняется для отката. Вручную: удалить init-скрипт, вернуть `org.bluez.service.disabled` на место и перезагрузиться.

### Грабли

- D-Bus-активация поднимает второй `bluetoothd`, если `bt-proxy` не работает — держите `org.bluez.service` отключённым и цикл-супервизор в `S55zbtproxy`.
- `maind` подписывается на сигналы устройства только после `InterfacesAdded`; в последовательности подключения паузы ~400 мс.
- Без `MediaControl1 {Player}` в `PropertiesChanged` `maind` видит устройство, но не пишет `Bt source connected`.
- После `kill -9` виртуальные устройства могут остаться призраками; перезапустите `maind --platformd` (или перезагрузка).
- Звук плееров идёт мимо `bluealsa-aplay`; одновременно подключён один источник (`Disconnect` снимает старое виртуальное устройство).
- «Включи Bluetooth» не нужен: виртуальные устройства в эфир не выходят.
- На других моделях нужен тот же Bluetooth-стек (`bluetoothd`, `bluealsa`, `BluezBluetoothImpl` в `maind`); имена init-скриптов в `BT=...` могут отличаться.
