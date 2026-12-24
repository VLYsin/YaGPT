# Local Russian ASR profiles

Default remains base Q5_0, two CPU threads, max 20 seconds. Optional small Q5_0 is a **quality/latency trade-off**, not an automatic fallback. Logical IDs `base` and `small` select fixed paths `/models/ggml-{base,small}-q5_0.bin`; supply licensed model files before enabling. No model downloads, shell commands from settings, microphone recording, or cloud requests. Only 1–2 threads and 1–20 seconds are accepted. Audio must be validated mono 16 kHz PCM16 WAV. Context cancellation kills the one-shot Whisper process. The private temporary input and transcript are discarded afterward. Uses the existing adaptive encoder context.

## Synthetic benchmark, 2026-12-22

Ryzen 7 8845H, cgroup limited to one CPU, RAM capped at 900 MiB, swap disabled; single-thread whisper.cpp CLI per clip, ordinary host load, warmed filesystem cache. Eleven files per model, one decode each: three short Russian commands (clock, five-minute timer, tomorrow's weather) at neutral volume, attenuated -24 dB, and separately synthesized whisper style; plus ordinary 7.75 s and 15.14 s statements. MatTTS int8 Sveta, Euler eight steps, fixed seeds, 24→16 kHz linear interpolation. Quiet is the same neutral clip attenuated in a clean signal, **not** room noise. No user's recordings used. Small benchmark; no real whisper, room acoustics, station audio, cold disk, concurrent load or false-activation claims.

| Metric | base-q5_0 | small-q5_0 |
|---|---:|---:|
| Short command ASR p50 / nearest-rank p95 (9 files) | 0.917 / 0.967 s | 3.322 / 4.276 s |
| All ASR p50 / p95 (11 files) | 0.966 / 4.826 s | 3.371 / 15.152 s |
| Short WER (edits / 33 reference words) | 33.3% | 15.2% |
| Short neutral / quiet / synthetic whisper WER | 27% / 18% / 55% | 9% / 18% / 18% |
| All WER (100 reference words) | 18% | 7% |
| Existing command router correct, no execution | 4/9 | 3/9 |
| Peak CLI RSS short / overall | 165 / 190 MiB | 412 / 447 MiB |
| 15.14 s full-context clip: ASR / final word «маяк» | 4.826 s / «майэк» | 15.152 s / correct |

WER is Levenshtein distance after lowercasing, punctuation removal, ё→е and 5→пять. Actual Go command handler tested in memory with execute=false: base got all timers plus quiet weather, small got all three weather variants. Better word accuracy did not automatically select the correct skill: strict parsing rejected «Поставьте таймер» and «который сейчас-час». Avoid fuzzy matching side-effectful commands without safeguards.

TTS synthesis for short test utterances in a resident MatTTS process took 0.32–0.45 s under the same cap; 15.14 s of speech took 3.83 s. These are isolated stage timings, **not** live turn latency or a measurement of simultaneous ASR+TTS RSS. ASR benchmarks above ran after the generator exited. The worst-case small ASR RSS above leaves less room for a resident TTS model under a 768 MiB service limit. Keep base for responsive commands; use small only when explicitly selected with memory headroom; serialize model work. Production, Station, wakeword, Alice and running Docker services were not changed during this benchmark.
