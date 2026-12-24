package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"unicode"
)

const haReadPath = "/v1/ha/read-state"

type haReadQuery struct {
	Name    string `json:"name"`
	Preview bool   `json:"preview"`
}
type haReadResult struct {
	State string `json:"state"`
}

// haReadState shares the protected HA routes and their config snapshot/lock.
func haReadState(h *haIntegration, w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var q haReadQuery
	if !decode(w, r, &q) {
		return
	}
	name := haNormalize(q.Name)
	if name == "" || len(name) > 160 {
		fail(w, 400, "invalid_name", "Specify an exact device name")
		return
	}
	if h.status != "configured" {
		fail(w, 409, "ha_not_configured", "Configure Home Assistant first")
		return
	}
	id := ""
	for e := range h.cfg.Entities {
		if name != haNormalize(h.cfg.Aliases[e]) && name != e {
			continue
		}
		if id != "" {
			fail(w, 409, "ha_ambiguous_name", "Device name is ambiguous")
			return
		}
		id = e
	}
	domain, _, _ := strings.Cut(id, ".")
	if !haEntityID.MatchString(id) || (domain != "light" && domain != "switch") {
		fail(w, 404, "ha_not_found", "No eligible device with that name")
		return
	}
	if q.Preview {
		respond(w, 200, haReadResult{"preview"})
		return
	}
	token, p := h.ready()
	if p != nil {
		p.write(w)
		return
	}
	b, p := h.call(r.Context(), token, http.MethodGet, "/api/states/"+id, nil)
	if p != nil {
		p.write(w)
		return
	}
	var v struct {
		Entity string `json:"entity_id"`
		State  string `json:"state"`
	}
	if json.Unmarshal(b, &v) != nil || v.Entity != id {
		fail(w, 502, "ha_invalid_response", "Invalid Home Assistant response")
		return
	}
	switch v.State {
	case "on", "off", "unknown", "unavailable":
	default:
		v.State = "unknown"
	}
	respond(w, 200, haReadResult{v.State})
}

func (s *core) haReadVoice(ctx context.Context, h http.Handler, text string, execute bool) (localCommand, bool) {
	if len(text) > 600 {
		return localCommand{}, false
	}
	v := normalizeCommand(text)
	name := ""
	for _, prefix := range []string{"включен ли ", "включён ли ", "включена ли ", "включено ли ", "горит ли ", "состояние устройства "} {
		if strings.HasPrefix(v, prefix) {
			name = strings.TrimPrefix(v, prefix)
			break
		}
	}
	if name == "" || len(name) > 160 {
		return localCommand{}, false
	}
	for _, r := range name {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != ' ' && r != '-' {
			return localCommand{}, false
		}
	}
	for _, word := range strings.Fields(name) {
		switch word {
		case "и", "затем", "потом", "или", "если", "кроме", "через", "после", "когда", "не":
			return localCommand{}, false
		}
	}
	out := localCommand{Intent: "homeassistant_state", Text: "Не удалось проверить состояние устройства."}
	if ctx.Err() != nil {
		out.Text = "Запрос отменён."
		return out, true
	}
	req, _ := json.Marshal(haReadQuery{name, !execute})
	var result haReadResult
	code := turnLocal(ctx, s, h, http.MethodPost, haReadPath, req, &result)
	if code != 200 {
		switch code {
		case 404:
			out.Text = "Такого устройства нет в списке доступных."
		case 409:
			out.Text = "Проверьте подключение и уникальность имени в настройках умного дома."
		}
		return out, true
	}
	if !execute {
		out.Text = "Запрос состояния подготовлен, но не отправлен."
		return out, true
	}
	switch result.State {
	case "on":
		out.Text = "Устройство включено."
	case "off":
		out.Text = "Устройство выключено."
	case "unknown", "unavailable":
		out.Text = "Состояние устройства сейчас неизвестно."
	default:
		return out, true
	}
	out.Executed = true
	return out, true
}
