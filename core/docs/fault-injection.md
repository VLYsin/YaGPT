# Crash and reconnect acceptance

With a local `ya-chatgpt-core:0.10.0` image and Docker available, run
`python3 scripts/fault-injection.py`. No published ports or external network;
no microphone, playback, real accounts, production mounts or provider requests.
The container uses one CPU, at most 768 MiB RAM, temporary test credentials,
and a throwaway writable state directory. Device requests use verified loopback TLS.

Checks:
- A primary job wakes a pending long-poll in under one second. A second waiter
  receives 429. Disconnecting a waiter releases its slot.
- A secondary cannot see primary jobs or use alarms, registry administration,
  or dialog grants through the device listener.
- With history disabled, redeeming an explicit grant returns only stateless
  mode; the second redemption is refused.
- The server is killed with SIGKILL and restarted with the same fixture state.
  An unused grant is refused before its natural expiry. The test verifies a
  saved alarm, calendar event, voice settings and secondary enrollment.

This exercises the actual packaged server, not Station firmware, speech capture,
or wake-word recognition. Timing measures the enqueue request plus job delivery
inside loopback, not acoustic or LAN latency.
