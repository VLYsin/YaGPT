#!/bin/sh
# Explicit-only sidecar; no live keyword model in this version. All native edits are a tmpfs bind.
set -eu
SELF=/data/opt/etc/yagpt-client/wake-experimental/wake-control
DIR=/data/opt/etc/yagpt-client/wake-experimental
RUN=/tmp/yagpt-wake
PID=$RUN/supervisor.pid
RPID=$RUN/router.pid
STATE=$RUN/supervisor.state
LOG=$RUN/supervisor.log
MARK=$RUN/native-restore-needed
GEN=$RUN/generation
Q=/system/vendor/quasar/q
ORIG=ab2657934d990088416c77b33c667955134bef6cf574a2a9e82afb3582e798b8
CAND_PIN=e057cd6efcf35fe9bddf34b3fe1f9ad976f414b2e0fdcb6b0b3055b2ed40bea4
CAND=$DIR/asound.candidate.conf
BIN=$DIR/yagpt-wake-router
umask 077
private_run(){
 if [ ! -e "$RUN" ] && [ ! -L "$RUN" ];then mkdir -m 700 "$RUN" 2>/dev/null || true;fi
 [ -d "$RUN" ] && [ ! -L "$RUN" ] || return 1
 if command -v stat >/dev/null 2>&1;then [ "$(stat -c '%u:%a' "$RUN" 2>/dev/null || true)" = 0:700 ];else ls -ldn "$RUN" 2>/dev/null | awk 'NR==1 {ok=($1=="drwx------" && $3==0)} END{exit !(NR==1 && ok)}';fi
}
private_run || { echo INSECURE_RUNTIME;exit 1; }
pidvalue(){ [ -f "$1" ] && [ ! -L "$1" ] || return 1; p=$(cat "$1");case "$p" in ''|*[!0-9]*)return 1;;esac; echo "$p"; }
native_running(){
 pidof quasar_launcher2 >/dev/null 2>&1 || return 1
 a=0;b=0;for p in $(pidof maind 2>/dev/null || true);do
  c=$(tr '\000' ' ' < "/proc/$p/cmdline" 2>/dev/null || true)
  case "$c" in *' --platformd'*) a=1;; *' --mediad'*) b=1;;esac
 done
 [ "$a" -eq 1 ] && [ "$b" -eq 1 ]
}
waitstopped(){ i=0;while [ "$i" -lt 15 ];do
 if ! pidof quasar_launcher2 >/dev/null 2>&1 && [ "$(cat /proc/asound/card0/pcm0c/sub0/status)" = closed ] && [ "$(cat /proc/asound/card0/pcm1c/sub0/status)" = closed ];then return 0;fi
 sleep 1;i=$((i+1));done;return 1
}
capture_ready(){ grep -q '^state: RUNNING' /proc/asound/card0/pcm0c/sub0/status && grep -q '^state: RUNNING' /proc/asound/card0/pcm1c/sub0/status; }
gate(){ [ "$(cat /sys/class/gpio/gpio414/direction 2>/dev/null || true)" = in ] || { echo unknown;return; };case "$(cat /sys/class/gpio/gpio414/value 2>/dev/null || true)" in 0) echo muted;;1) echo on;;*) echo unknown;;esac; }
ready(){ native_running || return 1;case "$(gate)" in muted) return 0;;on) capture_ready;;*) return 1;;esac; }
waitready(){ i=0;while [ "$i" -lt 35 ];do if ready;then return 0;fi;sleep 1;i=$((i+1));done;return 1; }
currenthash(){ sha256sum /etc/asound.conf | awk '{print $1}'; }
candidatehash(){ sha256sum "$CAND" | awk '{print $1}'; }
mounted(){ grep -q ' /etc/asound.conf ' /proc/mounts; }
state(){ rm -f "$STATE.new";printf '%s\n' "$1" > "$STATE.new";mv "$STATE.new" "$STATE"; }
running(){
 p=$(pidvalue "$PID") || return 1
 [ -r "/proc/$p/cmdline" ] || return 1
 tr '\000' ' ' < "/proc/$p/cmdline" | grep -qF "$SELF supervise" || return 1
 kill -0 "$p" 2>/dev/null
}
router_running(){
 p=$(pidvalue "$RPID") || return 1
 [ "$(readlink "/proc/$p/exe" 2>/dev/null || true)" = "$(readlink -f "$BIN")" ] || return 1
 tr '\000' ' ' < "/proc/$p/cmdline" | grep -qF -- '--explicit-only' || return 1
 kill -0 "$p" 2>/dev/null
}
stop_orphan(){
 if router_running;then p=$(pidvalue "$RPID");kill "$p" 2>/dev/null || true;i=0;while router_running && [ "$i" -lt 5 ];do sleep 1;i=$((i+1));done;if router_running;then kill -KILL "$p" 2>/dev/null||true;fi;fi
 rm -f "$RPID"
}
read_regular(){ [ -f "$1" ] && [ ! -L "$1" ] && cat "$1"; }
same_generation(){ [ -n "${1:-}" ] && [ "$(read_regular "$GEN" 2>/dev/null || true)" = "$1" ]; }
atom(){ printf '%s\n' "$2" > "$1.tmp.$$" && mv -f "$1.tmp.$$" "$1"; }
# Pass no supervisor/guard/control lock descriptors into a daemonizing native script.
native_ctl(){ timeout "$1" "$Q" "$2" 7>&- 8>&- 9>&- </dev/null >/dev/null 2>&1; }
arm_restore(){
 hash=$(candidatehash)
 [ -f "$CAND" ] && [ ! -L "$CAND" ] && [ "$hash" = "$CAND_PIN" ] || return 1
 atom "$MARK" "$hash"
}
restore_native(){
 # Mark stays until original bytes, absence of the bind and native readiness are all verified.
 expected=$(read_regular "$MARK" 2>/dev/null || true)
 if mounted;then
  [ "$expected" = "$CAND_PIN" ] && [ "$(currenthash)" = "$CAND_PIN" ] || { state FOREIGN_MOUNT;return 1; }
  native_ctl 30 stop || true
  if ! waitstopped;then state NATIVE_STOP_FAILED;return 1;fi
  if ! umount /etc/asound.conf;then state UNMOUNT_FAILED;return 1;fi
 fi
 if mounted || [ "$(currenthash)" != "$ORIG" ];then state ORIGINAL_HASH_FAILED;return 1;fi
 if ! ready;then native_ctl 30 start || true;fi
 if waitready && ! mounted && [ "$(currenthash)" = "$ORIG" ];then
  state NATIVE_RESTORED;rm -f "$MARK";return 0
 fi
 state NATIVE_NOT_READY;return 1
}
recover_locked(){
 running && return 0
 stop_orphan
 rm -f "$PID"
 if [ -e "$MARK" ] || [ -L "$MARK" ] || mounted;then
  [ -f "$MARK" ] && [ ! -L "$MARK" ] || { state UNOWNED_RESTORE;return 1; }
  restore_native
 fi
}
supervise(){
 same_generation "$1" || exit 1
 guard_pid=$2
 guard_alive(){ [ "$(awk '/^PPid:/ {print $2}' /proc/$$/status)" = "$guard_pid" ]; }
 guard_alive || exit 1
 exec 9>"$RUN/supervise.lock";flock -n 9 || exit 1
 printf '%s\n' "$$" > "$PID"
 rp=
 cleanup(){
  trap - EXIT INT TERM HUP;set +e
  if [ -n "$rp" ];then kill "$rp" 2>/dev/null;wait "$rp" 2>/dev/null;fi;rm -f "$RPID"
  if [ -e "$MARK" ];then restore_native;fi
  rm -f "$PID"
 }
 trap cleanup EXIT
 trap 'exit 130' INT TERM HUP
 [ "$(currenthash)" = "$ORIG" ] && ! mounted || { state NATIVE_CONFIG_UNEXPECTED;exit 1; }
 [ "$(cat /proc/asound/card0/pcm0p/sub0/status)" = closed ] || { state AUDIO_BUSY;exit 1; }
 ready || { state NATIVE_NOT_READY;exit 1; }
 GOMAXPROCS=1 GOMEMLIMIT=24MiB "$BIN" --explicit-only --supervised --allow-dialog 9>&- >"$RUN/router.log" 2>&1 & rp=$!
 printf '%s\n' "$rp" > "$RPID"
 i=0;while [ "$i" -lt 20 ];do [ -S "$RUN/control.sock" ] && break;kill -0 "$rp" 2>/dev/null || exit 1;sleep 0.2;i=$((i+1));done
 [ -S "$RUN/control.sock" ] && [ ! -e "$RUN/pcm.sock" ] || { state ROUTER_NOT_READY;exit 1; }
 guard_alive || exit 1
 [ "$(cat /proc/asound/card0/pcm0p/sub0/status)" = closed ] || { state AUDIO_BUSY;exit 1; }
 arm_restore || { state CANDIDATE_HASH_FAILED;exit 1; };state STOPPING_NATIVE
 native_ctl 25 stop || true
 waitstopped || { state CAPTURE_NOT_RELEASED;exit 1; }
 guard_alive || exit 1
 mount -o bind "$CAND" /etc/asound.conf
 [ "$(currenthash)" = "$(read_regular "$MARK")" ] || { state BIND_HASH_FAILED;exit 1; }
 state STARTING_WRAPPED
 native_ctl 30 start || true
 waitready || { state WRAPPED_NATIVE_FAILED;exit 1; }
 if [ "$(gate)" = on ];then found=0;for p in $(pidof maind);do if grep -q libasound_module_pcm_rwake.so "/proc/$p/maps" 2>/dev/null;then found=1;fi;done;[ "$found" -eq 1 ] || { state MODULE_NOT_LOADED;exit 1; };fi
 state READY;misses=0
 while guard_alive && kill -0 "$rp" 2>/dev/null;do
  if ! ready;then misses=$((misses+1));else misses=0;fi
  [ "$misses" -lt 8 ] || { state CAPTURE_TIMEOUT;exit 1; };sleep 2
 done
}
guard(){
 # The supervisor cannot start unless its guard already exists. The guard waits
 # on its exact child, not on PID discovery. It survives the CLI/SSH session.
 generation=$1
 same_generation "$generation" || return 1
 "$SELF" supervise "$generation" "$$" </dev/null >"$LOG" 2>&1 & child=$!
 wait "$child" || true
 # 'start' may still hold ops.lock while reporting failure. Lock contention is
 # not a failed recovery; retry it without consuming the recovery attempts.
 attempt=0
 while same_generation "$generation";do
  result=0;"$SELF" recover-generation "$generation" || result=$?
  case "$result" in 0)return 0;;75)sleep 1;continue;;esac
  attempt=$((attempt+1));[ "$attempt" -lt 3 ] || return 1;sleep 4
 done
}
case "${1:-status}" in
 supervise) supervise "${2:-}" "${3:-}";;
 guard) guard "${2:-}";;
 start|stop|recover|recover-generation)
  exec 8>"$RUN/ops.lock";flock -n 8 || { echo CONTROL_BUSY;exit 75; }
  case "$1" in
  start)
   if running;then cat "$STATE";exit 0;fi
   recover_locked || exit 1
   generation=$(cat /proc/sys/kernel/random/uuid)
   [ "${#generation}" = 36 ] || exit 1
   atom "$GEN" "$generation";state STARTING
   nohup "$SELF" guard "$generation" 8>&- </dev/null >"$RUN/guard.log" 2>&1 & gp=$!
   i=0;while [ "$i" -lt 115 ];do
    v=$(cat "$STATE" 2>/dev/null || true)
    if [ "$v" = READY ] && running;then echo READY;exit 0;fi
    if ! kill -0 "$gp" 2>/dev/null || { [ "$i" -gt 3 ] && ! running; };then
     echo "$v";recover_locked || true;exit 1
    fi
    sleep 1;i=$((i+1))
   done
   echo "still starting; supervised by guard";exit 1;;
  stop)
   if running;then p=$(pidvalue "$PID");kill "$p";i=0;while running && [ "$i" -lt 120 ];do sleep 1;i=$((i+1));done;running && { echo "still stopping";exit 1; };fi
   recover_locked || exit 1
   rm -f "$GEN";state STOPPED;cat "$STATE";;
  recover-generation)
   same_generation "${2:-}" || exit 0
   recover_locked;;
  recover) recover_locked;;
  esac;;
 status) cat "$STATE" 2>/dev/null || echo STOPPED;running && echo "supervisor running" || true; [ ! -S "$RUN/pcm.sock" ] && echo "PCM socket absent (no active capture)" || echo "PCM socket active";;
 *) echo 'usage: wake-control start|stop|status|recover';exit 2;;
esac
