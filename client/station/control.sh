#!/bin/sh
set -eu
BIN=/data/opt/bin/yagpt-station
DIR=/data/opt/etc/yagpt-client
PID=/tmp/yagpt-station.pid
LOG=/tmp/yagpt-station.log
umask 077
running() {
 [ -s "$PID" ] || return 1
 p="$(cat "$PID")"
 case "$p" in ''|*[!0-9]*) return 1;; esac
 [ "$(readlink "/proc/$p/exe" 2>/dev/null || true)" = "$(readlink -f "$BIN")" ] && kill -0 "$p" 2>/dev/null
}
start() {
 if running; then echo "already running"; return; fi
 rm -f "$PID"
 set -- serve --interval 5s
 [ ! -f "$DIR/alarms.enabled" ] || set -- "$@" --alarms
 GOMAXPROCS=1 GOMEMLIMIT=32MiB nohup "$BIN" --config "$DIR/config.json" "$@" </dev/null >"$LOG" 2>&1 &
 p=$!;printf '%s\n' "$p" > "$PID"
 sleep 1
 if ! running; then echo "client failed to start"; return 1; fi
 echo "client running (pid $p)"
}
stop() {
 if running; then
  p="$(cat "$PID")"; kill "$p"
  i=0;while running && [ "$i" -lt 10 ];do sleep 1;i=$((i+1));done
  if running; then echo "client still stopping";return 1;fi
 fi
 rm -f "$PID";echo "client stopped"
}
case "${1:-status}" in
 start) start;; stop) stop;; restart) stop;start;;
 status) if running;then echo "running (pid $(cat "$PID"))";else echo "stopped";exit 1;fi;;
 enable-alarms) touch "$DIR/alarms.enabled";stop;start;;
 disable-alarms) rm -f "$DIR/alarms.enabled";stop;start;;
 *) echo "usage: $0 start|stop|restart|status|enable-alarms|disable-alarms";exit 2;;
esac
