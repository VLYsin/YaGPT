#!/bin/sh
# Install bt-proxy on the station (Yandex Station, root, /data/opt).
# Usage: ./install.sh --yes
# Remounts rootfs, disables org.bluez D-Bus activation, installs /etc/init.d/S55zbtproxy.
set -eu
if [ "$(id -u)" != 0 ]; then echo "run as root on the station" >&2; exit 1; fi
if [ "${1:-}" != "--yes" ]; then
  echo "usage: $0 --yes" >&2
  echo "This installs /data/opt/btproxy, moves org.bluez.service to .disabled and installs /etc/init.d/S55zbtproxy." >&2
  exit 2
fi
SRC=$(CDPATH= cd "$(dirname "$0")" && pwd)
DST=/data/opt/btproxy
WANT=7be9f99584e68b97a8b8f0bb372325911634d16031a9501a862f513fac070d27
SUM=$(sha256sum "$SRC/bt-proxy" | cut -d' ' -f1)
if [ "$SUM" != "$WANT" ]; then echo "bt-proxy sha256 mismatch" >&2; exit 1; fi
RO=0
if awk '$2 == "/" && $4 ~ /(^|,)ro(,|$)/ {found=1} END {exit !found}' /proc/mounts; then
  mount -o remount,rw /
  RO=1
fi
mkdir -p "$DST"
cp "$SRC/bt-proxy" "$DST/bt-proxy"
cp "$SRC/bus.conf" "$DST/bus.conf"
chmod 755 "$DST/bt-proxy"
cp "$SRC/S55zbtproxy" /etc/init.d/S55zbtproxy
chmod 755 /etc/init.d/S55zbtproxy
if [ -f /usr/share/dbus-1/system-services/org.bluez.service ] && [ ! -f /usr/share/dbus-1/system-services/org.bluez.service.disabled ]; then
  mv /usr/share/dbus-1/system-services/org.bluez.service /usr/share/dbus-1/system-services/org.bluez.service.disabled
fi
sync
if [ "$RO" = 1 ]; then mount -o remount,ro /; fi
echo "bt-proxy installed; reboot the station to activate"
