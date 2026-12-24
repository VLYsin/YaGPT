#!/bin/sh
# Offline-only isolated ALSA config; no conf or paths referencing real devices.
set -eu
umask 077
cd "$(dirname "$0")"; base=$(pwd -P)
sha256sum -c SHA256SUMS
for x in arecord sha256sum mktemp; do command -v "$x" >/dev/null || { echo "missing: $x"; exit 1; }; done
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
export ALSA_CONFIG_PATH="$tmp/alsa.conf" ALSA_PLUGIN_DIR="$base"
cat > "$ALSA_CONFIG_PATH" <<END
pcm_type.rwfixture { lib "$base/libasound_module_pcm_rwfixture.so" }
pcm_type.rwake { lib "$base/libasound_module_pcm_rwake.so" }
pcm.silence { type null }
pcm.mic8 { type rwfixture slave.pcm silence channels 8 bias 0 }
pcm.ref2 { type rwfixture slave.pcm silence channels 2 bias 12345 }
pcm.native6 {
 type multi
 slaves.m.pcm mic8
 slaves.m.channels 8
 slaves.r.pcm ref2
 slaves.r.channels 2
 bindings.0 { slave m channel 0 }
 bindings.1 { slave m channel 2 }
 bindings.2 { slave m channel 4 }
 bindings.3 { slave m channel 6 }
 bindings.4 { slave r channel 0 }
 bindings.5 { slave r channel 1 }
}
pcm.fixture { type plug slave.pcm native6 }
pcm.wrapped { type rwake slave.pcm native6 socket "$tmp/no-listener.sock" mute_file "$tmp/gate" unmuted_value "1" }
END
echo 1 > "$tmp/gate"
expected=a29ca90131a4fabc0e1f2e5a18096e24ef3aa71aa3d5834c962eba31b82e0c98
for pcm in fixture wrapped; do
 arecord -q -D "$pcm" -t raw -f S16_LE -r 48000 -c 6 --period-size=480 --buffer-size=1920 -d 1 "$tmp/$pcm.raw"
 echo "$expected  $tmp/$pcm.raw" | sha256sum -c -
done
echo 'PASS: both 1s synthetic multi 8+2→6 captures match. No hardware capture.'
