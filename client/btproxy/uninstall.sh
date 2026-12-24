#!/bin/sh
# Remove bt-proxy autostart from the station and restore D-Bus activation for org.bluez.
# Usage: ./uninstall.sh --yes   (reboot required; /data/opt/btproxy is kept for rollback)
set -eu
if [ "$(id -u)" != 0 ]; then echo "run as root on the station" >&2; exit 1; fi
if [ "${1:-}" != "--yes" ]; then echo "usage: $0 --yes" >&2; exit 2; fi
RO=0
if awk '$2 == "/" && $4 ~ /(^|,)ro(,|$)/ {found=1} END {exit !found}' /proc/mounts; then
  mount -o remount,rw /
  RO=1
fi
if [ -f /tmp/btbus/supervisor.pid ]; then kill "$(cat /tmp/btbus/supervisor.pid)" 2>/dev/null || true; fi
killall bt-proxy 2>/dev/null || true
rm -f /etc/init.d/S55zbtproxy
if [ -f /usr/share/dbus-1/system-services/org.bluez.service.disabled ]; then
  mv /usr/share/dbus-1/system-services/org.bluez.service.disabled /usr/share/dbus-1/system-services/org.bluez.service
fi
sync
if [ "$RO" = 1 ]; then mount -o remount,ro /; fi
echo "bt-proxy removed; reboot the station"
