# Optional burst-mode TTS

Cold Piper remains the low-RAM default. For several voice turns close together,
the server can retain one **on-demand** Piper process for 10–30 seconds after
a successful synthesis. There is no model load at boot. Suggested opt-in idle
time: 15 seconds. The helper is an ordinary unprivileged process in the server
container; the Station does not carry the model.

## Measured on development x86-64, 2026-12-22

Real Irina model from local image `ya-chatgpt-core:0.4.0`. Container had no
network, read-only root, two CPUs (CFS quota 200000/100000), memory and
memory+swap both 768 MiB; tmpfs 32 MiB. No device or provider was contacted.
Five samples per phrase/mode after loading the image onto the host. Timings
span submitting the text to having the full WAV; these are **not** end-to-end
voice latency and **not** measurements on an Intel NUC or on the Station.

| Text | Cold process (median, range) | Reused process (median, range) |
|------|------------------------------|--------------------------------|
| 7 characters | 423 ms (406–473) | 66 ms (65–74) |
| 64 characters | 713 ms (704–738) | 335 ms (330–344) |

The first cold-start request to the warm helper was 366 ms (one sample).
After processing the longer phrase the warm helper reported 249792 KiB RSS
(244 MiB, includes shared pages). The isolated benchmark container's memory
peak was 248381440 bytes (237 MiB by cgroup accounting). CPU quota does not
imply equivalent performance on another processor. A permanently warm worker is
not recommended. Retaining ~244 MiB through a following transcription can raise
combined memory use; enable only with a measured margin.

## Integration

* Keep `localVoice{}` as the default. When burst mode is enabled, instantiate
  `w := newWarmVoice(15*time.Second)`, set `core.voice = w`, and `defer w.Close()`
  in the owning scope for graceful shutdown. ASR delegates to the original
  implementation. A zero value passed to the constructor is clamped to 10 s,
  **not** an off switch; don't instantiate it in cold mode.
* Docker: add `engines/piper-worker.py` to the existing multi-source copy
  into `/usr/local/bin/` alongside `engines/piper-voice.py`.
* No cookies, secrets, transcripts, filenames or model choices enter the worker
  protocol. stdin receives a 4-byte unsigned big-endian size followed by a UTF-8
  JSON object with the text field only (8192-byte frame, 550 Unicode characters).
  stdout returns one length-prefixed PCM WAV, limited to 8 MiB while writing
  and before allocation/reading; validate the WAV structure before playback.
  Child stderr is discarded. Only one exchange is allowed at a time.
* Cancellation, malformed frames, bad WAVs and failed subprocesses discard the
  worker. No replay of a failed request. A later request starts a new worker.
  A queued caller can cancel independently. Shutdown and idle eviction reap
  the worker. Use ordinary request deadlines (also bound a hung inference).
* Validation: `go test -race -count=1 -run '^TestWarm' .`. Includes subprocess
  reuse and actual eviction, queued and active cancellation, crash recovery,
  output limits, invalid WAV, input bounds, and shutdown.
