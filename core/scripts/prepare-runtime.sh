#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
src="${1:-$HOME/Downloads/yagpt-station-v04/piper-build}"
mkdir -p runtime
cp "$src"/whisper-cli "$src"/ggml-base-q5_0.bin "$src"/irina.onnx "$src"/irina.onnx.json "$src"/piper_tts-*.whl runtime/
chmod 644 runtime/*
chmod 755 runtime/whisper-cli
(cd runtime && sha256sum -c ../engines/runtime.sha256)
mkdir -p state/oauth state/secrets
chmod 700 state state/oauth state/secrets
if [ ! -e state/api-token ]; then
 (umask 077; openssl rand -hex 32 > state/api-token)
fi
