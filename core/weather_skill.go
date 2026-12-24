package main

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"
)

var weatherConditions = map[int]string{0: "ясно", 1: "преимущественно ясно", 2: "переменная облачность", 3: "пасмурно", 45: "туман", 48: "изморозевый туман", 51: "слабая морось", 53: "морось", 55: "сильная морось", 56: "слабая ледяная морось", 57: "сильная ледяная морось", 61: "небольшой дождь", 63: "дождь", 65: "сильный дождь", 66: "слабый ледяной дождь", 67: "сильный ледяной дождь", 71: "небольшой снег", 73: "снег", 75: "сильный снег", 77: "снежные зёрна", 80: "небольшой ливень", 81: "ливень", 82: "сильный ливень", 85: "снежные заряды", 86: "сильные снежные заряды", 95: "гроза", 96: "гроза с градом", 99: "гроза с сильным градом"}

func weatherDegrees(v float64) string {
	n := int(math.Round(v))
	a := int(math.Abs(float64(n)))
	word := "градусов"
	if a%100 < 11 || a%100 > 14 {
		switch a % 10 {
		case 1:
			word = "градус"
		case 2, 3, 4:
			word = "градуса"
		}
	}
	return fmt.Sprintf("%d %s", n, word)
}

// day: -1=current, 0=today, 1=tomorrow, 2=day after tomorrow.
func weatherSpeech(r weatherResult, day int, now time.Time) string {
	if day < -1 || day > 6 {
		return "Прогноз доступен на неделю."
	}
	zone, e := time.LoadLocation(r.Timezone)
	if e != nil || r.Timezone == "" {
		return "Не удалось определить местное время прогноза."
	}
	if r.Freshness == "stale" {
		return "Свежих данных о погоде нет. Последнее обновление: " + r.FetchedAt.In(zone).Format("02.01 в 15:04") + "."
	}
	date := now.In(zone).AddDate(0, 0, max(0, day)).Format("2006-01-02")
	condition := func(c *int) string {
		if c == nil {
			return ""
		}
		return weatherConditions[*c]
	}
	if day == -1 {
		if r.Current.Temp == nil || !strings.HasPrefix(r.Current.Time, date+"T") {
			return "Нет актуальных данных о погоде."
		}
		text := "Сейчас " + weatherDegrees(*r.Current.Temp)
		if c := condition(r.Current.Code); c != "" {
			text += ", " + c
		}
		text += "."
		if r.Current.Feels != nil {
			text += " Ощущается как " + weatherDegrees(*r.Current.Feels) + "."
		}
		if r.Current.Wind != nil && *r.Current.Wind >= 0 {
			text += fmt.Sprintf(" Ветер: %.0f км/ч.", math.Round(*r.Current.Wind))
		}
		return text
	}
	for _, d := range r.Daily {
		if d.Date != date {
			continue
		}
		parts := []string{}
		if c := condition(d.Code); c != "" {
			parts = append(parts, c)
		}
		if d.Min != nil && d.Max != nil {
			parts = append(parts, fmt.Sprintf("от %d до %d градусов", int(math.Round(*d.Min)), int(math.Round(*d.Max))))
		}
		if len(parts) > 0 {
			labels := []string{"Сегодня", "Завтра", "Послезавтра", "Через три дня", "Через четыре дня", "Через пять дней", "Через шесть дней"}
			return labels[day] + " " + strings.Join(parts, ", ") + "."
		}
	}
	return "На этот день прогноза пока нет."
}
func parseWeatherIntent(text string) (day int, ok bool) {
	s := strings.Trim(strings.ToLower(strings.Join(strings.Fields(text), " ")), " .!?")
	for _, prefix := range []string{"скажи, ", "скажи ", "покажи "} {
		s = strings.TrimPrefix(s, prefix)
	}
	switch s {
	case "погода", "погоду", "какая погода", "какая сейчас погода", "какой сейчас ветер", "какой ветер", "как ощущается температура", "погода сейчас", "сколько градусов на улице", "weather":
		return -1, true
	}
	for i, d := range []string{"сегодня", "завтра", "послезавтра"} {
		for _, f := range []string{"погода %s", "погоду %s", "погода на %s", "прогноз погоды на %s", "какая погода %s", "какая %s погода", "какая погода будет %s", "какая будет погода %s"} {
			if s == fmt.Sprintf(f, d) {
				return i, true
			}
		}
	}
	return 0, false
}

// Select from the last explicit city search, never by device IP. No persistent change.
func (v *weatherService) registerPreview(s *core, m *http.ServeMux) {
	m.HandleFunc("POST /v1/weather/preview", s.protected(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Query string `json:"query"`
			Index *int   `json:"index"`
		}
		if !decode(w, r, &in) {
			return
		}
		if in.Index == nil || *in.Index < 0 || *in.Index >= 5 || !weatherNameOK(in.Query, 100) {
			fail(w, 400, "invalid_selection", "Select a city from search results")
			return
		}
		v.mu.Lock()
		if v.searchKey != in.Query || time.Since(v.searchAt) >= weatherTTL || *in.Index >= len(v.searchResults) {
			v.mu.Unlock()
			fail(w, 409, "search_expired", "Search again before selecting a city")
			return
		}
		loc := v.searchResults[*in.Index].weatherLocation
		gen := v.generation
		if v.preview != nil && v.preview.Location == loc && time.Since(v.preview.FetchedAt) < weatherTTL {
			o := *v.preview
			o.Cached = true
			v.mu.Unlock()
			respond(w, 200, o)
			return
		}
		v.mu.Unlock()
		select {
		case v.forecastSlot <- struct{}{}:
			defer func() { <-v.forecastSlot }()
		default:
			fail(w, 429, "weather_busy", "Forecast already in progress")
			return
		}
		out, e := v.forecast(r.Context(), loc)
		if e != nil {
			if errors.Is(e, errWeatherRateLimit) {
				fail(w, 429, "weather_rate_limited", "Weather provider rate limit reached")
			} else {
				fail(w, 502, "weather_unavailable", "Forecast unavailable")
			}
			return
		}
		v.mu.Lock()
		if v.generation != gen || v.searchKey != in.Query || *in.Index >= len(v.searchResults) || v.searchResults[*in.Index].weatherLocation != loc {
			v.mu.Unlock()
			fail(w, 409, "location_changed", "Repeat city selection")
			return
		}
		v.preview = &out
		v.mu.Unlock()
		respond(w, 200, out)
	}))
}
