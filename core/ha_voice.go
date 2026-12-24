package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"unicode"
)

// haVoiceCommand must only receive a user's original command, never model output.
// Both paths are compiled constants; the network-facing HA handler rechecks its allowlist.
func (s *core) haVoiceCommand(ctx context.Context, h http.Handler, text string, execute bool) (localCommand, bool) {
	if len(text) > 600 {
		return localCommand{}, false
	}
	v := normalizeCommand(text)
	verb, name, ok := strings.Cut(v, " ")
	action := ""
	switch verb {
	case "включи":
		action = "turn_on"
	case "выключи":
		action = "turn_off"
	default:
		return localCommand{}, false
	}
	if !ok || len(name) > 160 || name == "" {
		return localCommand{}, false
	}
	for _, r := range name {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != ' ' && r != '-' {
			return localCommand{}, false
		}
	}
	for _, w := range strings.Fields(name) {
		switch w {
		case "и", "затем", "потом", "или", "если", "кроме", "через", "после", "когда", "не":
			return localCommand{}, false
		}
	}
	cmd := localCommand{Intent: "homeassistant"}
	if ctx.Err() != nil {
		cmd.Text = "Команда отменена."
		return cmd, true
	}
	req, _ := json.Marshal(map[string]string{"name": name, "action": action})
	var result struct {
		Entity  string `json:"entity_id"`
		Action  string `json:"action"`
		Preview bool   `json:"preview"`
	}
	code := turnLocal(ctx, s, h, http.MethodPost, "/v1/ha/resolve", req, &result)
	if code != 200 {
		switch code {
		case 403:
			cmd.Text = "Это действие не разрешено для устройства."
		case 404:
			cmd.Text = "Не нашла устройство с таким именем в списке умного дома."
		case 409:
			cmd.Text = "Не удалось однозначно выбрать устройство. Проверьте подключение и имена в настройках умного дома."
		default:
			cmd.Text = "Не удалось проверить устройство умного дома."
		}
		return cmd, true
	}
	domain, _, _ := strings.Cut(result.Entity, ".")
	if !result.Preview || result.Action != action || !haEntityID.MatchString(result.Entity) || (domain != "light" && domain != "switch" && domain != "media_player") {
		cmd.Text = "Голосом можно управлять только разрешённым светом, выключателями и медиаустройствами."
		return cmd, true
	}
	body := map[string]string{"entity_id": result.Entity, "action": action}
	cmd.Action = map[string]any{"method": "POST", "path": "/v1/ha/action", "body": body}
	cmd.Text = "Команда для устройства «" + name + "» подготовлена, но не отправлена."
	if !execute {
		return cmd, true
	}
	if ctx.Err() != nil {
		cmd.Text = "Команда отменена."
		return cmd, true
	}
	req, _ = json.Marshal(body)
	var ack struct {
		Entity   string `json:"entity_id"`
		Action   string `json:"action"`
		Accepted bool   `json:"accepted"`
	}
	code = turnLocal(ctx, s, h, http.MethodPost, "/v1/ha/action", req, &ack)
	if code != 200 || !ack.Accepted || ack.Entity != result.Entity || ack.Action != action {
		cmd.Text = "Подтверждения от Home Assistant нет. Проверьте состояние устройства."
		return cmd, true
	}
	cmd.Text = "Home Assistant принял команду для устройства «" + name + "»."
	cmd.Executed = true
	return cmd, true
}
