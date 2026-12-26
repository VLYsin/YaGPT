# Station command queue

An authenticated admin explicitly creates a command via POST /v1/device/jobs. Nothing is enqueued on page load. The response is the job (201); GET /v1/device/jobs lists newest first, GET /v1/device/jobs/{id} reads one. A new POST is always a new command: do not automatically retry it on a timeout. No arbitrary URLs, shell commands, model selection or native Yandex operations are allowed here. A `say` job uses the configured server TTS provider when the station fetches audio.

Payload fields: operation, optional value, text, media_id, ttl_seconds (1–3600; default 120). Use volume_set (0–100), volume_up/down (optional 5–20), volume_get, status, say (1–300 characters; optional integer `value` 0–100 applies only to this utterance on a matching client, without changing the saved speech volume), media_play (validated media ID), playback_stop/pause/resume. Actual hardware capability depends on the client; a queued response is not evidence that a command completed.

Per-announcement volume requires station client 0.9.0 or later. When telemetry
identifies an older client, Core rejects the override with `409 say_volume_unsupported`
and skips queued overrides in both immediate and long polls. Plain `say` jobs are
unaffected. Without version telemetry, a queued response does not imply support:
confirm `say_volume_supported: true` in `GET /v1/devices` before using an override.

Microphone jobs (`listen`, `dialog`, `listen_cancel`) have a 10-second default
and maximum TTL. Core requires an online station and telemetry no older than 12
seconds. For new recordings, `mic_muted=true` overrides either readiness flag.
Cancellation only requires the job channel to be ready and is still allowed
while muted. Only one pending start request per station is accepted.

On the authenticated device TLS listener only: GET /device/v1/jobs returns {"jobs":[...]} ordered oldest first for the configured device. Each job has id (32 lowercase hex), device_id, operation, applicable arguments, created_at, expires_at (UTC RFC3339), status. Check expiry before execution; distinguish expiration from success. POST /device/v1/jobs/{id}/ack accepts status completed, failed or busy, optional short message (max 160 chars, no secrets, tokens, logs or transcripts). Busy leaves it queued but hides it for 5 seconds. Terminal ACK repetition with the same status returns the original job. Unknown/expired/conflicting ACKs return 404/410/409. Offline stations execute nothing; expired requests are never dispatched.

At most 32 pending jobs and 128 total records. Oldest terminal/expired record is evicted first. Private atomic /state/device-jobs.json stores job contents (including explicit text for say); access is intended for a single server instance. Separate admin and device credentials. Corrupt storage fails closed. Delivery is at least once until ACK or expiration; use the ID in a durable client-side execution ledger, and fail closed across ambiguous crashes rather than repeating a sound or relative volume adjustment. A terminal ACK means the station reported a result, not independent proof of a physical action.
