#!/bin/sh
# Open an isolated Chromium/Chrome profile for official ChatGPT Voice using
# YaGPT virtual audio endpoints. PULSE_SOURCE must name the remap *source*
# (yagpt_voice_input_mic), PULSE_SINK the virtual output sink; both affect
# only this process. Global audio defaults and other browser profiles are
# not touched.
set -eu
PROFILE="${YAGPT_VOICE_PROFILE:-$HOME/.local/state/yagpt/chatgpt-voice-profile}"
URL="${1:-https://chatgpt.com/}"
case "$PROFILE" in
  /|"$HOME") echo 'browser-voice-open: use a dedicated profile directory' >&2; exit 1 ;;
  /*) ;;
  *) echo 'browser-voice-open: YAGPT_VOICE_PROFILE must be an absolute path' >&2; exit 1 ;;
esac
mkdir -p "$PROFILE"
chmod 700 "$PROFILE"
INPUT_SINK="${YAGPT_VOICE_INPUT_SINK:-yagpt_voice_input}"
MIC_SOURCE="${YAGPT_VOICE_MIC_SOURCE:-${INPUT_SINK}_mic}"
# Pulse preserves this process-local routing label across PID namespaces.
# Do not mount the browser profile or expose the host PID namespace to Core.
PROFILE_ID="$(printf '%s' "$PROFILE" | sha256sum)"
export PULSE_PROP="${PULSE_PROP:+$PULSE_PROP }yagpt.voice-profile=${PROFILE_ID%% *}"
export PULSE_SOURCE="$MIC_SOURCE"
export PULSE_SINK="${YAGPT_VOICE_OUTPUT_SINK:-yagpt_voice_output}"
if command -v pactl >/dev/null 2>&1; then
  if ! pactl list short sources 2>/dev/null | awk '{print $2}' | grep -Fqx -- "$MIC_SOURCE"; then
    echo "browser-voice-open: source $MIC_SOURCE not found; run: python3 scripts/browser-voice-audio.py prepare" >&2
    exit 1
  fi
fi
for b in chromium chromium-browser google-chrome google-chrome-stable; do
  if command -v "$b" >/dev/null 2>&1; then
    echo 'browser-voice-open: select YaGPT_Browser_Microphone (not Default) and YaGPT_Browser_Output in the dedicated browser' >&2
    exec "$b" --user-data-dir="$PROFILE" --no-first-run --no-default-browser-check "$URL"
  fi
done
echo "browser-voice-open: Chromium/Chrome not found" >&2
exit 1
