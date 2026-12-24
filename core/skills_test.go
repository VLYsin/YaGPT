package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestSkillDurations(t *testing.T) {
	for str, want := range map[string]int{
		"час и двадцать три минуты": 4980, "две минуты тридцать секунд": 150, "полчаса": 1800, "полтора часа": 5400, "триста сорок два дня": 342 * 86400, "одна минута и одна секунда": 61,
		"две минуты и": 0, "двадцать тринадцать минут": 0, "два два часа": 0, "две минуты три часа": 0, "минут": 0, "99999999 дней": 0, "минуту мусор": 0, "": 0,
	} {
		got, ok := spokenDuration(str)
		if int(got/time.Second) != want || ok != (want > 0) {
			t.Errorf("%q => %v %v", str, got, ok)
		}
	}
}
func skillCall(t *testing.T, c *core, text string, execute bool, occ *voiceOccurrence, code int) localCommand {
	t.Helper()
	q := map[string]any{"text": text, "execute": execute, "timezone": "Europe/Moscow"}
	if occ != nil {
		q["occurrence"] = occ
	}
	b, _ := json.Marshal(q)
	w := call(c, "POST", "/v1/commands", string(b), true)
	if w.Code != code {
		t.Fatalf("%s: code=%d body=%s", text, w.Code, w.Body.String())
	}
	var o localCommand
	if e := json.Unmarshal(w.Body.Bytes(), &o); e != nil {
		t.Fatal(e)
	}
	return o
}
func TestSkillStatic(t *testing.T) {
	c := testCore(t)
	c.alarms.now = func() time.Time { return time.Date(2026, 12, 31, 22, 10, 0, 0, time.UTC) }
	for text, wa := range map[string][2]string{"какой сегодня день недели": {"date", "пятница, 1 января 2027"}, "какое завтра число": {"date", "суббота, 2 января"}, "вычисли пять разделить на два": {"calculator", "2,5"}, "посчитай десять разделить на ноль": {"calculator", "ноль"}, "сколько будет сто плюс двадцать три": {"calculator", "123"}, "какая сегодня погода": {"weather", ""}, "установи громкость на сто процентов": {"device_action", ""}, "останови музыку": {"device_action", ""}, "громкость 101": {"unknown", ""}, "посчитай два плюс три запусти": {"unknown", ""}, "не отмени таймер": {"unknown", ""}} {
		o := skillCall(t, c, text, true, nil, 200)
		if o.Intent != wa[0] || !strings.Contains(o.Text, wa[1]) || o.Executed {
			t.Errorf("%s: %+v", text, o)
		}
		if strings.HasPrefix(text, "установи громкость") && (o.Action["operation"] != "volume_set" || o.Action["value"] != float64(100)) {
			t.Fatal(o)
		}
	}
}
func TestSkillManageTimers(t *testing.T) {
	c := testCore(t)
	a := skillCall(t, c, "таймер на полчаса с названием каша", true, nil, 200).Alarm
	b := skillCall(t, c, "таймер на двадцать две минуты с названием чай", true, nil, 200).Alarm
	o := skillCall(t, c, "отмени таймер", true, nil, 200)
	if o.Executed || o.Alarm != nil {
		t.Fatal(o)
	}
	o = skillCall(t, c, "покажи таймеры", true, nil, 200)
	if o.Action["count"] != float64(2) || !strings.Contains(o.Text, "чай") {
		t.Fatal(o)
	}
	o = skillCall(t, c, "отмени таймер каша", false, nil, 200)
	if o.Executed || o.Alarm.ID != a.ID {
		t.Fatal(o)
	}
	skillCall(t, c, "отмени таймер каша", true, &voiceOccurrence{b.ID, b.DueAt}, 409)
	o = skillCall(t, c, "отмени таймер "+a.ID, true, &voiceOccurrence{a.ID, a.DueAt}, 200)
	if !o.Executed || len(c.alarms.list("timer", false)) != 1 {
		t.Fatal(o)
	}
	o = skillCall(t, c, "отмени таймер ка", true, nil, 200)
	if o.Executed {
		t.Fatal("partial match")
	}
}
func TestSkillAlarmOccurrence(t *testing.T) {
	c := testCore(t)
	now := time.Date(2026, 12, 24, 7, 0, 0, 0, time.UTC)
	c.alarms.now = func() time.Time { return now }
	a, e := c.alarms.createAlarm("работа", now.Add(time.Hour), "daily", "Europe/Moscow")
	if e != nil {
		t.Fatal(e)
	}
	o := skillCall(t, c, "отложи будильник работа на две минуты", true, nil, 200)
	if o.Executed {
		t.Fatal(o)
	}
	now = now.Add(time.Hour)
	occ := &voiceOccurrence{a.ID, a.DueAt}
	o = skillCall(t, c, "отложи будильник работа на две минуты", true, occ, 200)
	if !o.Executed || o.Alarm.DueAt.Sub(now) != 2*time.Minute {
		t.Fatal(o)
	}
	skillCall(t, c, "отмени будильник работа", true, occ, 409)
	o = skillCall(t, c, "отмени будильник работа", true, &voiceOccurrence{a.ID, o.Alarm.DueAt}, 200)
	rows := c.alarms.list("alarm", false)
	if !o.Executed || len(rows) != 1 || !rows[0].DueAt.Equal(a.DueAt.AddDate(0, 0, 1)) {
		t.Fatal(rows, o)
	}
	loaded, err := loadAlarms(c.alarms.path)
	if err != nil || len(loaded.list("alarm", false)) != 1 {
		t.Fatal(err)
	}
}
func TestSkillVolumeSteps(t *testing.T) {
	c := testCore(t)
	for _, x := range []struct {
		text, op string
		n        int
	}{
		{"погромче", "volume_up", 10}, {"потише на пять процентов", "volume_down", 5}, {"увеличь громкость на 20%", "volume_up", 20}, {"убавь громкость на двадцать один процент", "", 0}, {"потише на 0", "", 0}, {"какая сейчас громкость", "volume_get", 0}, {"статус станции", "status", 0},
	} {
		for _, execute := range []bool{false, true} {
			o := skillCall(t, c, x.text, execute, nil, 200)
			if o.Intent != "device_action" || o.Executed {
				t.Fatal(o)
			}
			if x.op == "" {
				if o.Action != nil {
					t.Fatal(o)
				}
				continue
			}
			if o.Action["operation"] != x.op || x.n > 0 && o.Action["value"] != float64(x.n) {
				t.Fatal(x, o)
			}
			if x.n == 0 && o.Action["value"] != nil {
				t.Fatal(o)
			}
		}
	}
}
