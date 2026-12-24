# Home Assistant

Интеграция использует [официальный REST API Home Assistant](https://contributors.home-assistant.io/core/internals/rest-api/). Не запускает Home Assistant, не сканирует сеть, не читает существующие настройки роутера. Без конфигурации выключена. Команды не отправляются из запросов к LLM.

1. В своём Home Assistant создайте для отдельного пользователя с минимальными правами долгоживущий токен. Не добавляйте его в чат или Git.
2. Сохраните токен в файле `state/secrets/homeassistant.token` (обычный файл, права 0600, владелец тот же, что у процесса внутри контейнера).
3. Создайте `state/homeassistant.json`:

```json
{
  "url": "https://homeassistant.example.org:8123",
  "token_file": "homeassistant.token",
  "entities": {
    "light.desk": ["turn_on", "turn_off"],
    "sensor.room_temperature": []
  }
}
```

Перезапустите только сервер Core. URL — origin, без пути и пароля. По умолчанию нужен HTTPS с проверяемым сертификатом. Если домашний HA доступен только по HTTP: исключительно для доверенной сети допустим частный числовой IP и явное `"allow_private_http":true`; токен при этом идёт открытым текстом. Адрес 127.0.0.1 внутри контейнера — не хост. Конфигурация загружается при старте; новый токен из того же файла читается при каждом вызове.

Все маршруты требуют bearer-токен Core (не HA):
- GET /v1/ha/status — состояние локальной настройки, без запроса к сети. `configured` не означает, что HA доступен.
- POST /v1/ha/check — явная проверка API с токеном; ничего в доме не меняет.
- GET /v1/ha/entities — выбранные сущности: id, имя, состояние, разрешённые действия. Запрашивается состояние каждого разрешённого ID отдельно; не выгружается весь дом.
- POST /v1/ha/action — явное действие: `{"entity_id":"light.desk","action":"turn_on"}`. Успешный ответ `accepted:true` означает, что API HA принял действие, не является подтверждением физического состояния. Изменение проверяется повторным чтением.
- В MVP: turn_on/turn_off для light, switch, fan и input_boolean; media_play, media_pause, media_stop, media_next_track, media_previous_track для media_player. До 32 сущностей. Действия разрешаются для каждой сущности отдельно. Произвольные сервисы, шаблоны, команды оболочки и параметры не поддерживаются.
- На сетевой ошибке повтор не автоматический: сначала проверьте состояние в HA. При удалении токена интеграция перестаёт отправлять запросы. Для отключения уберите конфиг и перезапустите контейнер.

### Live admin settings and voice previews

Admin bearer auth is required for all operations. GET /v1/ha/settings
returns URL, auth_type, token_configured, allow_private_http, entities and aliases,
never a credential or its filename. PUT accepts a partial update. Omitted
fields retain their values; each supplied map replaces the prior map.
Removing an entity also drops its alias. Change the destination only with
a fresh token: an existing credential cannot be forwarded to a new host.
Private HTTP is **unencrypted**, requires explicit opt-in and a literal
private/loopback IP. Prefer HTTPS. A write does not contact HA.

Example PUT body (illustrative only):

    {"url":"https://ha.example.org","token":"YOUR_HA_TOKEN","entities":{"light.desk":["turn_on","turn_off"]},"aliases":{"light.desk":"Настольная лампа"}}

Settings take effect on the next request without restarting Core. A new
token is written to a dedicated mode-0600 file; rotations retire the
previous managed key. DELETE /v1/ha/settings explicitly removes the active
profile and its managed token; externally provisioned key files are not
deleted. Revoking the upstream token must be done in Home Assistant.

POST /v1/ha/resolve with {"name":"Настольная лампа","action":"turn_on"}
returns an exact local preview (entity_id, action, preview=true). It neither
contacts HA nor performs any action; if multiple aliases match, it returns
409. Use a distinct alias or exact entity ID. Only a separate, explicit
POST /v1/ha/action may control an allowlisted device.

## Локальный Home Assistant (пример <LAN_GATEWAY_IP>:8123)

Если HA доступен по HTTP в локальной сети, в Web UI → Умные дома/Home Assistant нажми «Подставить http://<LAN_GATEWAY_IP>:8123», оставь включённым «Разрешить HTTP в доверенной локальной сети», вставь долгоживущий токен (Профиль HA → Безопасность → Долгоживущие токены) в поле «Новый токен» и сохрани. Затем «Проверить связь» и «Загрузить устройства». Для `http://` токен передаётся по сети без шифрования — используй только доверенную LAN.

## Голосовые команды и телевизоры

Gemini Live вызывает инструмент `home_control(name, action)`. Имена берутся из aliases (или entity_id), действия проверяются по allowlist: `turn_on`/`turn_off` для light/switch/media_player, `media_play`, `media_pause`, `media_stop`, `media_next_track`, `media_previous_track` для media_player. Для LG ThinQ добавь ТВ в Home Assistant, разреши `media_player.*` и алиасы вроде «Телевизор в гостиной», «Телевизор на кухне». Фразы: «включи свет в спальне», «выключи свет в гостиной», «включи телевизор в гостиной».
