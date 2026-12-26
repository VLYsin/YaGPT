# Station voice protocol v1

Use the paired TLS device listener and verify its server certificate. Both the device
Bearer credential and `X-Device-ID` are required. No administrator credential belongs
on the device.

- `GET /device/v1/capabilities`: protocol, turn path, default voice provider, timezone,
  input/output format and bounds. Capability support does not imply a signed-in provider.
- `POST /device/v1/stt` and admin `POST /v1/stt` return 410 `voice_disabled`.
  Standalone transcription is disabled independently of wake checks.
- `POST /device/v1/tts` and admin `POST /v1/tts` accept JSON `{"text":"..."}`
  (1–600 characters after trimming). A configured Jarvis TTS engine returns
  a WAV; disabled/unconfigured synthesis returns 503. An announcement in
  the [job queue](device-jobs.md) has a separate limit of 300 characters.
- `POST /device/v1/voice` (legacy WAV) and admin `POST /v1/voice` also
  default to **preview**. Starting after 0.22.0, clients that need Core tool
  actions must explicitly send `?execute=true`. Duplicates and invalid values
  are rejected. The Web UI WAV check always uses `?execute=false`; the
  configured provider still receives the audio.
- `POST /device/v1/turn`: raw WAV (mono PCM16 at 16 kHz, 0.1–20 seconds; max 700000
  bytes including headers). Preview by default. Only `execute=true` grants access to
  supported Core tools. The wake client requests this for an addressed question.
  Preview still sends the question to the voice provider. Optional `engine=gemini`
  selects Gemini Live, `engine=gpt` or `chatgpt` selects the browser voice bridge.
  Otherwise Core selects its configured route. No arbitrary provider/model override.
  Optional `session_id` is validated but does not guarantee retained conversation state.
- Success: `audio/wav`, `X-Request-ID`, `X-YaGPT-Intent: chat`, `X-YaGPT-Provider`,
  `X-YaGPT-Duration-Ms`. No transcript or answer text in headers. An audio reply is not
  independent confirmation of a hardware action.
- `POST /device/v1/turn-stream` is preview-only (omit `execute` or use `false`).
  It currently emits one SSE `audio` event (base64 WAV) followed by `completed`, not
  incremental low-latency duplex audio.
- Do not automatically replay turns: after a network interruption, timeout or synthesis
  failure a command may already be committed. Within one Gemini exchange, duplicate calls
  are answered from the first result and the audio is not retried after invoking a tool.
  `X-Request-ID` is a correlation ID, not an idempotency key across requests.
- Admin device status exposes `turns_started` (admitted, including malformed audio),
  `turns_completed` (successful response), `last_turn_ms` and the last telemetry snapshot.

## Internal primary-client helpers

These short-audio endpoints are not general-purpose or secondary-device APIs. They accept
mono PCM16 16 kHz WAV up to 400 KiB and use the same paired device TLS authentication.

- `POST /device/v1/wake-check`: returns `kind` (empty for no match, or `gemini`, `gpt`,
  `stop`, `snooze`, `resume`, `cancel`) and `text`. The current Vosk helper returns a
  canonical phrase instead of the question. TFLite returns an empty text plus score,
  threshold, class and, when available for a detected name, `has_question`. The client
  with an on-device model does not use this endpoint. Since 0.9.0, the client adds
  `?mode=idle` (prefer the opening name over a later command) or `?mode=ring`
  (only stop/snooze). Omit the parameter for legacy peak selection; invalid or repeated
  values return HTTP 400. Update the server-side TFLite helper as well as Core.
- `POST /device/v1/speech-check`: returns a short private transcript (`text`, up to
  300 Unicode characters) to filter a separate question after a wake word. Do not log it.
  The local verifier is not the cloud voice provider.
- The heartbeat response advertises `wake_diagnostics: true` and may include `log_level`.
  Clients wait for that capability before sending `wake_listener` / `wake_event` to avoid
  breaking strict legacy servers. See [logging](logging.md) for the codes.
