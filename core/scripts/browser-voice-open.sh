#!/bin/sh
# Open an isolated Chromium/Chrome profile for official ChatGPT Voice using
# YaGPT virtual audio sinks. PULSE_SOURCE/PULSE_SINK affect only this process;
# global audio defaults and cookies of other browser profiles are not touched.
set -eu
PROFILE="${YAGPT_VOICE_PROFILE:-$HOME/.local/state/yagpt/chatgpt-voice-profile}"
URL="${1:-https://chatgpt.com/}"
mkdir -p "$PROFILE"
chmod 700 "$PROFILE"
export PULSE_SOURCE="${YAGPT_VOICE_INPUT_SINK:-yagpt_voice_input}"
export PULSE_SINK="${YAGPT_VOICE_OUTPUT_SINK:-yagpt_voice_output}"
for b in chromium chromium-browser google-chrome google-chrome-stable; do
  if command -v "$b" >/dev/null 2>&1; then
    exec "$b" --user-data-dir="$PROFILE" --no-first-run --no-default-browser-check "$URL"
  fi
done
echo "browser-voice-open: Chromium/Chrome not found" >&2
exit 1
