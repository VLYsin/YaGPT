# Station command runner

The daemon calls `runJobs(ctx,c)` once. It uses only its existing certificate-validated device origin and device bearer authentication. No user key or vendor player is required. Polling is independent of alarms and voice. Idle interval 3 s, failed polls back off up to 30 s. It does not listen on any network interface. An exclusive file lock prevents a second worker in the same state directory.

## Commands and delivery

GET /device/v1/jobs returns queued jobs bound to this device. Each ID must be exactly 32 lowercase hex characters; a nonexpired UTC deadline must be present. The client processes at most eight jobs per poll, rejects implausible future deadlines and never runs actions received outside this queue. Supported: status; bounded mixer volume get/set/up/down; say (up to 300 characters); media_play by library ID; playback_pause/resume/stop of this daemon's own player.

POST /device/v1/jobs/{id}/ack sends completed, failed or busy. Before any physical action the private state directory gets an atomic, fsynced receipt with an indeterminate outcome. Results are saved before acknowledgement; a lost ACK is resent without repeating playback or changing volume twice. A crash in the interval before the result is committed yields **failed / outcome unknown**, not an automatic replay. Unexpired receipts are bounded to 256 and never evicted prematurely to make room. Invalid receipt files fail closed. A busy ACK means nothing was performed; the server decides when to redeliver. Terminal server errors are not retried. ACK message strings never include speech input or credentials.

## Media

Only same-origin library IDs are allowed. The client requires an authorized 206 response with exact Content-Range and Content-Length and validates the RIFF chunks, PCM16 mono/stereo, sample rate, frame alignment, max 24 MiB and five-minute duration. Playback uses 128 KiB HTTP Range chunks; no full-size file or persistent cache on the device. Native audio gets first refusal before launch/resume. A nonblocking shared audio lock arbitrates YaGPT clients; this is **not** preemption of an externally started vendor stream.

Pause terminates only the owned aplay subprocess and releases ALSA and the lock. Resume starts a new process at an approximate, frame-aligned position based on elapsed playback time (buffering and underruns can shift the position). Paused state expires after five minutes. Stop, process exit or daemon shutdown releases resources. A completed media_play ACK means **playback started**, not that an entire track was heard. Deny missing Range support; never fetch arbitrary URLs or fall back to another player. Local CLI controls use controlOwnedPlayback(ctx,stateDir,op) over the daemon's Unix socket (0600) inside an owner-only state directory. Only stop, pause, resume and playback status are accepted, without values or paths. No arbitrary commands are allowed. The listener does not acquire an audio lock to stop or query its own player; resume still checks the lock and native idle state.

## Verification

Go tests use synthetic HTTP endpoints, generated PCM and an injected fake player; no station audio, user home devices or live providers used. Tests cover lost ACK and process restart, duplicate job IDs, foreign/expired/malformed IDs, busy retry, corrupt journal, pause/release/resume, malformed WAV and ID traversal rejection.
