# Голос: ChatGPT Voice без ПК и без локальных моделей

## Основной путь без ПК: официальный Realtime API

С версии 0.14.0 Core умеет сам подключаться к официальному OpenAI Realtime API по WebSocket. ПК и браузер в тракте не нужны: станция по TLS отправляет WAV 16 кГц на удалённый Core, Core превращает его в PCM16 24 кГц, отправляет в Realtime API, получает аудио 24 кГц и возвращает станции WAV 16 кГц. Локальных Whisper/Piper нет.

Включение:

1. Создать платный API-ключ OpenAI (отдельный биллинг, не подписка ChatGPT).
2. Положить его в файл `state/secrets/realtime-api-key` с правами `0600` (в чат ключ не передавать).
3. При необходимости задать окружение контейнера: `YAGPT_REALTIME_URL` (по умолчанию `wss://api.openai.com/v1/realtime`), `YAGPT_REALTIME_MODEL` (`gpt-realtime`), `YAGPT_REALTIME_VOICE` (`marin`), `YAGPT_REALTIME_SCHEMA` (`ga` или `legacy`).
4. Перезапустить Core. В логе появится `voice mode: realtime_api`, а `GET /v1/voice/bridge/status` вернёт `mode: realtime_api`, `ready: true`.

Если файла ключа нет, Core автоматически выбирает прежний браузерный мост (режим `chatgpt_voice_app`). Стоимость запросов Realtime API контролируется только на стороне аккаунта OpenAI: задайте лимиты в кабинете. Живой вызов API не выполнялся без ключа; протокол проверен mock-сервером (схемы ga и legacy).

Для удалённого сервера: `YAGPT_DEVICE_LISTEN=0.0.0.0` в compose (или адрес VPN), редирект/фаервол только на TLS-порт станции, админ-порт остаётся на 127.0.0.1. Сертификат device listener и `config.json` станции должны соответствовать новому адресу; используйте `cmd/yagpt-provision` и перевыпуск сертификата с нужным SAN. Станция должна иметь исходящий доступ к серверу (VPN или публичный TLS-порт).

## Fallback: браузерный мост по подписке


С версии 0.13.0 локальные Whisper, Piper, MatTTS и Vosk удалены из продукта и образа. Речь обслуживает официальная голосовая сессия ChatGPT в браузере через виртуальный аудиомост PulseAudio/PipeWire. Платный API-ключ не используется.

## Как работает один голосовой оборот

1. Станция записывает фразу (кнопка/talk) и отправляет WAV 16 кГц моно на `POST /device/v1/turn` (или `/device/v1/turn-stream`).
2. Core проигрывает этот WAV в виртуальный sink `yagpt_voice_input`. Браузер Chrome с открытым официальным ChatGPT Voice выбирает микрофон `YaGPT_Browser_Microphone` (remap-source `yagpt_voice_input_mic`; monitor — только запасной вариант).
3. ChatGPT отвечает голосом в sink `yagpt_voice_output` (в браузере выбран динамик `YaGPT_Browser_Output`).
4. Core параллельно с воспроизведением вопроса запускает захват `yagpt_voice_output.monitor` через `parec`, отбрасывает кадры старше 120 мс, ждёт начало речи (порог RMS), собирает ответ и завершает запись после 1,2 с тишины. Перед ходом проверяет потоки выделенного Chromium-профиля в PulseAudio/PipeWire: переводит source-output на `yagpt_voice_input_mic` (или monitor), sink-input на `yagpt_voice_output`, снимает mute только с этих потоков; если захвата ещё нет, повторяет проверку до 1,5 с (поток может пересоздаваться), затем возвращает `voice_bridge_unavailable`.
5. Ответ проходит пиковый лимитер (подъём до +6 дБ, потолок 0,95 полной шкалы, восстановление усиления только в цифровой тишине) и возвращается станции WAV 16 кГц.

Один оборот — один запрос: мост полудуплексный, перебивание и постоянный диалог не реализованы. Пока ChatGPT молчит больше 30 с, возвращается `voice_bridge_timeout`. Вход в аккаунт и выбор голоса остаются в официальном браузере; cookies и сессии не экспортируются и не сохраняются Core.

## Включение на ПК

```sh
bash scripts/browser-voice-audio.py prepare
bash scripts/browser-voice-audio.py status
```

`prepare` создаёт два null-sink модуля (`yagpt_voice_input`, `yagpt_voice_output`) и `module-remap-source` `yagpt_voice_input_mic` (обычный микрофон, видимый Chromium; monitor-источники браузеры часто скрывают). Устройства по умолчанию не меняются; `remove` удаляет только свои модули.

В Chrome откройте официальный ChatGPT Voice и выберите:

- микрофон: `YaGPT_Browser_Microphone` (или `YaGPT_Browser_Input.monitor`, если remap недоступен);
- динамик: `YaGPT_Browser_Output`.

Core должен быть запущен с `YAGPT_VOICE_BRIDGE=1` и смонтированными PulseAudio-сокетом и cookie (см. `compose.yaml`). Проверка:

```sh
TOKEN="$(cat state/api-token)"
curl -s -H "Authorization: Bearer $TOKEN" http://127.0.0.1:18780/v1/voice/bridge/status
```

Ответ содержит `enabled`, `ready`, имена sink-ов, `local_speech: false`, а для браузерного режима — `browser_profile`, `browser_running`, `browser_capture`, `browser_error`. В Web UI раздел «Голос» показывает состояние моста и позволяет отправить WAV на проверку.

Диагностика маршрута микрофона (короткий тон 440 Гц подаётся в `yagpt_voice_input` и снимается с `yagpt_voice_input_mic`; глобальные устройства не меняются, а потоки захвата выделенного браузера на время проверки приглушаются и затем восстанавливаются, чтобы тон не ушёл в активный звонок ChatGPT):

```sh
curl -s -X POST -H "Authorization: Bearer $TOKEN" http://127.0.0.1:18780/v1/voice/bridge/probe
```

Поля ответа: `microphone_route_ok`, `peak_rms`, `input_source`, `browser_running`, `browser_capture`, `browser_error`; `ok` истинен только когда тон прошёл и в выделенном браузере есть активный захват микрофона.

Опциональная live-проверка только с PulseAudio (без браузера и ChatGPT, синтетический тон):

```sh
YAGPT_VOICE_BRIDGE=1 YAGPT_VOICE_BRIDGE_LIVE_TEST=1 go test -run TestVoiceBridgeProbeLive -v .
YAGPT_VOICE_BRIDGE=1 YAGPT_VOICE_BRIDGE_LIVE_TEST=1 go test -run TestVoiceBridgeLive -v .
```

## Ограничения и безопасность

- Контейнер получает доступ к пользовательскому аудиосерверу хоста (сокет и cookie только для чтения). Не монтируйте сокет на многопользовательском хосте и не публикуйте порты наружу. При выключенном `YAGPT_VOICE_BRIDGE` мост отвечает `503 voice_bridge_unavailable` и команды аудио не запускает.
- Аудио не покидает ПК через Core: его обрабатывает браузер официального ChatGPT. Core не хранит и не логирует аудио; временный WAV удаляется после запроса.
- Слова «поставь таймер», «который час» и т. п. теперь обрабатывает ChatGPT Voice как обычный разговор. Локальные команды станции (`/v1/commands`) и текстовый чат Web UI по-прежнему работают по тексту, но голосовой путь больше не запускает локальные действия устройства.
- `POST /v1/stt` возвращает `410 voice_disabled`. `POST /v1/tts` и задание станции `say` (объявления Jarvis) озвучивают текст только через отдельный TTS, явно включённый `YAGPT_TTS_ENGINE=gemini_live|realtime_api` (по умолчанию выключен, 503 `tts_unavailable`); активный диалоговый ассистент для этого не используется.
- Мост требует, чтобы браузер с ChatGPT Voice был открыт и выбраны виртуальные устройства. Автоматический wake, AEC и потоковый диалог не входят в этот этап.


## Изолированный браузер (как в Alisa Voice)

Скрипт `scripts/browser-voice-open.sh` запускает Chromium/Chrome с отдельным профилем и переменными `PULSE_SOURCE`/`PULSE_SINK`: источник `yagpt_voice_input_mic` (remap-source, видимый браузеру как обычный микрофон; задаётся до запуска через `prepare`) и sink `yagpt_voice_output`. Скрипт заранее проверяет наличие источника и подсказывает `prepare`, если его нет. Глобальные устройства ввода/вывода и cookies других профилей не меняются; вход и голосовой режим выполняются вручную в официальном интерфейсе ChatGPT. Профиль хранится в `~/.local/state/yagpt/chatgpt-voice-profile` (или `YAGPT_VOICE_PROFILE`).

```sh
python3 scripts/browser-voice-audio.py prepare
sh scripts/browser-voice-open.sh https://chatgpt.com/
```

Из [Alisa-ChatGPT-voice-assistant](https://github.com/rison1337/Alisa-ChatGPT-voice-assistant) перенесены: отдельный remap-source для микрофона, маршрутизация и снятие mute у потоков выделенного Chromium-профиля, параллельный захват ответа во время вопроса, отбрасывание устаревших кадров >120 мс, повторная проверка активного захвата перед ходом (до 1,5 с), пиковый лимитер ответа (SpeechGain), диагностика маршрута тоном (voice_probe) и признак запущенного выделенного браузера в статусе; ошибки моста отдаются только собственными метками. Не переносились патчи Quasar/VQE, SSH-аудиотап станции и автоматизация входа/управления браузером; cookies не читаются. Free/Plus на живом аккаунте проверены авторами Alisa Voice; наш мост проверялся синтетическим тоном.
