# Station: explicit streaming voice question

Opt-in POST /device/v1/turn-stream uses the same primary device authentication and TLS as the regular turn. Submit exactly one complete mono, 16 kHz PCM16 WAV (up to 20 s). It does not activate the microphone, change hardware mute or provide ambient audio capture. The default /device/v1/turn is unchanged.

Only execute=false (the default) and an optional session_id are accepted. Provider and model are server-configured; the device cannot override them. After ASR, recognized local commands are previewed without execution and refused with HTTP 409 local_command_requires_regular_turn. An ordinary explicit user turn is required to execute one. Do not retry the audio on any route, including after a partial response or cancellation.

Success: text/event-stream with zero-based audio frames carrying JSON index and wav (base64 WAV). Each frame contains a self-contained WAV suitable for playback without waiting for the next. End with completed and a chunks count, or error with code and chunks. EOF without a terminal event is not success. HTTP failures before the first frame have the normal JSON error schema. Disconnect cancels the shared model/TTS context. Up to 16 chunks, 2 MiB raw WAV per chunk, 6 MiB cumulative; 550 response runes. Shared voice concurrency and timeout apply.

Only explicitly selected, owner/provider/model-bound short sessions keep conversation pairs in volatile memory. No transcript is included in SSE, metrics, or disk history. Completed synthesis and flush, not actual playback, gate the server-side session commit. After a network loss the listener may hear only part of an answer.

Synthetic regression: go test -run TestDeviceChatStreamContract -v . measures handler entry to first flushed WAV and checks it precedes the second synthesis. This is not a hardware, network or live-model latency measurement.
