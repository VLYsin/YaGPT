# Gemini Live API на сервере (вход через Google-аккаунт)

Core 0.15.0 умеет использовать официальный **Gemini Live API** (BidiGenerateContent, WebSocket) как голосовой движок: станция отправляет WAV 16 кГц на Core, Core подключается к Gemini Live, получает аудио 24 кГц и возвращает станции WAV 16 кГц. ПК и браузер в тракте не нужны.

## Как войти

Официальный Live API для сторонних приложений авторизуется **API-ключом**, а не cookie-сессией аккаунта. Ключ создаётся под твоим Google-аккаунтом в Google AI Studio:

1. Открой [aistudio.google.com/apikey](https://aistudio.google.com/apikey) под своим Google-аккаунтом.
2. Создай API-ключ (доступность и лимиты зависят от региона/тарифа Google; ключ не равен подписке ChatGPT).
3. Открой Web UI Core: http://127.0.0.1:18780/ui/ → раздел **Голос** → **Gemini Live**.
4. Вставь ключ в поле «API-ключ Gemini» и нажми «Сохранить ключ». Ключ сохраняется только на сервере в `state/secrets/gemini-api-key` (0600) и не возвращается в браузер.
   - Альтернатива без UI: создать файл `state/secrets/gemini-api-key` с ключом и правами 0600, затем перезапустить Core.
5. Нажми «Проверить статус»: должно быть `Gemini Live готов · активный движок: gemini_live · модель gemini-4-live, голос Puck`.
6. Проверь через API:

```sh
TOKEN="$(cat state/api-token)"
curl -s -H "Authorization: Bearer $TOKEN" http://127.0.0.1:18780/v1/voice/gemini/status
curl -s -H "Authorization: Bearer $TOKEN" http://127.0.0.1:18780/v1/status
```

После сохранения ключа новый голосовой запрос сразу использует Gemini (перезапуск не нужен). Удалить ключ можно кнопкой «Удалить ключ» или `DELETE /v1/voice/gemini/key`.

## Таймауты и повтор (25.12.2026)

- Ожидание первого события после отправки аудио ограничено 8 с (`YAGPT_GEMINI_FIRST_TIMEOUT_MS`); раньше зависший обмен висел до таймаута станции (25 с) и повторялся, из-за чего ответ приходил через 30–50 с.
- При таймауте/обрыве/отсутствии аудио Core автоматически повторяет обмен один раз с резервной моделью (`YAGPT_GEMINI_FALLBACK_MODEL`, по умолчанию `gemini-2.5-flash-native-audio-preview-09-2025`). Если текущая модель уже совпадает с резервной, повторяется та же модель.
- Таймаут setup — 6 с (`YAGPT_GEMINI_SETUP_TIMEOUT_MS`), ожидание ответа после tool-response — 20 с (`YAGPT_GEMINI_TOOL_TIMEOUT_MS`).
- Станция делает один запрос с общим таймаутом 24 с; повтор теперь выполняет Core. В debug-логи добавлены `setup complete ms=`, `audio sent bytes=`, `first audio ms=` и `tool call handled count=`.
- Для снижения задержки инструкция Gemini усилена: «не более 8 слов, одним простым предложением». Замер на реальном ключе: первое аудио ~2.2–2.4 с после отправки, полный ответ ~4.9–5.2 с вместо 6–8 с (ответ ~3 с аудио вместо 4.6–5 с).

## Громкость по умолчанию

- Команда «звук N» / «громкость N» без уточнения меняет **голос ассистента** (`target=speech`), а не музыку: так владелец ожидает от голосового ассистента. Для музыки нужно явно «громкость музыки N» (`target=music`), для будильника/таймера — `alarm`/`timer`.
- В инструменте `music_control` добавлен параметр `target`; `volume_up`/`volume_down` без target также меняют речь ассистента, для музыки модель обязана передать `target=music`.

## Модель и голос

- Модель по умолчанию: `gemini-4-live`. Переопределение: `YAGPT_GEMINI_MODEL` (например `gemini-2.5-flash-native-audio-preview-09-2025`).
- Голос по умолчанию: `Puck`. Переопределение: `YAGPT_GEMINI_VOICE`.
- Инструкции: `YAGPT_GEMINI_INSTRUCTIONS`.
- Эндпоинт: `YAGPT_GEMINI_WS_URL` (по умолчанию официальный BidiGenerateContent Google).
- Принудительный выбор движка: `YAGPT_VOICE_ENGINE=gemini_live|realtime_api|chatgpt_voice_app|auto`. В `auto` порядок: Gemini (если есть ключ) → OpenAI Realtime (если есть ключ) → браузерный мост по подписке.

## Протокол

1. WebSocket `BidiGenerateContent?key=...`; `setup` с `models/gemini-4-live`, `responseModalities: ["AUDIO"]`, `speechConfig...prebuiltVoiceConfig.voiceName`, `systemInstruction`.
2. Ожидание `setupComplete` (таймаут 15 с).
3. `realtimeInput.audio` — PCM16 16 кГц little-endian base64, чанками по 32 КБ.
4. `realtimeInput.audioStreamEnd: true`.
5. Сбор `serverContent.modelTurn.parts[].inlineData` (audio 24 кГц) до `serverContent.turnComplete`; ресемплинг 24→16 кГц и WAV станции.

## Ограничения и безопасность

- Это API-ключ Google AI Studio, а не вход по паролю Google. Cookie-сессия gemini.google.com официально не принимается сторонними Live-клиентами; для аккаунтного веб-режима понадобился бы отдельный неофициальный WebRTC-мост.
- Ключ хранится только в `state/secrets/gemini-api-key` (0600), не логируется и не возвращается; не коммитьте `state/`. При удалённом сервере админ-порт держите на loopback/VPN.
- Тарификация и лимиты — по правилам Google для выбранной модели (токены/минуты); проверяйте квоту в AI Studio/Google Cloud.
- Без ключа движок не активен, Core выбирает следующий доступный режим. Живой вызов Gemini проверяется после ввода ключа; mock-тест протокола и HTTP-эндпоинтов пройден.
- Локальных Whisper/Piper нет. Голосовые локальные команды станции по-прежнему только текстовые (`/v1/commands`), голос отвечает через модель.

## Текстовый провайдер Gemini

Сохранённый ключ также включает провайдера `gemini` в `/v1/providers`: `/v1/chat`, `/v1/chat/stream` (один финальный delta), сессии и `/v1/models?provider=gemini`. Модель по умолчанию — `gemini-3.5-flash-lite` (`YAGPT_GEMINI_TEXT_MODEL`), список моделей запрашивается у Google API и фильтруется по `generateContent`.

## Аккаунтный вход без API-ключа

Для входа именно по Google-аккаунту (cookie-сессия gemini.google.com) официальный Live API сторонним клиентам недоступен. Вариант без API-ключа — браузерный мост: открой официальный Gemini Live в Chrome, выбери виртуальные устройства `YaGPT_Browser_Input.monitor` / `YaGPT_Browser_Output` и включи браузерный движок (`YAGPT_VOICE_ENGINE=chatgpt_voice_app`). Это требует машины с браузером и не является серверным аккаунтным протоколом.


## Голосовые команды музыки

В Gemini Live передаются инструменты: play_music(query) и music_control(action, value), где action: pause, resume, stop, status, volume, next, previous, like.
- play_music ищет в локальной медиатеке (state/media, WAV) и разрешённом списке радио (state/radio.json); ставит задание media_play/radio_play на станцию.
- next/previous работают по текущему треку (каталог медиатеки или радио), а если трек запущен вручную — по выбранному плейлисту через /v1/media/queue/action.
- like сохраняет текущий трек в плейлист favorites («Избранное»).
- Источник музыки без Яндекса и без Spotify Premium — собственная медиатека и интернет-радио. Для каталога популярных песен нужен источник (Spotify Premium после решения оплаты или загрузка своих WAV). Команды без слова активации требуют локального всегда-слушающего детектора на станции — в Core инструменты готовы, но аппаратный wake-listener для коротких команд ещё не подключён.

## Ответы Gemini Live и квоты

- Сервер Gemini может присылать JSON не только текстовыми, но и бинарными WebSocket-кадрами; Core принимает оба типа. Раньше бинарные кадры (`setupComplete`, ответы) игнорировались, и turn завершался через 15 секунд с `gemini setup timeout or closed`.
- Ключ Google AI Studio имеет отдельную квоту на live-модели. При `gemini-live-1` API ответил `You exceeded your current quota`; `gemini-4-live` и `gemini-2.5-flash-native-audio-preview-09-2025` на том же ключе работают.
- Ошибка квоты приходит close-кадром с `StatusInternalError`; пользователю следует проверить план и лимиты в Google AI Studio.

## Голосовые инструменты и диалог (24.12.2026)

- systemInstruction требует отвечать только по-русски; speechConfig.languageCode = ru-RU; в инструкцию добавляются текущие дата/время/часовой пояс.
- Добавлены инструменты set_alarm, set_timer, set_reminder, notes_control, stopwatch_control (плюс прежние музыка/громкость/HA/будильник).
- После toolCall Gemini может прислать turnComplete без аудио; Core ждёт следующий turn с аудио (до 25 с) и только потом возвращает WAV.
- Станция после ответа Gemini слушает продолжение диалога без wake-слова: 6 с, вопросы только после VAD (до 450 мс тишины), ведущая тишина обрезается.
- Строгий матчинг wake-фраз: принимается только чистая фраза (повторы одного слова допускаются); смешанные последовательности вроде «pause stop gemini resume» игнорируются.
