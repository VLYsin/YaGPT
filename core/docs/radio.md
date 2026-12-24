# Approved radio catalog

Admin bearer authentication is required. GET /v1/radio returns {"entries":[]}; PUT /v1/radio explicitly approves or replaces one entry, e.g. {"id":"demo","label":"Радио","url":"https://radio.example.com/live.mp3"} (example only). GET or DELETE /v1/radio/{id} reads or removes that approval. Up to 64 stations are persisted in /state/radio.json. The device gateway should expose only exact authenticated GET /device/v1/radio/{id} to the paired station.

The server stores metadata only. It does not resolve, probe, proxy or play URLs. No directory search, third-party credentials, playlists, autoplay, YouTube extraction or implicit approvals. Use a public DNS name, default TLS port, a simple ASCII path, and no credentials, query, fragments or percent encoding. An approved hostname is not proof its DNS address is public.

Future native playback: a voice command selects only an approved ID. Recheck approval when starting playback. Use a bounded HTTPS client with certificate verification, no ambient proxy/cookies/authorization, reject redirects, reject non-public destination IPs including scoped/reserved IPv4 and IPv6, pin the vetted address for the actual dial while preserving the original TLS name. Limit bandwidth, startup/idle times and accepted codecs; reject playlists or container formats with external references. Feed bytes to a known supported GStreamer decoder via stdin/fd with fixed binary and arguments (never interpolate the URL into a shell or pipeline). Stop only the owned child; release audio focus and restore Alice on errors. Hardware/plugin compatibility requires a separate bench test; there is no native playback in this module.

## Каталог станций (24.12.2026)

В `state/radio.json` добавлены прямые MP3-потоки RadioPotok (HTTPS, 443, `audio/mpeg`): DFM, Русское Радио, Монте-Карло, Максимум, Маяк, Вести FM, Наше Радио, Эльдорадио, Хит FM, Радио Джаз, Серебряный Дождь, LoFi Радио. Включать голосом: «включи радио <точное название из каталога>».

Ограничения: Energy FM и Яндекс Радио отдают HLS/AAC-плейлисты (`*.m3u8`) или требуют аккаунт; текущий станционный плеер принимает только прямой MP3 (`audio/mpeg`) без плейлистов, поэтому эти два источника в каталог не добавлены. Для них нужен отдельный HLS/AAC-путь через GStreamer и пересмотр политики URL.
