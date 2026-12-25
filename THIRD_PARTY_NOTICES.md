# Third-Party Notices

YaGPT is released under the MIT License (see [LICENSE](LICENSE)). This file lists third-party code and services used by the project.

## Bundled source code

### Go modules (core)

The server vendors the following modules in `core/vendor/` (see `core/vendor/modules.txt`):

| Module | Version | License | Used for |
|---|---|---|---|
| `github.com/coder/websocket` | v1.8.17 | ISC-style (Copyright © 2025 Coder) | WebSocket client for Gemini Live and OpenAI Realtime APIs |
| `github.com/coreos/go-oidc/v3` | v3.16.0 | Apache-2.0 | OIDC discovery/authentication for ChatGPT OAuth |
| `github.com/go-jose/go-jose/v4` | v4.1.3 | Apache-2.0 | JOSE/JWT handling for OIDC |
| `golang.org/x/oauth2` | v0.28.0 | BSD-3-Clause | OAuth2 client |
| `github.com/kkdai/youtube/v2` | v2.10.8 | MIT | YouTube Music stream URL resolution (ytm-alice approach) |
| `github.com/dop251/goja` | v0.0.0-20261103214539-f5d1d0025744 | MIT | JavaScript runtime used by kkdai/youtube signature deciphering |
| `github.com/dlclark/regexp2/v2` | v2.12.0 | MIT | Dependency of goja |
| `github.com/bitly/go-simplejson` | v0.5.1 | MIT | Dependency of kkdai/youtube |
| `github.com/go-sourcemap/sourcemap` | v2.1.4+incompatible | BSD-2-Clause | Dependency of goja |
| `github.com/google/pprof` | v0.0.0-20261103193413-97e8293de3c4 | BSD-3-Clause | Dependency of goja |
| `golang.org/x/text` | v0.43.0 | BSD-3-Clause | Text encoding dependency |

License texts are stored next to each module in `core/vendor/`.

### Swagger UI (core)

`core/assets/swagger/swagger-ui-bundle.js` and `swagger-ui.css` are parts of Swagger UI (SmartBear), licensed under Apache-2.0. The `core/assets/swagger/LICENSE` file contains the Apache-2.0 text. The embedded CSS also contains portions of normalize.css v7.0.0 (MIT) and Tailwind CSS v4.3.4 (MIT) as noted in its banner.

### AirPlay 2 receiver (client)

The station AirPlay receiver is embedded as the Go module `github.com/skrashevich/station-airplay` v0.3.0 (Apache-2.0, https://github.com/skrashevich/station-airplay). Its license and dependency notices:

- Derived from `ibiscum/goplay2` (Apache-2.0), commit `91a0a06b56a5b7ddbb573fe007f36d913d39cb02`, by Alban Seurat and contributors.
- `github.com/skrashevich/go-aac` — AAC decoder based on AAC.js by Devon Govett and Audiocogs, LGPL-3.0 (GPL-3.0 license text is also included by upstream).
- `github.com/mycophonic/saprobe-alac` — ALAC decoder, Apache-2.0; based on the Apple Lossless Audio Codec reference implementation, Copyright (c) 2011 Apple Inc., Apache-2.0.
- `github.com/ebitengine/purego` — Apache-2.0; used by the native PCM output helper to call the firmware ALSA library.
- Event command fields and directions were cross-checked with Shairport Sync (MIT), https://github.com/mikebrady/shairport-sync.
- Other transitive Go modules used by the receiver (go-ptp, brutella/hc, google/uuid, grandcat/zeroconf, miekg/dns, golang.org/x/{crypto,net,sys,text,sync,mod,tools}, howett.net/plist, etc.) are distributed under their own open-source licenses.

License copies are in `client/licenses/airplay/`:

- `station-airplay-Apache-2.0.txt`
- `go-aac-LGPL-3.0.txt`
- `go-aac-GPL-3.0.txt`
- `saprobe-alac-Apache-2.0.txt`
- `purego-Apache-2.0.txt`

The AirPlay receiver and its PCM helper are built from the unmodified upstream module; see `client/docs/airplay.md` and `client/scripts/build-airplay.sh`.

### Bluetooth proxy (bt-proxy) (client)

`client/btproxy/bt-proxy` is the prebuilt static ARMv7 musl binary from the Yandex Station Extended project:

- Source: https://github.com/Marker284/yandex-station-extended/tree/main/contrib/bt-proxy — CC-BY-4.0, Copyright (c) 2026 Марк Писаренко (hackalice), Yandex Station Extended.
- Binary: https://github.com/Marker284/yandex-station-binaries/raw/main/bin/bt-proxy, SHA-256 `7be9f99584e68b97a8b8f0bb372325911634d16031a9501a862f513fac070d27`.
- Built with Rust crates: zbus 5 (MIT), futures-util (MIT/Apache-2.0), async-io (MIT/Apache-2.0), signal-hook (Apache-2.0/MIT), plus the Rust standard library.
- License text: `client/licenses/btproxy/CC-BY-4.0.txt`; `bus.conf` and `S55zbtproxy` are from the same upstream `contrib/bt-proxy` directory.

## Protocol specifications

- **ESPHome Native API** (ESPHome / Home Assistant, https://esphome.io): message IDs and protobuf field numbers in `client/internal/esphomeapi` follow `esphome/components/api/api.proto`. No ESPHome source code is bundled; the Go implementation is original.
- `github.com/gorilla/websocket` v1.5.3 (BSD-2-Clause) is used by the Sendspin transport.
- **Noise transport** in `client/internal/esphomeapi` and `client/internal/sendspin` uses `github.com/flynn/noise` v1.1.0 (BSD-3-Clause, Copyright (c) 2015 Prime Directive, Inc.).
- **Sendspin protocol** (https://github.com/Sendspin/spec): specification published under the Community Specification License 1.0. `client/internal/sendspin` is an original Go implementation of Sendspin wire primitives (identity, PSK, messages, binary framing).
- **Pulsar** (https://github.com/Morvex885/pulsar, AGPL-3.0) was analyzed as a design reference for the Home Assistant ESPHome satellite and Sendspin ideas; no Pulsar code is bundled or copied.

## Third-party services and trademarks

The project integrates with external services through official APIs. No proprietary service code is bundled; you use your own accounts and keys, and the services' terms apply:

- **Google Gemini Live API** (Gemini Voice) — Google LLC; Gemini and Google are trademarks of Google LLC.
- **OpenAI ChatGPT Voice / Realtime API** — OpenAI; ChatGPT and OpenAI are trademarks of OpenAI.
- **Spotify / Spotifyd** — Spotify AB; playback requires Spotify Premium and the upstream Spotifyd binary (not bundled, see `core/docs/spotify-direct.md`); Spotify is a trademark of Spotify AB.
- **SoundCloud** — SoundCloud Limited; official API.
- **Home Assistant** — Home Assistant Project; REST API.
- **Open-Meteo** and **Meteosource** — weather data providers.
- **RadioPotok** — internet radio catalog and streams.
- **xRocket Pay** — donation payment link only (see [DONATE.md](DONATE.md)); no API token is stored in this repository.

YaGPT is not affiliated with, endorsed by, or sponsored by any of these companies.
