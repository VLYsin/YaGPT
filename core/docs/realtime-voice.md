# Голос: ChatGPT Voice через аудиомост

В 0.14.0 основной путь без ПК — официальный OpenAI Realtime API по WebSocket (ключ в state/secrets/realtime-api-key, отдельная оплата платформы). Без ключа используется fallback: официальный ChatGPT Voice в приложении/браузере по подписке через виртуальный аудиомост PulseAudio/PipeWire. Подробности: [voice-bridge.md](voice-bridge.md).

GET /v1/voice/integrations перечисляет профили и active-режим; preferred=realtime_api при наличии ключа, иначе chatgpt_voice_app. GET /v1/voice/bridge/status показывает enabled/ready и имена sinks. POST /v1/voice/realtime/preview остаётся проверкой параметров без сетевых запросов.

Официальный Realtime API не вызывался без ключа; протокол проверен mock WebSocket-тестами (ga/legacy). Локальные Whisper/Piper удалены; /v1/stt и /v1/tts возвращают 410. Вход и cookies остаются в официальном браузере; Core их не читает и не хранит.

Ограничения моста: ручной запуск голосового режима в браузере, один полудуплексный оборот за раз, нет перебивания, wake и AEC. Подробности и команды — в voice-bridge.md.


С 0.15.0 добавлен официальный Gemini Live API (BidiGenerateContent, WebSocket) с ключом Google AI Studio на сервере: см. [gemini-live.md](gemini-live.md). Порядок auto: Gemini → OpenAI Realtime → браузерный мост.

## Сравнение с проверенными решениями (ChatGPT Voice по подписке)

- В рецепте [hackalice.me/recipes/llm#chatgpt-web](https://hackalice.me/recipes/llm/#chatgpt-web) описаны два режима Alisa Voice ([rison1337/Alisa-ChatGPT-voice-assistant](https://github.com/rison1337/Alisa-ChatGPT-voice-assistant), Python): нативный (клиент на колонке, ПК не нужен; Мини 2/3, Лайт 1/2, Станция 2) и браузерный мост (фоновый Chromium на Linux-ПК; Лайт 2/Мини 2). Используется аккаунт ChatGPT, API-ключ не нужен; Free и Plus проверены в обоих режимах авторами проекта.
- [Quasar Bridge](https://github.com/skrashevich/quasar-bridge) (Apache-2.0, Go) поддерживает вход в подписку ChatGPT/Codex по OAuth без API-ключа для текстовых ответов (наш Core делает такой же вход: `/api/accounts/authorize`, PKCE, scope `chatgpt.tokens.use.direct`, затем `/v1/models` и `/v1/responses`) и встроенный AirPlay.
- Наши режимы: `realtime_api` (платный API-ключ OpenAI, без ПК и браузера) и браузерный мост `chatgpt_voice_app` (официальная голосовая сессия ChatGPT в браузере по подписке, без API-ключа; требуется ПК с PipeWire/PulseAudio и вручную подготовленными виртуальными sinks, браузер не автоматизируется и cookies не читаются).
- Чего у нашего моста нет по сравнению с Alisa Voice: нативного режима на колонке, автоматического управления браузером/логином, патчей Quasar/VQE и автозапуска нативной подсветки. Эти проекты не дублируйте: на одной колонке должен работать один голосовой стек — либо штатная Алиса с quasar-bridge/Alisa Voice, либо наш YaGPT с отключённым Quasar.
- Проверки: наш мост проверен синтетическим тоном и моками; Free/Plus на живом аккаунте проверены авторами Alisa Voice, не нами.
