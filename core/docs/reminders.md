# Station reminders

Authenticated admin API only. No external calendar or notification service is used. POST /v1/reminders schedules an announcement for the device configured **at creation**; reconnecting or replacing the device never retargets it.

    {"text":"Пора выходить","due_at":"2030-04-15T08:30:00+03:00","repeat":"daily","timezone":"Europe/Moscow"}

Only text and a future RFC3339 due_at are required. The maximum is 300 Unicode characters, with no control characters, and a five-year horizon. Defaults: once and UTC. Daily recurrence uses the wall clock in the supplied IANA zone; on DST changes the nonexistent time is skipped and an overlap fires on the first occurrence. GET /v1/reminders returns {"items":[...]}. DELETE /v1/reminders/{id} cancels future occurrences and removes the record; it cannot retract already enqueued or spoken audio.

A one-second local scheduler records the last due occurrence as queued (with the device job ID) or missed. It retries queue backpressure within five minutes and skips stale reminders rather than playing a backlog after downtime. Check device job status to distinguish queued from completed playback. The schedule and job queue are separate private mode-0600 atomic JSON files. Up to 128 reminder records are retained; completed entries can be evicted to admit new ones.

The occurrence ID is deterministic. If the process crashes after queuing but before updating the schedule, recovery reuses the same queue record. This is not a distributed exactly-once playback guarantee: device acknowledgements and bounded queue retention matter. No audio or external requests are required to run the regression tests.
