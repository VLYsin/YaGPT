# Optional ASR evidence, not a command authorization

The pinned whisper-cli supports -ojf together with the existing text output.
On an offline base-q5_0, Russian, two-thread full-context run, the synthetic
normal and attenuated clock samples both decoded as «Который сейчас, сейчас!».
Two seconds of seeded low-amplitude white noise decoded as «СПОКОЙНАЯ МУЗЫКА»;
four lexical pieces exceeded 0.98. This is a counterexample, not calibration.
These clips do not represent genuine whispers. No device, user audio or cloud
provider was used. Full JSON provided segment text, offsets, timestamps and
token probabilities, but no segment no-speech probability on this build.

RecognizeDetailed opts into bounded sidecar processing; parse failures do not
fabricate confidence, and punctuation/special tokens are excluded. Missing
scores are counted separately. Neither min nor mean is a probability that the
user requested a particular action. Do not retain the sidecar or log transcripts.

## Integration contract

Dry-run the deterministic command router with execute=false first. For mutations
or ambiguity never fall through to a provider. Describe the recognized target,
value and unit. Store the immutable prepareVoiceMutation result under a random
one-use challenge bound to authenticated device and session with a short expiry;
consume atomically on explicit confirmation, not on another bare wake or on
an unrelated speaker saying yes. Only run the stored typed action (including
its original due_at), never reroute from new speech. Reject missing/expired
challenges or mismatched previews. MatchesConfirmed is an equality check, not
an authorization store. Read-only intents may continue through their existing
route. An unsupported/unknown mutation asks for clarification or declines.

These helpers do not themselves install a turn handler, a confirmation store or
change production defaults. Multi-turn execution requires those pieces first.
