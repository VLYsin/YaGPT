# Russian speech: isolated command routing regression

23 distinct scripted phrases, Piper Irina (one synthetic speaker), 16 kHz mono PCM16, the same sample fed to base and small Whisper q5_0. The sample set includes time, weather, timer, alarm, organizer, local recording, radio and queue. **This is not a wake-word, microphone, whisper, speaker-quality or real-device test**, nor an independent held-out set. No network, voice upload, audio playback, real automation or Station access.

## Result

| Model | Before | With exact normalization | Scope |
|---|---:|---:|---|
| base | 9/20 | 17/20 | intents on supported requests, including exact timer duration/alarm time |
| small | 9/20 | 17/20 | same |

The other three phrases (“Что сейчас играет?”, “Что в очереди?”, “Покажи очередь воспроизведения”) were unsupported read-only questions in this router; excluded from numerator **and** denominator (not successes). Equivalently, 17/23 of all attempted commands for each model. Media/organizer results are intent routing, not playback or confirmation of stored contents.

* Base produced “которые сейчас час.”; exact read-only normalization now selects the clock instead of general chat. Other exact aliases cover conventional time/weather/organizer questions.
* Base lost “таймер” in one phrase and heard “покажем” instead of “покажи” in another. Small lost part of “поставь” and heard “будинник”. We do not guess a modifying command or rewrite arbitrary text.
* Both models misheard “Включи радио Маяк”: “Включи ради маяк!” / “Включи радиумаяк.” Previously both accidentally selected the Home Assistant intent. These **two exact full** transcriptions now ask for the station name through the non-executing empty-name radio path; no HA lookup, media job or playback. Clarification is a miss, not a counted success. No general guarantee for other misrecognitions.
* Preserve original ASR text for model fallback; normalize only the local-command preview/execute payload. Typed input is unchanged.

## Recheck

Frozen fixture with all 46 literal transcripts: `testdata/voice-synthetic-routing.json`. Run `go test -count=1 -v -run 'TestVoiceSyntheticRouting|TestNormalizeVoiceReadOnly' .`. Alarm checks validate UTC hour/minute; timer checks seconds; the calls run with execute=false and an isolated test store. The regression test does not require either model or Docker.

Capture conditions: isolated disposable ya-chatgpt-core:0.8.0, network=none, read-only rootfs, 1 CPU, 512 MiB memory+swap, /tmp on 32 MiB tmpfs, no production volumes. Small weights mounted read-only. Piper generated WAV; samples linearly resampled to mono 16 kHz. Each whisper-cli ran sequentially with Russian, one thread, short-context 512, no timestamps or printing; output was the txt file. Piper is stochastic; rerunning synthesis need not yield identical transcriptions.
