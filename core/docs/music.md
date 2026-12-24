# YouTube Music

Работает без аккаунта и ключа в режиме ссылок. На вкладке музыки введите запрос и откройте результат **в официальном интерфейсе YouTube Music**. Сам сервер не включает воспроизведение, не скачивает и не проксирует аудио, не обращается к приватным API и не читает cookies. Доступность конкретного ролика в YouTube Music зависит от каталога, страны и аккаунта. Для физической колонки без клиента этого недостаточно.

- `GET /v1/music/status`: режим `links` или `youtube_data_api`, search_available означает наличие конфигурации для выдачи результатов внутри Web UI (не проверку действительности ключа).
- `POST /v1/music/search` с `{"query":"блюз"}`: без ключа возвращает безопасную ссылку search_url. Запрос покидает сервер лишь при наличии настроенного ключа; без ключа поиск увидит Google при переходе пользователя по ссылке. Выдача не сохраняется.
- `POST /v1/music/open` с `{"video_id":"XXXXXXXXXXX"}`: возвращает ссылку для открытия по явному действию. Не означает, что запущен проигрыватель, и не подтверждает доступность ролика.
- Все маршруты требуют токен YaGPT Core.

Опционально включите **YouTube Data API v3** в собственном Google Cloud-проекте, ограничьте ключ этим API и сохраните лично в `state/secrets/youtube-data.key` c правами 0600. Не публикуйте ключ. Он применяется без перезапуска, ключ не попадает в URL или браузер. Чтобы отключить поиск API, удалите только этот файл. Поиск выполняет один HTTPS GET search.list на явный запрос (расходуется квота Google), не ищет по мере набора. Это поиск YouTube-видео категории Music, а не каталог треков, библиотека или персональные плейлисты YouTube Music. Поле artist в API отображает название канала, не проверенные авторские кредиты.

Источники: [YouTube Data API — search.list](https://developers.google.com/youtube/v3/docs/search/list), [официальный обмен ссылками](https://support.google.com/youtubemusic/answer/9198182), [политики YouTube API](https://developers.google.com/youtube/terms/developer-policies-guide), [Google API keys](https://docs.cloud.google.com/docs/authentication/api-keys-best-practices). При распространении с API явно укажите использование YouTube API Services, ссылки на условия YouTube и политику конфиденциальности Google.

Условия и конфиденциальность: [YouTube Terms](https://www.youtube.com/t/terms), [Google Privacy Policy](https://policies.google.com/privacy). YaGPT Core не связан с Google или YouTube.
