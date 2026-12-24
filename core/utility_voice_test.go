package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUtilityUnitCommands(t *testing.T) {
	for _, c := range []struct{ q, answer string }{{"переведи 5 километров в метры", "5000 м."}, {"сколько минут в двух часах", "120 мин."}, {"сколько метров в километре", "1000 м."}, {"сколько минут в два часа", "120 мин."}, {"переведи полтора литра в миллилитры", "1500 мл."}, {"переведи минус 40 градусов цельсия в градусы фаренгейта", "-40 °F."}, {"переведи 68 градусов фаренгейта в градусы цельсия", "20 °C."}, {"переведи 2,54 сантиметра в дюймы", "1 дюйм."}, {"переведи 10 метров в секунду в километры в час", "36 км/ч."}, {"переведи 2 литра в метры", "Это разные величины, напрямую их перевести нельзя."}, {"переведи минус 274 градуса цельсия в градусы фаренгейта", "Температура ниже абсолютного нуля."}, {"сколько длится фильм", ""}, {"переведи NaN литров в миллилитры", ""}, {"переведи -2; перезагрузи станцию в километры", ""}, {"переведи 1e99 км в метры", ""}} {
		out, ok := utilityConvert(c.q)
		if ok != (c.answer != "") || out.Text != c.answer {
			t.Errorf("%s => %#v, %v; want %q", c.q, out, ok, c.answer)
		}
	}
}
func TestUtilityDates(t *testing.T) {
	loc, e := time.LoadLocation("Europe/Berlin")
	if e != nil {
		t.Fatal(e)
	}
	now := time.Date(2024, 3, 30, 22, 45, 0, 0, time.UTC)
	s := &core{}
	for q, want := range map[string]string{"какое будет число через два дня": "понедельник, 1 апреля 2024 года.", "какой был день недели позавчера": "четверг, 28 марта 2024 года.", "какая была дата одну неделю назад": "суббота, 23 марта 2024 года.", "какое будет число через 3661 дней": "", "который час": ""} {
		out, ok := s.utilityVoiceCommand(q, now, loc)
		if ok != (want != "") || out.Text != want {
			t.Errorf("%s => %q, want %q", q, out.Text, want)
		}
	}
}
func TestUtilityLocalBriefing(t *testing.T) {
	now := time.Date(2024, 1, 1, 21, 30, 0, 0, time.UTC)
	loc := time.FixedZone("MSK", 3*3600)
	s := &core{noteStore: newNoteStore(filepath.Join(t.TempDir(), "notes.json")), alarms: &alarmStore{now: func() time.Time { return now }, values: []alarm{{Kind: "alarm", DueAt: now.Add(time.Hour), Label: "Личное"}, {Kind: "alarm", DueAt: now.Add(24 * time.Hour)}, {Kind: "timer", DueAt: now.Add(time.Minute)}}}}
	if _, e := s.noteStore.apply(noteOp{op: "add", kind: "todo", text: "Секретное дело"}, true); e != nil {
		t.Fatal(e)
	}
	out, ok := s.utilityVoiceCommand("утренняя сводка", now, loc)
	if !ok || out.Executed || out.Intent != "daily_briefing" || !strings.Contains(out.Text, "вторник, 2 января") || !strings.Contains(out.Text, "Ближайший в 01:30") || !strings.Contains(out.Text, "дел: 1") || strings.Contains(out.Text, "Личное") || strings.Contains(out.Text, "Секретное") {
		t.Fatal(out)
	}
}

func TestUtilityOnlyFreshCachedWeather(t *testing.T) {
	now := time.Now()
	temp := 7.4
	w := &weatherService{cached: &weatherResult{FetchedAt: now.Add(-time.Minute), Current: weatherNow{Temp: &temp}}}
	s := &core{}
	get := func() string {
		out, _ := s.utilityVoiceCommand("сводка дня", now, time.UTC, w)
		return out.Text
	}
	if !strings.Contains(get(), "7 °C") {
		t.Fatal(get())
	}
	w.cached.FetchedAt = now.Add(-weatherTTL)
	if strings.Contains(get(), "°C") {
		t.Fatal("stale weather served")
	}
	w.cached = nil
	if strings.Contains(get(), "°C") {
		t.Fatal("invented weather")
	}
}
