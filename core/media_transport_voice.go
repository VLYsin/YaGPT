package main

import (
	"context"
	"fmt"
	"net/http"
)

// Device actions describe a proposed operation; only the station's explicit
// execute turn can apply it. Never infer actual playback from the queue.
func (s *core) mediaTransportVoice(ctx context.Context, h http.Handler, text string, execute bool) (localCommand, bool) {
	var op string
	switch normalizeCommand(text) {
	case "что сейчас играет", "что играет", "какая музыка сейчас играет", "статус воспроизведения":
		op = "playback_status"
	case "поставь музыку на паузу", "поставь воспроизведение на паузу":
		op = "playback_pause"
	case "продолжи музыку", "возобнови музыку", "продолжи воспроизведение", "сними музыку с паузы":
		op = "playback_resume"
	case "останови плеер", "останови проигрывание музыки":
		op = "playback_stop"
	case "что в очереди", "покажи очередь воспроизведения", "что выбрано в очереди", "какой трек выбран в очереди":
		c := localCommand{Intent: "media_queue_status"}
		var q queueDecision
		if ctx.Err() != nil || turnLocal(ctx, s, h, "GET", "/v1/media/queue", nil, &q) != 200 {
			c.Text = "Не удалось прочитать очередь воспроизведения."
		} else if q.Track == nil {
			c.Text = "В очереди ничего не выбрано."
		} else if !q.Track.valid() || q.Cursor.Index < 0 || q.Cursor.Index >= 64 {
			c.Text = "Не удалось определить выбранную запись."
		} else {
			kind := "запись"
			if q.Track.Kind == "radio" {
				kind = "радиостанция"
			}
			var label string
			if q.Track.Kind == "radio" {
				var r struct{ ID, Label string }
				if turnLocal(ctx, s, h, "GET", "/v1/radio/"+q.Track.ID, nil, &r) == 200 && r.ID == q.Track.ID && mediaTitleOK(r.Label) {
					label = " «" + r.Label + "»"
				}
			} else {
				var cat struct{ Items []struct{ ID, Title string } }
				if turnLocal(ctx, s, h, "GET", "/v1/media", nil, &cat) == 200 {
					for _, e := range cat.Items {
						if e.ID == q.Track.ID && mediaTitleOK(e.Title) {
							label = " «" + e.Title + "»"
							break
						}
					}
				}
			}
			c.Text = fmt.Sprintf("В очереди выбрана %s%s, позиция %d.", kind, label, q.Cursor.Index+1)
		}
		return c, true
	default:
		return localCommand{}, false
	}
	return localCommand{Intent: "device_action", Text: "Команда подготовлена для проигрывателя станции.", Action: map[string]any{"type": "device", "operation": op}}, true
}
