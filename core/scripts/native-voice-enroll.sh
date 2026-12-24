#!/usr/bin/env bash
# User-run one-time enrollment. Never read an existing Chrome profile or log credentials.
set -euo pipefail
umask 077
ROOT="$(cd -- "$(dirname -- "$0")/.." && pwd)"
UPSTREAM="$ROOT/runtime/native-voice-study/upstream"
if [[ $(id -u) = 0 ]]; then echo 'Запусти от своего обычного пользователя, не через sudo.'; exit 1; fi
command -v uv >/dev/null
[[ -f "$UPSTREAM/tools/browser_login.py" && -r "$HOME/.local/share/station-ssh/known_hosts" ]]
SSH=(ssh -F /dev/null -o StrictHostKeyChecking=yes -o UserKnownHostsFile="$HOME/.local/share/station-ssh/known_hosts" -o BatchMode=yes -o IdentitiesOnly=yes -i "$HOME/.ssh/id_ed25519" -o ConnectTimeout=8 -p 2222 root@${YAGPT_STATION_ADDR:-192.0.2.10})
check_remote='set -eu; test -x /tmp/yagpt-native-voice/client; test "$(sha256sum /tmp/yagpt-native-voice/client | cut -d" " -f1)" = 67b6904996f1b2ba8f68af72690fbb010dd3cd0a30bc57c287084ddf6884fb14; if netstat -lnt | grep -Eq ":5555[[:space:]]"; then echo "Сетевой ADB открыт: вход заблокирован для защиты сессии."; exit 1; fi; for f in /data/quasar/activate_network_adb /data/quasar/activate_adb_quasmodrom /data/quasar_activate_network_adb /data/quasar_activate_adb_quasmodrom; do if test -e "$f"; then echo "Найден маркер автоматического ADB: вход заблокирован."; exit 1; fi; done; test ! -L /data/yandex-station-chatgpt-voice; test ! -L /data/yandex-station-chatgpt-voice/session.json'
"${SSH[@]}" "$check_remote" || { echo 'Не удалось безопасно проверить тестовый Voice-клиент. Обратитесь к администратору.'; exit 1; }
PROBE="$ROOT/runtime/native-voice-study/netcheck/arm64"
if [[ -x "$PROBE" ]]; then
    ACCESS=$("${SSH[@]}" 'set -eu; umask 077; T=$(mktemp -d /tmp/yagpt-public-netcheck.XXXXXX); trap "rm -f \"$T/probe\"; rmdir \"$T\"" EXIT; cat > "$T/probe"; chmod 700 "$T/probe"; "$T/probe"' < "$PROBE") || { echo 'Публичный HTTPS со станции недоступен. Вход не начат.'; exit 1; }
    printf 'Проверка сайта со станции: %s\n' "$ACCESS"
    if [[ "$ACCESS" != public_HTTP=2*"TLS_verified=true" && "$ACCESS" != public_HTTP=3*"TLS_verified=true" ]] || [[ "$ACCESS" == *challenge=true* ]]; then
        echo 'Сайт ChatGPT отклоняет обычный запрос со станции. Отдельный вход остановлен до восстановления доступа; не повторяй вход.'; exit 1
    fi
fi

echo 'Это экспериментальный, НЕофициальный нативный ChatGPT Voice. Не используется API-ключ.'
echo 'Будет открыто новое изолированное окно официального chatgpt.com. Войди сам, не отправляй пароль или коды сюда.'
echo 'После подтверждения сессия этого окна будет сохранена на твоей root-колонке. Она даёт доступ к аккаунту как браузерная сессия; защита и сроки действия зависят от устройства и сервиса.'
echo 'Текущий аккаунт текстового Core не меняется. Voice не запускается автоматически.'
read -r -p 'Если согласен сохранить отдельную сессию на станции, введи СОГЛАСЕН: ' agree
[[ "$agree" = 'СОГЛАСЕН' ]] || { echo 'Вход отменён.'; exit 0; }
BASE="${XDG_RUNTIME_DIR:-/tmp}"; [[ -d "$BASE" && -w "$BASE" ]] || BASE=/tmp
PRIVATE="$(mktemp -d "$BASE/yagpt-voice-login.XXXXXX")"
trap 'rm -rf -- "$PRIVATE"' EXIT
trap 'exit 130' INT TERM HUP
cd "$UPSTREAM"
uv run --locked --no-dev python -B tools/browser_login.py "$PRIVATE/session.json"
[[ -f "$PRIVATE/session.json" && ! -L "$PRIVATE/session.json" ]]
# Recheck secure channel after the interactive browser step and immediately before transfer.
"${SSH[@]}" "$check_remote"
"${SSH[@]}" 'set -eu; umask 077; T=$(mktemp -d /tmp/yagpt-voice-signin.XXXXXX); trap '\''rm -f "$T/session.json"; rmdir "$T"'\'' EXIT; trap '\''exit 130'\'' INT TERM HUP; cat > "$T/session.json"; chmod 600 "$T/session.json"; LD_LIBRARY_PATH=/system/vendor/quasar/libs:/system/vendor/lib:/system/lib:/usr/lib:/lib /tmp/yagpt-native-voice/client auth import --session-json "$T/session.json"' < "$PRIVATE/session.json"
echo 'Вход в Voice завершён. Голосовой режим не запущен. Для теста сообщи YaGPT.'
