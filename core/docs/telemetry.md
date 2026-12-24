# Station health
Device authentication, the pinned TLS connection and the registered ID are unchanged.
GET /device/v1/heartbeat remains a health check without telemetry. When opted in,
the station can POST application/json to the same route instead, receiving the same
heartbeat. The server accepts an object of at most 1024 bytes with required
client_version (numeric major.minor.patch) and optional uptime_s, rss_kib,
mem_available_kib, mic_muted, capture_running, audio_busy. Unknown keys,
duplicates, nulls and out-of-range values are rejected. No client-supplied device
ID, timestamp, free text, audio, account or credential is accepted.
 
Admin device status contains the last accepted telemetry object and its
server-generated UTC last_checked timestamp. Only the latest snapshot per
authenticated gateway is retained, in memory; a restart clears it. An old
snapshot is not proof of current health. Missing values mean unavailable,
not zero or unmuted. Capture means both native capture PCM streams are running;
it does not indicate recognition, a conversation, or audio transmission.
Audio busy means a known non-closed playback PCM, not necessarily audible sound.
The client reads only bounded kernel status files, never PCM samples or logs.
