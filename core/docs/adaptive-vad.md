# Post-activation voice activity classifier

Create a zero-value adaptiveVAD for each explicit capture. It consumes 10 ms of 16 kHz mono PCM per call, stores four scalar fields, and retains no audio. It does not read hardware, authorize capture, identify the speaker, or detect wake words. Never invoke it during idle or use it to bypass the mute or listening-indicator checks.

It measures frame power after subtracting DC, checks the ratio of adjacent-sample difference energy to signal energy, and looks for sustained activity with a varying envelope above a bounded local floor. A click alone cannot contribute accepted frames. Quiet modulated signals can pass below the old fixed RMS threshold. Stationary sounds, including sustained vowels without a changing envelope, can be rejected. A transient that changes a stationary background, modulated music, or non-speech sounds can still resemble speech; this is not reliable speech verification.

Keep the existing maximum duration of six seconds, minimum accepted speech frames, display and hardware-mute gates, and no-transfer path for insufficient speech. Local activity must not trigger capture in idle. Do not retain noise profiles across turns.

Run: go test ./cmd/wake-router -run TestAdaptiveVAD -count=1

The synthetic fixtures exercise quiet modulated tones with noise and gaps, steady tone and noise, impulses, DC and near-silence. Passing them does not establish a recognition rate for real speech, real whispers or a physical Station.

## Optional off-device corpus comparison

Run with YAGPT_VAD_EVALUATE_PUBLIC=1 go test -v ./cmd/wake-router -run TestLocalPublicVADEval -count=1 on the bench PC. Fixtures are local test artifacts not committed to git: public Russian FLEURS 16 kHz PCM and Mat-TTS Sveta normal/whisper-style commands (clock, timer, weather). Quiet fixtures are the same neutral files scaled by 0.0631. The test drives 10 ms capture frames directly; it does not exercise hardware, resampling, wake detection, ASR or the network.

Dispatched clips for fixed RMS 112 versus adaptive (12 accepted frames minimum, 750 ms silence endpoint, 3 s no-speech timeout, 6 s hard cap):

| Signal | Clips | Gain 1 | Gain 0.05 | Gain 0.01 |
|---|---:|---|---|---|
| FLEURS Russian | 57 | 56 vs 56 | 14 vs 46 | 0 vs 15 |
| Normal TTS | 3 | 3 vs 3 | 3 vs 3 | 0 vs 3 |
| Whisper-style TTS | 3 | 3 vs 3 | 3 vs 3 | 0 vs 3 |
| Quiet normal TTS | 3 | 3 vs 3 | 0 vs 0 | 0 vs 0 |

In FLEURS, the hard cap was reached in 48 vs 51, 7 vs 35, and 0 vs 7 dispatched clips respectively. For the other dispatches, 8 vs 5, 7 vs 11 and 0 vs 8 endpoints occurred before the file ended. File boundaries are not speech annotations: this does not establish missing words. Gains scale digital samples and are not room distances or real whispers.

False dispatches: fixed 40/120 vs adaptive 20/120 explicit capture windows in a deterministic challenge set (silence, white noise, hum, periodic impulses, mixed fan-like noise and amplitude-modulated noise, 20 per condition). This is not a false-activations-per-hour measurement. Reducing the threshold helps low-volume speech but does not prove speech is present: do not use this heuristic as the only privacy or automatic-transfer gate. No thresholds were changed following the evaluation.
