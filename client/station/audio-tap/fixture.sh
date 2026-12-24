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
pcm.fixture { type rwfixture slave.pcm silence }
pcm.wrapped { type rwake slave.pcm fixture socket "$tmp/no-listener.sock" mute_file "$tmp/gate" unmuted_value "1" }
END
echo 1 > "$tmp/gate"
expected=8ab39d43b97dd0f4f8c55fdd798a19f992fb0053035ff9471d3d74f3cac90687
for pcm in fixture wrapped; do
 arecord -q -D "$pcm" -t raw -f S16_LE -r 48000 -c 6 --period-size=480 --buffer-size=1920 -d 1 "$tmp/$pcm.raw"
 echo "$expected  $tmp/$pcm.raw" | sha256sum -c -
done
echo 'PASS: both 1s synthetic 6ch captures match. No hardware capture.'
