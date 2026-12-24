# SoundCloud (официальный API)

Интеграция SoundCloud — опциональный адаптер метаданных и разрешения потока через **официальный SoundCloud API**. Сервер не скачивает, не хранит и не проксирует аудио: станция получает от Core подписанный прямой HTTPS-адрес progressive MP3 на CDN SoundCloud и открывает его сама через существующий GStreamer-декодер.

## Настройка

1. Зарегистрируй приложение в SoundCloud для разработчиков и получи собственные `client_id` (при необходимости OAuth `access_token`).
2. Сохрани файл на сервере:
   `state/secrets/soundcloud.json` с правами `0600`:
   ```json
   {"client_id":"ваш_client_id"}
   ```
   Допустимо также `{"client_id":"…","access_token":"…"}`. Ключи не передаются в Web UI, не логируются и не попадают в URL страницы.
3. Настройки применяются без перезапуска. Удали файл, чтобы отключить интеграцию.

## API Core

Все маршруты требуют токен администратора.

- `GET /v1/soundcloud/status` — режим (`unconfigured` / `official_api`), наличие ключа; всегда `playback: station_direct_stream`.
- `POST /v1/soundcloud/search` с `{"query":"ambient"}` — `GET /tracks` официального API, до 5 потоковых треков. Возвращает `id`, `title`, `artist`, `duration_ms`, `url` (permalink), `streamable`.
- `GET /v1/soundcloud/stream/{id}` — разрешает поток: сначала `/tracks/{id}/streams` (только полный progressive MP3, `http_mp3_128_url` / `http_mp3_64_url` / `progressive.url`), затем запасной `/tracks/{id}/stream` с допустимым redirect на CDN. HLS, превью 30 секунд и неизвестные кодеки отвергаются.

Для станции Core публикует только аутентифицированный `GET /device/v1/soundcloud/{id}`, который возвращает `{id,url,provider}`. Станция независимо проверяет URL: только HTTPS, только хосты `soundcloud.com` / `*.soundcloud.com` / `*.sndcdn.com`, публичный IPv4, TLS-проверка, без redirect, заголовки без credentials, только `audio/mpeg`.

## Задание станции и голос

- Задание очереди: `{"operation":"soundcloud_play","soundcloud_id":"123456"}` (TTL по умолчанию 120 с). Станция забирает дескриптор при выполнении и играет поток; аудио через Core не идёт.
- Gemini Live `play_music(query)`: сначала ищет в локальной медиатеке и разрешённом радио, затем (если SoundCloud настроен и запрос не общий вроде «музыка») вызывает поиск SoundCloud и ставит первый потоковый трек.
- `music_control` pause/resume/stop/volume/status работают с потоком; `like` сохраняет трек в «Избранное». `next`/`previous` для SoundCloud пока не реализованы (нет плейлиста/очереди SoundCloud).
- В Web UI раздел «Музыка» показывает статус и поиск SoundCloud. Кнопки запуска воспроизведения в панели нет.

## Ограничения и условия

- Используются только официальные endpoints и твой собственный ключ приложения. Никаких yt-dlp, приватных API, cookies, обхода региональных ограничений и скачивания файлов.
- Доступность конкретного трека зависит от прав SoundCloud: часть треков запрещена для внешнего стриминга, Go+ или отдаётся только превью — такие треки не воспроизводятся.
- Соблюдай [SoundCloud API Terms](https://developers.soundcloud.com/docs/api/terms-of-use) и [Terms of Use](https://soundcloud.com/terms-of-use). Core не связан с SoundCloud.
