#!/bin/sh
set -eu
cd "$(dirname "$0")"
: "${ZIG:=zig}"
mkdir -p build/include build/fixture
ln -sfn /usr/include/alsa build/include/alsa
for pair in rwake:rwake rwfixture:synthetic; do
 "$ZIG" cc -target arm-linux-gnueabihf.2.28 -mcpu=cortex_a53 -DPIC -fPIC -Os -s -shared -Ibuild/include -o "build/fixture/libasound_module_pcm_${pair%:*}.so" "${pair#*:}.c"
done
cp fixture.sh build/fixture/
(cd build/fixture && sha256sum fixture.sh *.so > SHA256SUMS)
mkdir -p build/multi-fixture
cp build/fixture/*.so build/multi-fixture/
cp multi-fixture.sh build/multi-fixture/fixture.sh
(cd build/multi-fixture && sha256sum fixture.sh *.so > SHA256SUMS)
