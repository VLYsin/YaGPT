#!/usr/bin/env python3
"""Read the installed shell functions, exercise recovery in an inert host fixture.
No access to a station, /etc, a microphone, mount, signal or native service."""
from pathlib import Path
import tempfile,subprocess
src=Path(__file__).with_name('wake-control.sh').read_text()
def function(name):
    a=src.index('\n'+name+'(){')+1
    return src[a:src.index('\n}',a)+2]
with tempfile.TemporaryDirectory() as d:
    p=Path(d)
    f=p/'fixture.sh'
    f.write_text("""set -eu
cd "$1"
RUN=$PWD; MARK=$PWD/marker; GEN=$PWD/gen; PID=$PWD/pid; CAND=$PWD/candidate
ORIG=original;CAND_PIN=candidate
state(){ echo "$1" > state; }
mounted(){ test -f ismounted; }
currenthash(){ if mounted;then cat actual;else cat original;fi; }
candidatehash(){ cat "$CAND"; }
running(){ return 1; }
stop_orphan(){ :; }
waitstopped(){ test ! -f stopfail; }
umount(){ test "$1" = /etc/asound.conf; test ! -f umountfail || return 1;rm ismounted; }
ready(){ test -f isready; }
waitready(){ ready; }
native_ctl(){ echo "$2" >> operations; }
""" + '\n'.join([src[src.index('read_regular(){'):src.index('# Pass no supervisor')],function('arm_restore'),function('restore_native'),function('recover_locked')]) + """
echo original > original;echo candidate > candidate;touch isready
arm_restore;test "$(cat "$MARK")" = candidate
echo other > candidate;if arm_restore;then exit 21;fi;test "$(cat "$MARK")" = candidate
echo candidate > candidate;touch ismounted;echo foreign > actual
if recover_locked;then exit 22;fi;test "$(cat state)" = FOREIGN_MOUNT;test -f "$MARK";test ! -e operations
echo candidate > actual;touch stopfail
if recover_locked;then exit 23;fi;test "$(cat state)" = NATIVE_STOP_FAILED;test -f "$MARK"
rm stopfail;touch umountfail
if recover_locked;then exit 24;fi;test "$(cat state)" = UNMOUNT_FAILED;test -f "$MARK"
rm umountfail isready
if recover_locked;then exit 25;fi;test "$(cat state)" = NATIVE_NOT_READY;test ! -e ismounted;test -f "$MARK"
touch isready;recover_locked;test "$(cat state)" = NATIVE_RESTORED;test ! -e "$MARK"
touch ismounted;if recover_locked;then exit 26;fi;test "$(cat state)" = UNOWNED_RESTORE;test -e ismounted
rm ismounted;echo broken > original;arm_restore;if recover_locked;then exit 27;fi;test "$(cat state)" = ORIGINAL_HASH_FAILED;test -f "$MARK"
echo original > original;recover_locked;test ! -e "$MARK"
echo gen2 > "$GEN";if same_generation gen1;then exit 28;fi;same_generation gen2
""")
    subprocess.run(['sh','-n',str(f)],check=True)
    subprocess.run(['sh',str(f),d],check=True)
    # Inspect lock inheritance by substituting a stub Q executable, preserving
    # native_ctl and using the host timeout exactly as in the actual wrapper.
    q=p/'q';q.write_text('#!/bin/sh\nfor fd in 7 8 9;do test ! -e "/proc/$$/fd/$fd" || exit 33;done\n: > "$OUT"\n');q.chmod(0o700)
    line=next(l for l in src.splitlines() if l.startswith('native_ctl(){'))
    subprocess.run(['sh','-ec','Q=$1/q;export OUT=$1/ok; exec 7>"$1/l7" 8>"$1/l8" 9>"$1/l9";'+line+';native_ctl 2 start;test -f "$OUT"','sh',d],check=True)
print('Wake supervisor: rollback/foreign mount, partial failure, generation and fd isolation PASS')
