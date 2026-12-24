# Local playlists and manual transport

The admin listener exposes up to 24 named playlists of 1–64 catalog references each. Nothing in this API accepts file paths, stream URLs, credentials or URLs for third-party music services. Selecting or editing a playlist does **not** make a sound. The only job operations produced are the existing media_play and radio_play. The station still enforces its own media and network restrictions.

| Endpoint | Meaning |
| --- | --- |
| GET /v1/playlists | List ID, display name and track count, sorted by ID. |
| GET, PUT, DELETE /v1/playlists/{id} | Read, replace or remove one playlist. ID uses the same restricted syntax as radio IDs. |
| GET /v1/media/queue | Current cursor, repeat/shuffle modes and selected catalog item if any. |
| POST /v1/media/queue/action | Preview by default, execute only when explicitly true. |

Example playlist body:
```json
{"name":"Утро","tracks":[{"kind":"radio","id":"myradio"},{"kind":"media","id":"11223344556677889900aabbccddeeff"}]}
```

Action examples:

- `{"operation":"select","playlist":"morning","execute":true}`: select silently, reset position to first.
- `{"operation":"play","playlist":"morning","execute":false}`: preview first item, read-only. Same payload with true posts one job.
- `{"operation":"next","execute":true}` or `previous`: move and explicitly enqueue that item. Without repeat, returns 409 at the boundary without a job.
- `{"operation":"mode","shuffle":true,"repeat":"all","execute":true}`: change order/mode, retain selected item. Repeat is off/all, shuffle has deterministic order within the selected session. Cursor, order and mode survive restart.
- Exact local speech: «Включи плейлист Утро», «Следующий трек», «Предыдущая запись», «Перемешай очередь», «Выключи перемешивание», «Повторяй очередь», «Выключи повтор очереди». Duplicate normalized names are not guessed.
- Preview reads only local admin resources. Playback rechecks that the catalog entry exists, then queues one request. Success means **queued**, not physically played. Missing entries, boundaries and rejected jobs do not advance the queue under normal operation. Editing the active list resets its cursor to its first item; deleting it clears the selection. Queued or already playing jobs are not retroactively cancelled.
- There is **no automatic advance**: existing station play acknowledgement confirms start, not natural completion, and radio may never end. When the server or power is lost between cursor persistence and job enqueue the cursor can advance without a job; the server does not replay a possibly already-issued command on reboot.

Storage: private `playlists.json`, temp file + fsync + atomic rename, bounded and validated on read, corrupt/oversize storage fails closed; no background poller. Local tests (no device/backend external connections): `go test -race -run 'TestMediaQueue|TestMediaVoice' .`.
