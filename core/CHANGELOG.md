## 0.23.0 — сервер и клиент станции 0.9.0, 2026-12-26

- Для запроса `wake-check?mode=idle` серверный TFLite удерживает имя в начале вопроса, даже если дальше слово «пауза» получило более высокую оценку. При `mode=ring` принимаются только `stop` и `snooze`. Старый клиент без параметра сохраняет прежний выбор. Вне звонка клиент не считает две части речи с паузой от 50 мс одной командой таймера.
- При известной версии станции ниже 0.9.0 Core отклоняет разовую громкость с `409 say_volume_unsupported` и не выдаёт такому клиенту задания `say` с `value`. Объявления без `volume` по-прежнему доступны.
- Исправлена сборка Core из чистого Git-архива: в `vendor` включены два файла `coverage.go` из `golang.org/x/text`. Docker-контекст ограничен исходниками сборки и ресурсами. Службы распознавания обновляются отдельно от образа Core.

- Статус Gemini и открытие вкладки «Голос» не запускают сеанс и загрузку каталога. Обе проверки запускаются вручную; остаток квоты не измеряется. До корректного подтверждения setup аудио не отправляется. Сырые ошибки провайдера не выводятся в голосовую диагностику.
- Прямой вопрос, начатый в первом трёхсекундном фрагменте, дочитывается до паузы или общего лимита 6 с. Вне звонка длинная фоновая речь не проверяется повторно до паузы, а одиночные команды таймера ограничены 1,3 с. Добавлен отдельный прогон корпуса с `-tags wakecorpus`.
- Обновление телеметрии не разрешает повторное нажатие голосового старта во время запроса. При явном mute Core отклоняет новые `listen` и `dialog`, но не блокирует отмену.
- В Web UI добавлен вход без сохранения ключа, исправлены состояние секундомера и предвывод дневной/ночной яркости часов. Чтение профиля выполняется до его сохранения.
- Исправлена форма логирования, добавлены отдельный уровень клиента через heartbeat, статусы wake и проверка распознавателя без отправки аудио.
- Для TFLite исправлены запуск по `--model`, индекс filler и применение порогов имён; добавлены время имени и оценка речи после него. В Vosk уменьшены ложные активации; временный файл проверки удаляется, в журнал не записывается расшифровка.
- Клиент поддерживает опциональный Go-детектор для комплектной модели. Локальный флаг `disable_wake` останавливает автоматический захват и поиск команд звонка, но не заменяет аппаратный mute. В серверном режиме микрофон читается и во время проверки имени. Окно ожидания отдельного вопроса ограничено временем захвата; предусмотрены остановка при mute и защита от фоновой речи.
- **Совместимость:** для вызова инструментов через `/v1/voice`, `/device/v1/voice` и `/device/v1/turn` нужен явный `execute=true`. Загрузка WAV из Web UI — только предпросмотр. Gemini не повторяет ход после вызова инструмента и не исполняет заново дубликат вызова в том же обмене.
- В очереди после перезапуска восстанавливаются аргументы заданий. Разовая громкость объявления входит в `say`; для Home Assistant есть отдельный ключ и `POST /v1/ha/announce`.
- Браузерный мост распознаёт выделенный профиль Chrome через метку PulseAudio без доступа к процессам хоста из Docker. Проверка `?engine=gpt` работает отдельно от основного Gemini, GET статуса не меняет звук.
- В клиенте ESPHome исправлены блокировка статуса при завершении аудио, освобождение сессии, обрезание конца TTS и лишнее подтверждение объявления.

## 0.22.0 — дополнения в релизных архивах v0.22.0 (2026-12-25)
- Свой TFLite-wake как у spotter Алисы (25.12): обучена потоковая многоклассовая модель `filler/gemini/gpt/stop/snooze/resume` (`core/scripts/wake-custom/model.tflite`, 50k параметров) на синтезе Piper+Silero, с трудными негативами и аугментацией громкости до −32 дБ; скрипты обучения/оценки в `core/scripts/wake-custom/`. `wake-tflite.py` поддерживает пороги по классам (`--thresholds`), сглаживание (`--smooth`), 40/80 признаков, игнорирует filler. Core переключается на `local_tflite` (`/v1/components`); в клиенте снижены пороги VAD (60/200) и пауза 300 мс, `stop` без активного будильника трактует как остановку диалога. На отложенном синтетическом голосе recall 0.55–0.88; на реальном голосе/шуме требует дообучения. Станция пока оставлена на Алисе.
- Скорость и стабильность голоса (25.12): Whisper запускается только при кандидате Vosk (или для короткого фрагмента ≤1.2 с), `-t 8`, в журнале `whisper_ms`; fuzzy-проверка начала слитной фразы по скелету согласных (`джмн`/`гмн`/`жмн`). Gemini Live: таймаут первого события 6 с (`YAGPT_GEMINI_FIRST_TIMEOUT_MS`), автоматический повтор с резервной моделью (`YAGPT_GEMINI_FALLBACK_MODEL`), setup 6 с, после tool-response 20 с; станция делает один запрос с таймаутом 20 с. Исправлено 25–50-секундное зависание при отсутствии ответа Gemini. Инструкция Gemini усилена: ответ до 8 слов, одним простым предложением (типичный ответ через Core ~5 с, первое аудио ~2.3 с, вместо 10–30 с).
- Громкость по умолчанию: «звук/громкость N» без уточнения теперь меняет голос ассистента (`target=speech`), а не музыку; для музыки нужна явная фраза «громкость музыки N». В `music_control` добавлен `target`; таймаут первого ответа Gemini увеличен до 8 с, станция ждёт до 24 с.
- Громкость речи: перцептивная кривая на станции (30% → 9% амплитуды / −21 дБ, 50% → 25% / −12 дБ, 100% → 100%); будильник, таймер и музыка остаются линейными.
- Wake-слова в слитной фразе: «Джемини, что делаешь» Whisper слышит как «джаминичтоделаешь»; добавлено нечёткое сравнение начала фразы (одна опечатка от «джемини/гемини/жемини/джимини/джипити»), чтобы такие фразы не отклонялись. Длинные посторонние фразы по-прежнему отбрасываются.
- Wake и команды: wake-слова и команды принимаются только при подтверждении Whisper (короткий фрагмент ≤8 букв допускается для голоса владельца), длинные посторонние фразы отклоняются; «стоп» = отмена диалога (`cancel`), будильник/таймер только по «стоп/убери/отключи/удали будильник», «стоп таймер»; Core сохраняет kind `cancel`.
- Web UI: тёмный дашборд в стиле Pinterest — сайдбар с брендом и иконками, hero с точечными часами, KPI-карточки, карточная вёрстка форм и списков, тёмная тема по умолчанию; мобильная лента разделов без горизонтального переполнения; docs/ui.md.
- Sendspin, фаза 3: транспорт WebSocket/Noise KKpsk2 и PCM-клиент player@v1 (`cmd/station-sendspin`); в клиентский архив добавлен `yagpt-station-sendspin`; FLAC/Opus-декодирование — следующий этап.
- Компоненты станции: `GET/PUT /v1/components`, ключ ESPHome и PSK Sendspin (`state/components.json` 0600, секреты в `state/secrets/`), страница Web UI «Компоненты станции»; секреты не возвращаются API.
- Локальный TFLite wake: `scripts/wake-tflite.py`, движок `local_tflite` в ядре (`YAGPT_WAKE_TFLITE_URL`); совместимая модель и проверка на слове не выполнены (заводская модель использует custom op LINEAR_FP16).
- Логирование с уровнями `debug/info/warn/error`: конфиг (`YAGPT_LOG_LEVEL`, `state/logging.json`), API `GET/PUT /v1/logging`, страница Web UI «Логирование», подробные логи wake-check/turn/Gemini/Realtime/TTS; у клиента станции уровень в `config.json` (`log_level`) или `YAGPT_LOG_LEVEL`, префиксы `[debug]/[info]/[warn]`; исправлена громкость ответа на wake (было двойное масштабирование: 30% → 9%).
- Jarvis-слой и разделение ассистентов: `POST /v1/announce` (объявление → задания `volume_set`/`say`), `POST /v1/tts` через отдельный явный `YAGPT_TTS_ENGINE=gemini_live|realtime_api` (не активный ассистент), текстовый синтез Gemini Live/Realtime API; `engine` теперь учитывается и в `/device/v1/turn-stream` (gemini → Gemini Live, gpt → ChatGPT, без fallback на другого ассистента); docs/jarvis.md.
- YouTube Music (по решению владельца, как в ytm-alice): публичный поиск InnerTube `POST /v1/youtube/search` и резолв потока `GET /v1/youtube/stream/{id}` (`kkdai/youtube/v2`, `audio/mp4`), задание станции `youtube_play`, голосовая команда `play_music` («включи на ютубе …»), очередь `kind:"youtube"`; станция качает googlevideo диапазонами ≤1 МиБ с обновлением URL при 403 и декодирует AAC через `qtdemux ! aacparse ! faad`.
- Браузерный мост ChatGPT Voice (паритет с Alisa-ChatGPT-voice-assistant): remap-источник микрофона `yagpt_voice_input_mic`, маршрутизация и снятие mute потоков выделенного Chromium, параллельный захват ответа с ожиданием активного захвата до 1,5 с и отбрасыванием кадров старше 120 мс, пиковый лимитер ответа, `POST /v1/voice/bridge/probe` (тон с временным приглушением потоков браузера), признак `browser_running`, безопасные метки ошибок.
- Web UI: токен хранится в localStorage и вход выполняется автоматически; env-переопределения `YAGPT_DATA_DIR`/`YAGPT_ASSETS`/`YAGPT_ADMIN_ADDR`/`YAGPT_DEVICE_ADDR`; страница «Компоненты станции».
## 0.22.0 — усиление клиента станции: аудиофокус, doctor, обновления, Spotifyd по требованию, 2026-12-24
- Аудиофокус: приоритеты заданий (будильник > голос > музыка > Spotify > служебные), стабильная сортировка очереди, голосовой ответ вытесняет только наш музыкальный процесс, будильник останавливает наш плеер перед сигналом; Quasar/Алиса не затрагиваются.
- Диагностика `yagpt-station doctor [--json]`: read-only проверки конфига, состояния, ALSA/PCM, mute, штатных бинарников, памяти и места.
- Безопасные обновления: `update-verify`/`update-apply`/`update-rollback` с Ed25519-подписью, SHA-256, атомарной заменой и `.rollback`.
- Spotifyd по требованию (`spotifyd-run --enable --idle`): проверка MemAvailable, SHA-256 архива/ELF, временная распаковка, `--no-audio-cache`, остановка по простою; автозапуска нет.
- Громкость отображается через штатный `yagpt-station-display volume` (best-effort, асинхронно).
- Раздельные громкости: `music` (радио/SoundCloud/медиатека), `alarm` (будильник), `speech` (речь ассистента) в `state_dir/volumes.json` (0600). Голосовой инструмент `set_volume(value,target)` и `music_control volume/volume_up/volume_down` с `volume_target`; без target — `music`. Старый общий Master сохранён для команд без target. PCM и локальные WAV масштабируются в Go, для потоков используется штатный GStreamer `volume` (при 100% исходный пайплайн).
- Локальные wake-слова Gemini/GPT: dual-KWS (PocketSphinx, ru-pruned-8, фразы джемини/джи пи ти), постоянный станционный контроллер с PDM-захватом, событие `engine=gemini|gpt` в `/device/v1/turn`; Gemini Live и ChatGPT Voice bridge разделены. RAM KWS ~18 МиБ RSS; ложные срабатывания на контрольном корпусе — 0; требуется проверка на реальном голосе.
- Документация: docs/station-hardening.md; тесты на приоритеты, preempt, doctor, подпись/установку/откат, распаковку и idle-stop Spotifyd. go test/vet PASS.
## 0.21.0 — SoundCloud через официальный API (без запуска воспроизведения), 2026-12-23
- Серверный адаптер SoundCloud: GET /v1/soundcloud/status, POST /v1/soundcloud/search (официальный /tracks), GET /v1/soundcloud/stream/{id} (progressive MP3 из /tracks/{id}/streams или redirect /tracks/{id}/stream). Ключ client_id/access_token хранится только в state/secrets/soundcloud.json (0600), не возвращается и не логируется.
- Поток не проходит через Core: новое задание station soundcloud_play и маршрут /device/v1/soundcloud/{id} выдают станции подписанный CDN URL; станция независимо валидирует HTTPS-хост SoundCloud, публичный IPv4, TLS и Content-Type audio/mpeg, затем играет через существующий GStreamer-декодер. HLS/превью отвергаются.
- Голос: Gemini Live play_music(query) после локальной медиатеки и радио ищет в SoundCloud; pause/resume/stop/status/volume и like поддерживают трек SoundCloud, next/previous для SoundCloud пока недоступны.
- Web UI: раздел «Музыка» дополнен статусом и поиском SoundCloud (только ссылки, без кнопки запуска). Добавлены docs/soundcloud.md, mock-тесты API/валидации/плеера; go test и go vet PASS.
## 0.20.0 — голосовое управление Home Assistant и телевизорами, 2026-12-23
- Gemini Live tool home_control(name, action): голосовые команды «включи свет в спальне», «выключи свет в гостиной», «включи телевизор в гостиной» и т.п.; проверка allowlist и выполнение через /v1/ha/resolve + /v1/ha/action.
- Home Assistant: media_player теперь поддерживает действия turn_on/turn_off (важно для LG ThinQ и других ТВ), haVoiceCommand разрешает media_player; инструкции и примеры плейлистов/алиасов для света и ТВ добавлены в UI и docs/homeassistant.md.
- Тесты home_control (mock resolve/action) и общий go test/vet PASS.
## 0.19.0 — голосовые музыкальные команды Gemini Live, 2026-12-23
- Gemini Live tool calling: play_music(query), music_control(pause|resume|stop|status|volume|next|previous|like). Тулзы выполняются на Core через очередь заданий станции (media_play/radio_play/playback_*/volume_set).
- Поиск по локальной медиатеке и разрешённым радиостанциям (без Яндекса); состояние текущего трека, next/previous по каталогу/выбранному плейлисту (fallback через /v1/media/queue/action), like сохраняет текущий трек в плейлист «Избранное».
- Mock-тесты toolCall/toolResponse и поиска; go test/vet PASS. В UI добавлена подсказка по голосовым командам.
## 0.18.1 — рабочая модель Gemini по умолчанию, 2026-12-23
- Текстовый Gemini-провайдер: по умолчанию используется gemini-3.5-flash-lite (переопределяется YAGPT_GEMINI_TEXT_MODEL), она первой отдаётся в каталоге моделей; устранён выбор недоступной модели из списка.
- Живой запрос /v1/chat provider=gemini прошёл успешно (ответ получен), голосовой движок в статусе — gemini_live при сохранённом ключе.

## 0.18.0 — Gemini как провайдер чата, компактная навигация, инструкции HA/Spotify, 2026-12-23
- Gemini добавлен в /v1/providers и текстовый чат: модели запрашиваются у Gemini API (generateContent), ключ берётся из серверного state/secrets/gemini-api-key; поддержаны /v1/chat, /v1/chat/stream, сессии (fallback для стрима), /v1/models?provider=gemini.
- Навигация Web UI сокращена до 5 групп (Обзор, Устройство, Голос и модели, Интеграции, Планировщик) с внутренними под-вкладками; «Голос и модели» теперь открывается как группа.
- Home Assistant: подсказки и кнопка подстановки локального http://<LAN_GATEWAY_IP>:8123, пояснение по долгоживущему токену; интеграция проверена на доступность API (401 без токена).
- Spotify: подробная инструкция входа по Premium через OAuth-порт 8000 (SSH-туннель) и spotifyd authenticate; проверка staged-архива на станции прошла.
- Gemini: пояснение про API-ключ и аккаунтный браузерный мост; провайдер текстового чата появился в списке.
- Тесты: Gemini text mock, все go test/vet, UI smoke обновлён под hash-навигацию.

## 0.17.0 — безопасность, кэширование статики и оптимизация ресурсов, 2026-12-23
- Безопасность: security headers (X-Content-Type-Options, Referrer-Policy, X-Frame-Options, Permissions-Policy, COOP, CORP, HSTS на TLS), строгий CSP для Web UI (script/style/connect/ media self, frame-ancestors none); rate-limit 20 неудачных попыток входа по IP за минуту с 429 (верный токен не блокируется); ключ по-прежнему сравнивается constant-time.
- Производительность: gzip (BestSpeed, sync.Pool) для статики /ui/, /swagger/, /openapi.json; Cache-Control no-cache вместо no-store для статики (условная ревалидация 304), API остаётся no-store. Пул gzip-писателей, без буферизации потоков.
- Ресурсы: контейнер ограничен 128 МиБ RAM (было 192), простой ~4 МиБ; образ ~47 МБ, vendor-сборка.
- Тесты: headers/CSP, gzip/Vary, rate-limit, полный go test/vet, UI smoke 11 разделов × 1440/390 px.

## 0.16.0 — новый адаптивный Web UI и отдельная страница входа, 2026-12-23
- Web UI переработан: полноэкранная страница входа по токену (ключ хранится только в памяти страницы), оболочка панели скрыта до входа; ошибки входа показываются на самой странице.
- Новый адаптивный CSS: тёмная/светлая тема, карточки страниц, улучшенные формы, кнопки, списки, факты, details; мобильная навигация (горизонтальные пилюли), компактный header, отсутствие горизонтального переполнения на 390px; группы разделов в боковом меню.
- В шапке: индикатор сервера, тема, Swagger, статус сессии и выход. Состояние Gemini Live отображается в обзоре.
- Проверено scripts/ui-smoke.js (11 разделов × 2 viewport, вход, формы, тема).

## 0.15.0 — Gemini Live API как серверный голосовой движок, 2026-12-23
- Добавлен движок gemini_live: Core подключается к официальному Gemini Live API (BidiGenerateContent, WebSocket) с ключом из state/secrets/gemini-api-key (0600). Вход в API выполняется на сервере: Web UI → Голос → Gemini Live или файл; ключ не возвращается и не логируется.
- Протокол: setup (model models/gemini-live-1, responseModalities AUDIO, голос Puck, systemInstruction), realtimeInput.audio 16k PCM, audioStreamEnd, сбор serverContent.modelTurn.inlineData 24k и turnComplete; ответ ресемплится в WAV 16k.
- Выбор движка: YAGPT_VOICE_ENGINE=auto|gemini_live|realtime_api|chatgpt_voice_app; по умолчанию Gemini при наличии ключа, затем OpenAI Realtime, затем браузерный мост. GET /v1/voice/bridge/status показывает активный режим.
- Эндпоинты: GET /v1/voice/gemini/status, PUT/DELETE /v1/voice/gemini/key; Web UI раздел Gemini Live со статусом. Настройки: YAGPT_GEMINI_MODEL (gemini-live-1), YAGPT_GEMINI_VOICE (Puck), YAGPT_GEMINI_WS_URL, YAGPT_GEMINI_INSTRUCTIONS.
- Mock WebSocket-тест Gemini (setup/audio/audioStreamEnd/turnComplete), тесты ключа/прав/роутера и HTTP-эндпоинтов; go vet/test PASS. Живой запрос Gemini не выполнялся без ключа.

## 0.14.0 — серверный ChatGPT Voice без ПК: официальный Realtime API, 2026-12-23
- Display 0.3.2: добавлен безопасный режим `yagpt-station-display clock HHMM` — предпросмотр цифр часов с проверкой ownership и авто-возвратом; работает без остановки Quasar и уступает, если native обновил LED.
- Добавлен движок realtime_api: Core сам подключается к официальному OpenAI Realtime API (WebSocket), станция по-прежнему общается с Core по TLS и получает WAV 16 кГц. ПК и браузер в тракте не нужны.
- Ключ берётся только из state/secrets/realtime-api-key (0600); при отсутствии ключа автоматически используется прежний браузерный мост. Настройки: YAGPT_REALTIME_URL, YAGPT_REALTIME_MODEL (по умолчанию gpt-realtime), YAGPT_REALTIME_VOICE (marin), YAGPT_REALTIME_SCHEMA=ga|legacy.
- Входящий WAV 16 кГц ресемплится в 24 кГц PCM16 для API, ответ 24 кГц превращается обратно в WAV 16 кГц; turn и turn-stream используют выбранный движок. GET /v1/voice/bridge/status показывает mode=realtime_api|chatgpt_voice_app.
- Порт device listener в compose можно переопределить через YAGPT_DEVICE_LISTEN (для удалённого сервера; админ-порт остаётся на 127.0.0.1).
- Mock WebSocket-тест Realtime API (ga и legacy схемы), тесты ресемплинга, go vet/test/race PASS. Живой вызов API не выполнялся: ключ не предоставлен.

## 0.13.0 — lightweight core, local speech removed, ChatGPT Voice bridge, 2026-12-23
- Удалены локальные Whisper, Piper, MatTTS, Vosk и ASR/TTS-профили из кода, Docker-образа и UI. POST /v1/stt и /v1/tts отвечают 410 voice_disabled; задание say больше не синтезирует речь.
- Добавлен голосовой мост к официальному ChatGPT Voice в браузере (подписка, без API-ключа): /device/v1/turn и /device/v1/turn-stream проигрывают фразу в yagpt_voice_input, записывают ответ из yagpt_voice_output.monitor и возвращают WAV 16 кГц. Статус: GET /v1/voice/bridge/status.
- Образ уменьшен с ~855 МБ (Python + модели) до ~47 МБ (чистый Go на Alpine + pulseaudio-utils), лимит памяти снижен до 192 МБ, CPU 1. Фактический простой ~3,4 МиБ RSS.
- scripts/browser-voice-audio.py исправлен для PipeWire (pactl без поля index в JSON): парсинг list short modules.
- Web UI: удалены формы STT/TTS/профилей, добавлены статус моста и проверка WAV через /v1/voice.
- Go vet, test и race PASS; live-проверка моста с синтетическим тоном PASS (опциональный тест). Живая сессия ChatGPT в браузере и станция требуют ручной приёмки.

## 0.12.1 / Station 0.8.3 — local ARM acceptance, 2026-12-23
- Server Web UI: direct Spotifyd profile (name, initial volume, bitrate), protected primary device delivery and passive 30 s cache sync. No host streaming or automatic playback; account pairing pending.
- Location settings: city, region, country, coordinates, locale and IANA forecast zone. Device clock timezone stays separately configurable.
- Text command weather uses server speech formatter, including today/tomorrow/staleness; Spotify text no longer mentions YouTube. Voice clock speaks natural Russian and omits the technical IANA identifier.
- Isolated lab only: generated credentials, Docker core, QEMU ARM64 client and ARMhf firmware-library fixture extracted from local backup; no real device access, no private firmware user partition. Hardware tests use explicit synthetic fixtures.

## 0.12.0 / Station 0.8.2 / Display 0.3.0 — staged integrations
- Official Spotify Soloist 2.1.1.5 installed locally, not started; safe command preview, Spotify search links by default, optional read-only Docker mount, no key or pairing.
- Voice app and separate Realtime API profile previews; isolated virtual audio endpoint helper, default audio devices unchanged. Actual ChatGPT Voice audio transport not connected.
- RGB ring (6 zones, 18 channels), clock (34 channels), brightness/effects; staged profile Web UI and read-only primary station sync. Physical preview denied while Quasar is running.
- No switch from stock Alice. API, UI, Go race/vet, synthetic fixtures, local crash/reconnect checks pass.

## 0.11.0 / Station 0.8.1 — 2026-12-22 (test build)
- Admin local metrics and bounded persona profile, synthetic explicit turn-stream API; standard voice path stays default.
- Source-only optional Vosk ASR experiment; not packaged into current Docker runtime.
- Independent Mini 2 PDM explicit capture path: single mic, 63-tap anti-alias filter, 48→16 kHz, physical mute, verified listening display, fail-closed Quasar check.
- Docker Core 0.11 and ARM64 client 0.8.1 installed with original Alice active. Voice mock only, no real provider requests.
- Go tests/race/vet, native synthetic audio, isolated crash/reconnect and physical device synthetic WAV round trip passed. Independent live microphone, wake word and complete Quasar replacement remain unverified.

## 0.10.0 — 2026-12-22
- Explicit two-turn conversation (max 30 s): fresh one-use grant, visible listening frames, no recording at idle; optional in-memory provider-bound context, absolute 60 s lifetime and explicit cleanup. Plain listen unchanged.
- Device jobs long poll up to 10 s for prompt response, backoff/reconnect and stale activation rejection.
- Streaming voice preview, opt-in browser playback and cancellation; primary TLS API fully documented.
- Natural Russian ASR aliases tested with synthetic base/small; exact safe media controls, no guessing side effects.
- Local error cues, optional alarm melody, bounded static-ack cache; native mixer unchanged.
- Weather stale cache on network errors, HA read-only states, protected state readers and legacy calendar boundary handling.
- OAuth invalid_grant requires sign-in again; no token reset on transient errors. Real accounts not queried.

## 0.9.0 — 2026-12-22
- Local calendar with explicit create/delete; natural Russian alarm phrases and weekly repeats.
- Optional bounded news headlines using selected preset and explicit execution only. No configured source by default.
- Staged provider editing for fixed HTTPS presets, separately provided local secret file, no automatic restart or billing.
- Browser geolocation consent and coordinate rounding before explicit save.
- Local private metadata backup/dry-run CLI; no production archive was taken.
- ARM synthetic wake score optimized but quality and worst-case CPU gates fail; explicit safe listen remains the usable mode.

## 0.8.0 — 2026-12-22
- Weekly and custom weekday alarms, DST and idempotent restart handling.
- Local playlist UI and verified natural end-of-WAV receipt, without automatic replay/advance.
- Additional station authentication registry, scoped non-household status/volume/stop commands, local provision CLI.
- Optional voice profile degraded mode, synchronous release of cold TTS, queue retention and revocation durability.
- Explicit listening gated on visible display handshake; native watchdog restores original ALSA, no PCM socket idle. Conversation controller and native keyword engine remain offline experiments until validated.

## 0.7.0 — 2026-12-22
- Streaming text chat and bounded private diagnostics; explicit provider/model, cancellation.
- Local reminder speech, unit conversion, calendar questions, offline daily briefing.
- Persistent local playlists, repeat/shuffle/manual transport. No autoplay on EOF yet.
- Optional offline ASR small model and Mat-TTS voices/styles, validated profiles and memory constraints; default Piper/base.
- Station client 0.5 readiness path, mic GPIO verification. Explicit-only supervisor remains gated until on-device verification.

# 0.1.0 — 2026-12-22
- Новый отдельный Go-сервер в Docker, OpenAPI 3.0 и автономный Swagger UI.
- Локальные Whisper/Piper, текстовый mock, адаптер Sign in with ChatGPT и настраиваемые OpenAI-compatible провайдеры.
- HTTP API для статуса, времени, моделей, STT, TTS, полного голосового запроса и сохранения будильников.
- Тесты мок-провайдера, статусов, авторизации, каталогов, ограничений и персистентности.
- Не добавлен клиент, не изменены Станция, роутер, основной голосовой контейнер или действующие OAuth-профили.

# 0.2.0 — 2026-12-22
- Локальная Web UI с панелями статуса, текста, речи, моделей и интеграций.
- Погода Open-Meteo, поиск города и разрешаемая пользователем геолокация.
- Home Assistant: отдельный токен, разрешённые сущности и действия.
- YouTube Music: официальные ссылки и опциональный YouTube Data API; никакой выгрузки аудио.
- Таймеры, ежедневные будильники, snooze, устойчивые идентификаторы событий и подтверждение доставки.
- Русские локальные команды с предпросмотром, без генерации AI.
- Оптимизация чтения WAV, ограничение конкурентных запросов до обработки файла, повторное использование HTTP transport, холодный Piper BASIC; корректное завершение процессов.
- Сохранена локальная привязка localhost, существующая авторизация, состояние; клиент Станции не добавлен.

# 0.3.0 — 2026-12-22
- Отдельный TLS-порт станции, выделенный сертификат и токен без административных полномочий. Mock по умолчанию.
- Статический ARM64-клиент: heartbeat, локальное время, STT/команды/модель/TTS, проверка mute и безопасное проигрывание. Вход только по явной активации/готовому WAV; родной микрофон не перехватывается.
- Кэш будущих будильников и таймеров с локальным сигналом и подтверждением точного события. Фоновые данные не содержат аудио.
- Состояние устройства в Web UI и GET /v1/devices. Сервис запущен в /data, без автозапуска через rootfs и без вмешательства в Quasar.

# 0.4.0 — 2026-12-22, cycle wave 1
- Single-request device voice turn, capability discovery and bounded timing counters; explicit local commands first, no implicit provider change or retry.
- Device profile settings in local UI, server-side atomic persistence, no token disclosure.
- Expanded Russian local skills: date/time, arithmetic, timers/alarms lists and safe cancellation, device volume/status actions. Client validates enumerated local actions.
- Client alarm scheduler local precise deadlines, durable dedup and ACK retries, native audio priority and offline cache.
- New static native wake runtime prototype and extended training underway outside this release; independent wake remains gated.

# 0.5.0 — cycle wave 2
- Persistent device job queue, expired jobs, idempotent ACK and owned streaming media playback; safe local volume/status/say/media controls.
- Private local WAV library with bounded uploads, quotas and byte Range; Web UI with upload/queue and explicit control.
- Home Assistant configuration via Web UI, write-only key, live allowlist/alias resolution.
- Official SIWC OAuth start/cancel/logout in local admin Web UI; callback on 127.0.0.1:1455 only.
- Opt-in ephemeral conversational sessions (32 sessions/8 pairs/30 min idle), explicit ID, model and owner isolation; no message history by default.
- Native synthetic tap and real Quasar loader test PASS with receiver absent, automatic rollback; no active wake microphone yet.

# 0.6.0 — cycle waves 3–6
- Reminders, notes, shopping, tasks, exact approved media/radio and allowlisted home voice commands, weather speech and forecast previews.
- Device telemetry, explicit local microphone activation with short fresh job, guarded native audio wrapper supervisor (prior dry native integration PASS; no unrequested mic recording).
- Optional warm Piper (10–30s idle eviction, cold default), newer 7-segment animation driver.
- Approved direct radio MP3, real native decoder fakesink PASS; no unrequested playback/source fetch.
- Security fixes: reserved admin owner, staged OAuth client ID, settled-only job receipt eviction, idempotent idle stop, job runner readiness/retry.
- Doctor and rollback guide. Extended wake training still underway; experimental model not activated.

## 0.12.2 (2026-12-23)
- Синхронизация профиля LED, подтверждённый статус и явное применение яркости в самостоятельном режиме.
- Station 0.8.4 / display 0.3.1; OAuth и модель сохранены после рестарта Core.
- Standalone Voice изолирован в runtime/native-voice-study; прямой PDM, аппаратный mute и подтверждение индикации; ждёт аппаратного теста.

## 0.12.3 (2026-12-23)
- Автоматическая загрузка сохранённой геолокации и кэша прогноза, заметок, напоминаний, будильников, таймеров; серверный секундомер с восстановлением состояния. REST и Headless Chrome fixture PASS.
- Диагностика ошибок провайдера и SSE; корректная обработка завершённого потока, HTTP/лимитов и выбор допустимой модели из каталога, без автоматической подмены выбранной модели. Реальный каталог ChatGPT подтвердил 9 доступных моделей, включая gpt-6-sol. Реальная генерация после исправления не выполнялась.
- Отдельная инструкция/ручной сценарий нативного Voice без платного API; вход владельца остаётся обязательным. UI, синтетическая проверка SSH/enrollment и тесты upstream PASS.
- Production 0.12.3 проверен: OAuth connected, провайдер и модель не изменились, сохранённое место configured=true, REST notes/reminders/alarms/timers/cache/stopwatch доступны. Старый compose сохранён в runtime/core-0.12.3-image/compose-0.12.2.rollback.yaml.
