# Погода: Open-Meteo и Meteosource

По умолчанию Core использует Open-Meteo (без ключа). Если в `state/secrets/meteosource-api-key` (0600) сохранён ключ Meteosource, прогноз запрашивается через официальный API `https://www.meteosource.com/api/v1/free/point` по координатам выбранного места; поиск города по-прежнему идёт через Open-Meteo/GeoNames.

- Web UI → Погода и место → Meteosource API: сохранить/удалить ключ.
- API: `GET /v1/weather/provider`, `PUT /v1/weather/meteosource/key` `{api_key}`, `DELETE /v1/weather/meteosource/key`.
- Ключ выдаётся в личном кабинете Meteosource (бесплатный тариф), без ключа интеграция не активна.
- После смены ключа кеш прогноза сбрасывается; старый провайдер не подменяется молча: ошибка Meteosource возвращает 502, а кеш может быть отдан как `stale`.
- Текстовые сводки Meteosource переводятся в коды WMO для озвучивания; ветер переводится из м/с в км/ч.
