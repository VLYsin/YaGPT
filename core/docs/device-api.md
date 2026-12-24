# Station voice protocol v1
Use the paired TLS device listener and verify its server certificate. Both the device bearer credential and X-Device-ID are required. No admin credential is needed.

- GET /device/v1/capabilities: protocol, available turn endpoint, configured provider/model/timezone, input/output format and bounds. Capability support does not imply a provider is signed in.
- POST /device/v1/turn: raw WAV (mono PCM16 at 16 kHz, 0.1–20 seconds; max 700000 bytes including headers). Preview by default, or pass exactly ?execute=true to authorize local actions. No provider, timezone or model overrides.
- One active request across recognition, routing, provider (if needed) and synthesis. Known commands never fall back to models. Weather is requested only after explicit recognition of the weather intent.
- Success: audio/wav, X-Request-ID, X-YaGPT-Intent, X-YaGPT-Executed (server-side effects only), X-YaGPT-Duration-Ms. X-YaGPT-Provider only if the model path was selected. No transcript/answer in headers.
- For execute=true and successful device_action, accept only X-YaGPT-Device-Operation = volume_set (integer X-YaGPT-Device-Value 0–100), playback_pause, playback_stop or status. A client must implement and validate the specific operation, not interpret it as a command line.
- Do not automatically replay turns: after a network interruption, timeout or synthesis failure, an alarm might already have been scheduled. X-Request-ID is for correlation, not an idempotency key. A 429 means no recording was processed. Cancellation stops remaining stages, not committed actions.
- Admin device status exposes counters turns_started (admitted, including malformed audio), turns_completed (successful WAV written), last_turn_ms (last admitted, finished operation). No transcripts/audio retained by the gateway.
