package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"unicode"
)

// User-originated text only. Never accept a stream URL, relative path or provider action.
func (s *core) mediaVoiceCommand(ctx context.Context, h http.Handler, text string, execute bool) (localCommand, bool) {
	t := normalizeCommand(text)
	var name, op, key string
	for _, p := range []struct{ prefix, op, key string }{{"включи радио", "radio_play", "radio_id"}, {"включи запись", "media_play", "media_id"}, {"включи локальную музыку", "media_play", "media_id"}} {
		if t == p.prefix || strings.HasPrefix(t, p.prefix+" ") {
			name = strings.TrimSpace(strings.TrimPrefix(t, p.prefix))
			op, key = p.op, p.key
			break
		}
	}
	if op == "" {
		return localCommand{}, false
	}
	c := localCommand{Intent: op}
	if !textOK(name, 128) || strings.ContainsAny(name, "/\\") || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		c.Text = "Назовите точное название из каталога."
		return c, true
	}
	if ctx.Err() != nil {
		c.Text = "Команда отменена."
		return c, true
	}
	var id string
	matches := 0
	match := func(label, ident string) {
		if normalizeCommand(label) == name {
			matches++
			id = ident
		}
	}
	var code int
	if op == "radio_play" {
		var result struct{ Entries []struct{ ID, Label string } }
		code = turnLocal(ctx, s, h, "GET", "/v1/radio", nil, &result)
		for _, v := range result.Entries {
			match(v.Label, v.ID)
		}
	} else {
		var result struct{ Items []struct{ ID, Title string } }
		code = turnLocal(ctx, s, h, "GET", "/v1/media", nil, &result)
		for _, v := range result.Items {
			match(v.Title, v.ID)
		}
	}
	switch {
	case code != 200:
		c.Text = "Не удалось прочитать каталог."
	case matches == 0:
		c.Text = "Такого названия нет в каталоге."
	case matches > 1:
		c.Text = "Есть несколько записей с таким названием. Уточните названия в каталоге."
	case (op == "radio_play" && !radioID.MatchString(id)) || (op == "media_play" && !mediaIDOK(id)):
		c.Text = "У записи некорректный идентификатор."
	default:
		c.Action = map[string]any{"operation": op, key: id}
		c.Text = "Выбрано: «" + name + "». Воспроизведение не запрошено."
		if execute {
			if ctx.Err() != nil {
				c.Text = "Команда отменена."
				return c, true
			}
			b, _ := json.Marshal(c.Action)
			if turnLocal(ctx, s, h, "POST", "/v1/device/jobs", b, nil) != http.StatusCreated {
				c.Text = "Сервер не подтвердил постановку в очередь."
				return c, true
			}
			c.Executed = true
			c.Text = "Запрос на воспроизведение «" + name + "» поставлен в очередь станции."
		}
	}
	return c, true
}
