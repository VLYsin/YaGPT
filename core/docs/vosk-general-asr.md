# Optional server ASR: Vosk small Russian, unrestricted

**Research result: useful opt-in on the server, not a new default or a wake-word model.** No Station modification, model acquisition at runtime, client speech, network, microphone or playback. The adapter does not execute commands.

## Paired offline test

23 command prompts from testdata/voice-synthetic-routing.json, re-synthesized with Piper Irina (unchanged phrases but not the historical waveform); two longer Mat-TTS Sveta neutral recordings (7.75 and 15.14 s). PCM16 mono/16 kHz; both engines saw identical bytes. Vosk 0.3.45 with complete original small-ru-0.22, no explicit grammar or phrase list. Whisper base q5_0, Russian, 1 thread, short context 512 or full for >8 s. Each run isolated in Docker without network, 1 CPU, 768 MiB including swap, no production volumes. Timed from recognition start to completed transcript, excluding synthesis, capture and HTTP. Vosk warm reuses model only, new decoder each clip; cold helper is a fresh Python process and reloads the model. One run per clip; not a precise speed guarantee.

| ASR | Exact commands / 23 | Route + slots / 20¹ | Median short latency | Peak short/overall worker RSS | Long word errors² |
|---|---:|---:|---:|---:|---:|
| Whisper base per turn | 13 | 14 | 0.928 s | 165 / 190 MiB | 7/67 |
| Vosk per turn (provided adapter) | 22 | 19 | 0.827 s | 213 / 231 MiB | 6/67 |
| Vosk warm (study only) | 22 | 19 | 0.302 s | 216 / 233 MiB | 6/67 |

¹ Historical fixture contains three read-only questions without labeled supported intent. These are not scored in any column denominated 20. Preview on release 0.10.0, execute=false; exact timer/alarm slots required. Vosk's miss was «Покажи мои напоминания» → «покажи мои напоминание»; no extra normalization added. Historical scores from different Piper renders are *not* this paired baseline.

² Lowercase, ё→е, punctuation stripped, token edit distance; numbers are not normalized. Short word errors: 13/77 base vs 1/77 Vosk. Vosk retained final «маяк» on the 15 s probe but changed other words; no conclusion about arbitrary dictation, real speakers, whispers, room noise or far-field performance. Full paired literal transcripts: engines/vosk-general/synthetic-results.json.

Cold/warm unrestricted Vosk aggregate short recognition time/audio duration: 0.432/0.154; Whisper base 0.489. A persistent worker trades ~200+ MiB idle for latency. Keep the ephemeral process for constrained hosts until a real-use measurement justifies warm mode. Do **not** put this decoder on the ~240 MiB Station.

## Integration boundary (not enabled in this change)

1. Trusted operator supplies the complete official model directory read-only at /models/vosk-small-ru-0.22 and matching platform's libvosk.so at /opt/vosk/libvosk.so. Install engines/vosk-general/asr.py read-only as /usr/local/lib/yagpt/vosk-asr.py in the optional server image, using its /usr/local/bin/python3. Do not mix extracted components from the reduced wakeword graph. No native binary/model committed. Tested x86_64 Linux wheel 0.3.45 lib SHA256 85c4654de3acdeb99abab86eeb2a6e603927d37089597c0fcc33d8638dc2ccaf, official model zip SHA256 961d5ff98a17f4aa6de69864d0aa71fa5bac682301d2b5d17a3f24c5c99a46d4.
2. Advertise profile ID vosk-small-ru only when its assets are present; permit that value in ASRProfile.Validate, enforce one active ASR and threads=1 for the Vosk profile. For that ID only, call recognizeVoskGeneral(ctx, validatedWAV, profile.MaxSeconds) before the existing Whisper branch. Keep base/small unchanged. Wire capability/readiness in UI/settings/Swagger together, not a silently installed default.
3. The Go adapter validates bounded WAV input, strips the PCM chunk, supports cancellation, caps transcript size and does not retain audio or raw library errors. Packaged helper performs offline unrestricted decoding and collects intermediate endpoints as well as final text. Timers, HA etc still go through existing preview/action policy. Missing assets must return a local ASR-unavailable error; do not silently change providers. Rollback: choose base, remove optional mounts.
