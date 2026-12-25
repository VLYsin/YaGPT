# YouTube Music (поиск и поток)

Источник добавлен по решению владельца (запрет на поток YouTube снят) и повторяет схему
[ytm-alice](https://github.com/SPAWNRYS-ban/ytm-alice): публичный поиск YouTube Music
через InnerTube и разрешение аудиопотока `kkdai/youtube/v2`, без аккаунта и без cookies.
Поток идёт напрямую с `*.googlevideo.com` на станцию; Core аудио не проксирует и не хранит.

## API Core

- `GET /v1/youtube/status` — `{provider:"youtube", mode:"youtube_music", configured:true, search_available:true, playback:"station_direct_stream"}`.
- `POST /v1/youtube/search` `{"query":"…"}` — первые 5 треков `{id,title,artist,duration_ms,url}` (кэш 15 минут, при HTTP 429 — пауза 1 минута и `429 youtube_rate_limited`).
- `GET /v1/youtube/stream/{id}` — `{id,url,mime:"audio/mp4",provider:"youtube"}`; URL кэшируется на час. `?refresh=1` сбрасывает кэш и пересоздаёт клиент YouTube (новый URL, если CDN отверг старый).
- Устройство запрашивает `GET /device/v1/youtube/{id}` (поддерживается `?refresh=1`), gateway переписывает путь на `/v1/youtube/stream/{id}`.

## Как устроено

- Поиск: `POST https://music.youtube.com/youtubei/v1/search?alt=json`, контекст `WEB_REMIX`, `params=EgWKAQIIAWoMEA4QChADEAQQCRAF` (песни); разбираются `musicResponsiveListItemRenderer`.
- Поток: `kkdai/youtube/v2` (`GetVideoContext`), выбирается лучший `audio/mp4` формат (`itag 140/139`), URL проверяется на `https` и хост `*.googlevideo.com`.
- Станция качает поток сама, диапазонами не больше 1 МиБ (`Range: bytes=a-b`); полный GET и слишком большие диапазоны googlevideo отвергает с 403. При 403 на диапазоне станция запрашивает у Core новый URL (`?refresh=1`) и продолжает с того же места.
- Декодер станции: `fdsrc fd=0 ! qtdemux ! aacparse ! faad ! audioconvert ! audioresample ! [volume] ! alsasink` (в прошивке есть MP4/AAC-декодер; Matroska/WebM не поддерживается).
- Голос: `play_music` ищет по порядку локальная медиатека → радио → SoundCloud → YouTube Music; фразы вида «включи на ютубе …» очищаются от слов источника. Очередь поддерживает `kind:"youtube"`, задания станции — `youtube_play` с `youtube_id`.

## Проверка (2026-12-25)

- `POST /v1/youtube/search` на локальном Core: `{"query":"кино группа крови"}` → треки «Группа крови» (4:45), «Видели ночь», «Звезда по имени Солнце», «Атаман» и др.
- `GET /v1/youtube/stream/xtxjm7ciwmc` → `mime: audio/mp4`, хост `rr2---sn-4g5ednkl.googlevideo.com`, `Range: bytes=0-1048575` → `206`, `Content-Type: audio/mp4`, прочитан 1 МиБ; `Range: bytes=1048576-2097151` с этого IP → `403` (на свежем URL то же самое).
- Вывод: поиск и резолв работают; с текущего IP провайдера googlevideo отдаёт только первый ~1 МиБ (аналогично ограничению превью у других клиентов). Для полного воспроизведения нужен сетевой маршрут, который разрешает полный поток YouTube (как рекомендует ytm-alice); код готов к обновлению URL при 403, но обойти сетевой лимит на стороне Core нельзя.

## Ограничения и безопасность

- Поиск/поток — неофициальный интерфейс YouTube (InnerTube/плеер), доступность и лимиты зависят от сети и самого YouTube; аккаунт, cookies и лайки не используются (только публичные треки).
- В Core не логируются и не возвращаются подписанные параметры URL потока (`sig`, `lsig`, адреса) — только хост и факт наличия подписи; станция получает URL по device HTTPS.
- В `THIRD_PARTY_NOTICES.md` указан `github.com/kkdai/youtube/v2` (MIT) и его зависимости.
