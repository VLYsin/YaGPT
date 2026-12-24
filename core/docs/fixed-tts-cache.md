# Fixed speech acknowledgements

Only two exact server-generated acknowledgements are eligible: a successfully executed timer start and reminder cancellation. Chat, named items, times, dates, ASR recordings, unexecuted commands and other local replies bypass the cache. WAVs are validated and privately copied; limits are 128 KiB per phrase and 256 KiB combined. Over-limit clips still play, but are never retained. The lazy in-process cache owns neither engines nor goroutines and vanishes on process exit.

Cache hits are scoped to the complete current voice settings, including provider, voice and style. Applying settings also resets the cache: an older synthesis cannot repopulate it after invalidation. An unchanged profile whose model files were manually replaced needs a cache reset or server restart.

For offline validation run `go test -race -run TestFixedTTS .` and `go test -run '^$' -bench BenchmarkFixedTTS -benchmem .`. The microbenchmark measures lookup plus the caller's private copy of a synthetic WAV, not an actual synthesis or end-to-end voice latency.
