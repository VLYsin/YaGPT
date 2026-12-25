# Логирование и уровни

## Уровни

| Уровень | Что попадает в журнал |
| --- | --- |
| `debug` | всё из `info` + каждый `wake-check`, детали Gemini Live/Realtime (dial, setup, bytes, ms), попытки wake-turn, инструменты |
| `info` (по умолчанию) | запуск Core, режим голоса, `wake-check` с распознанным словом (`kind`), `turn`/`turn-stream` (engine, outcome, provider, ms), ответы Gemini/Realtime, TTS, объявления |
| `warn` | ошибки и предупреждения: wake ASR недоступен/вернул не 200, обрыв Gemini/Realtime, ошибки TTS, офлайн станции |
| `error` | только ошибки |

### Core

- Переменная `YAGPT_LOG_LEVEL=debug|info|warn|error` задаёт уровень при старте (по умолчанию `info`).
- Сохранённый уровень лежит в `state/logging.json` (`{"level":"debug"}`, 0600) и перекрывает переменную при старте.
- Web UI → группа «Сервер» → страница «Логирование» (или API):
  - `GET /v1/logging` → `{"level":"info","levels":["debug","info","warn","error"],"file":"state/logging.json","env":"YAGPT_LOG_LEVEL"}`;
  - `PUT /v1/logging` `{"level":"debug"}` — применяется сразу и сохраняется; `400` при неизвестном уровне.
- Журнал контейнера: `docker logs -f ya-chatgpt-core`. Строки имеют префикс `[debug]`, `[info]`, `[warn]`.

### Клиент станции

- `config.json` (`/data/opt/etc/yagpt-client/config.json`, 0600): поле `"log_level": "debug|info|warn|error"` (необязательное; при отсутствии — `info`). Неизвестное значение отклоняется при загрузке конфига.
- Переменная `YAGPT_LOG_LEVEL` перекрывает значение из конфига.
- Журнал: `/tmp/yagpt-station.log`; строки также с префиксом `[debug]`/`[info]`/`[warn]`.
- На `debug` дополнительно пишутся попытки wake-turn (`wake turn request: kind=… bytes=… attempt=…`) и отклонённые follow-up.
- Громкость ответа на wake-слово теперь равна категории «речь» (`volumes.json → speech`) без двойного перцептивного масштабирования (раньше при 30% фактически выставлялось 9%).

## Что смотреть при проблемах с wake

1. `journalctl --user -u ya-chatgpt-wake --since '10 min ago'`: строка `vosk='гемини' … -> 'гемини'` означает, что wake-слово распознано; `-> ''` — отброшено.
2. `tail -f /tmp/yagpt-station.log` (клиент, уровень `debug`/`info`): `wake asr text=… kind=gemini`, `wake turn request`, `wake reply played … speech=30`.
3. `docker logs -f ya-chatgpt-core` (уровень `debug`): `wake-check: kind=gemini ms=…`, `turn: device=… engine="gemini" outcome=ok provider=gemini_live ms=…`, `gemini: reply ok bytes=… ms=…` или причина обрыва.
