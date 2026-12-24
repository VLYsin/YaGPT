# Голос: ChatGPT Voice через аудиомост

В 0.14.0 основной путь без ПК — официальный OpenAI Realtime API по WebSocket (ключ в state/secrets/realtime-api-key, отдельная оплата платформы). Без ключа используется fallback: официальный ChatGPT Voice в приложении/браузере по подписке через виртуальный аудиомост PulseAudio/PipeWire. Подробности: [voice-bridge.md](voice-bridge.md).

GET /v1/voice/integrations перечисляет профили и active-режим; preferred=realtime_api при наличии ключа, иначе chatgpt_voice_app. GET /v1/voice/bridge/status показывает enabled/ready и имена sinks. POST /v1/voice/realtime/preview остаётся проверкой параметров без сетевых запросов.

Официальный Realtime API не вызывался без ключа; протокол проверен mock WebSocket-тестами (ga/legacy). Локальные Whisper/Piper удалены; /v1/stt и /v1/tts возвращают 410. Вход и cookies остаются в официальном браузере; Core их не читает и не хранит.

Ограничения моста: ручной запуск голосового режима в браузере, один полудуплексный оборот за раз, нет перебивания, wake и AEC. Подробности и команды — в voice-bridge.md.


С 0.15.0 добавлен официальный Gemini Live API (BidiGenerateContent, WebSocket) с ключом Google AI Studio на сервере: см. [gemini-live.md](gemini-live.md). Порядок auto: Gemini → OpenAI Realtime → браузерный мост.
