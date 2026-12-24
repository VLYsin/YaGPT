# Station turn-stream consumer

The station client has an optional internal `streamTurn(ctx, input, session, allowed, sink)` helper. Nothing starts recording or playing simply by linking it. The ordinary turn endpoint is unchanged. The caller must explicitly select stream mode; never replay a failed request on another endpoint.

- Sends one authenticated POST with a mono 16 kHz PCM16 WAV to `/device/v1/turn-stream`. An optional opaque dialogue ID is accepted. No device action is executed.
- Receives ordered SSE audio frames containing full mono PCM16 WAVs at one consistent sample rate (8–48 kHz). Limits: 16 chunks, 2 MiB per WAV, 6 MiB cumulative WAV bytes, 9 MiB total input stream. Success requires a matching completed event.
- The caller owns an exclusive, cancellable playback session. Pass a concurrency-safe gate checking physical mute and continued audio focus. Gate loss cancels the HTTP context and the sink; the sink must stop on cancellation, not spawn detached playback. Retain no slice passed to it (cleared after use). A sink that needs PCM must parse the WAV container; never pipe concatenated RIFF headers into raw playback.
- The count reports **whole chunks consumed**. Even if zero, an error inside a sink could mean the first chunk was partially audible. On transport, stream, or sink failure, stop playback, discard queued data and do not retry automatically.
- Automated checks use in-memory streams and a synthetic transport. They do not prove physical mute wiring, speaker quality, latency, or barge-in on a real Station.
