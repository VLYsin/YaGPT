# Station alarm scheduler
The device service keeps its existing invocation: `serve --alarms --interval 5s`.
Heartbeat and alarm snapshots run independently. Once a future occurrence has
reached the device, a local timer wakes at its own deadline, not at the next
heartbeat. The audible start is not hard real time: scheduling, native audio
ownership, and the station's wall clock still matter. ACK follows the end of
the sound, not its start. New server-side timers are not visible until fetched.

* The last successful snapshot is retained offline; failed or oversized
  snapshots don't mean “cancel all.” A successful empty snapshot does.
* A previously cached alarm may sound up to 30 minutes late; older unplayed
  entries do not ring. An occurrence canceled on the server while the station
  is offline cannot be distinguished from a valid one until the next sync.
* The scheduler never starts playback if an assistant request owns the audio
  lock or native PCM is busy. It retries after one second; it does not stop
  native services. Concurrent alarms play sequentially. A reconciled deletion
  or snooze cancels an active playback for the superseded occurrence.
* Occurrence identity is the device-scoped ID plus the exact server due_at
  string. Played status is written privately via temp file, file fsync, rename
  and directory fsync before ACK. Failed ACKs retry without replaying on
  restart. If local persistence fails the instance retains the played marker
  and retries without ACK. A second local process cannot own the scheduler.
* A power cut between physical playback and durable recording of the result can
  cause a repeat on reboot; audio output and filesystem writes cannot form
  one atomic transaction. Updates/deletions cannot be guaranteed offline.
* No alarms, text, or audio are sent to a new endpoint. Synthetic tests run
  with fake playback and network; no physical station or real alarm is needed:
  `go test -race ./cmd/station-client`.
