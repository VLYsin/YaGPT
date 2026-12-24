# In-memory event diagnostics
Admin bearer endpoint: GET /v1/events?since=0&limit=50. No device write endpoint.
Returns events oldest first, oldest_id, latest_id, gap and lifetime counts grouped by
type.status. Continue using the **last delivered ID**, not latest_id. The 256-entry
ring and counters start empty on every Core restart. A cursor before retained
history or beyond the current process sequence returns gap=true and restarts at
the oldest available entry. Zero requests the oldest available entry without a gap.
IDs are process-local. Clients should clear cursors on a known restart.

For SSE send Accept: text/event-stream. An explicit since overrides Last-Event-ID.
Frames are diagnostic or reset (history lost); reconnect after EOF. At most eight
streams; each has one coalescing notification slot, not its own event backlog.
Slow or disconnected clients cannot block recording. Streams expire after 55s.
The limit controls stream batch size, not the stream's total lifetime.

Instrumentation: embed a zero-value events eventStore, call
s.registerEvents(adminMux, &s.events), and call
s.events.record(kind, status, elapsed, device, provider, model). Kinds: turn, job,
model, asr, tts, wake, playback; statuses: started, ok, error, cancelled, timeout,
busy. Duration in milliseconds (0–24h). Use **only server-controlled public
identifiers** or empty labels, never pass arbitrary input, raw errors, credentials,
file paths or transcripts. The API has no free-text or event ingestion endpoint.
Nothing is written to disk.
