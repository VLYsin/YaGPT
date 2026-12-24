package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestNormalizeVoiceReadOnly(t *testing.T) {
	c := testCore(t)
	c.noteStore = newNoteStore(filepath.Join(t.TempDir(), "notes.json"))
	for raw, intent := range map[string]string{
		"Которые сейчас час.": "time", "Сколько сейчас времени?": "time", "Подскажи, который час?": "time",
		"Подскажи, какая погода сегодня?": "weather", "Покажи мои заметки.": "notes.list",
		"Список заметок!": "notes.list", "Покажи мои напоминания": "reminder", "Какие планы на сегодня?": "calendar",
	} {
		body, _ := json.Marshal(map[string]any{"text": normalizeVoiceInput(raw), "execute": false})
		w := call(c, "POST", "/v1/commands", string(body), true)
		var cmd localCommand
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &cmd) != nil || cmd.Intent != intent || cmd.Executed {
			t.Errorf("%q => %d %+v", raw, w.Code, cmd)
		}
	}
	for _, raw := range []string{"не поставь таймер на пять минут", "поставь таймер на ПЯТЬ минут", "запиши заметку Список заметок", "покажи мои заметки и удали их", "подскажи какой-то час", "Чей сейчас час?", "Это строка.  Не трогай её!", "покажи, не удаляй напоминания"} {
		if got := normalizeVoiceInput(raw); got != raw {
			t.Errorf("unexpected rewrite %q => %q", raw, got)
		}
	}
}

// A small, synthetic regression fixture, not an estimate of recognition accuracy.
func TestVoiceSyntheticRouting(t *testing.T) {
	var rows []struct {
		Phrase, Base, Small, Intent string
		Seconds, Hour               int
	}
	b, e := os.ReadFile("testdata/voice-synthetic-routing.json")
	if e != nil {
		t.Fatal(e)
	}
	if e = json.Unmarshal(b, &rows); e != nil || len(rows) != 23 {
		t.Fatal(e, len(rows))
	}
	c := testCore(t)
	c.noteStore = newNoteStore(filepath.Join(t.TempDir(), "notes.json"))
	c.reminders = newReminderStore(filepath.Join(t.TempDir(), "reminders.json"))
	c.device = &deviceGateway{cfg: deviceConfig{ID: "mini"}}
	preview := func(raw string) localCommand {
		body, _ := json.Marshal(map[string]any{"text": raw, "execute": false, "timezone": "UTC"})
		w := call(c, "POST", "/v1/commands", string(body), true)
		var cmd localCommand
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &cmd) != nil || cmd.Executed {
			t.Fatal(raw, w.Code, cmd)
		}
		return cmd
	}
	var score [2][2]int
	supported := 0
	for _, row := range rows {
		// A missing feature is not counted as a recognition success.
		if row.Intent != "" {
			supported++
		}
		for i, raw := range []string{row.Base, row.Small} {
			for j, txt := range []string{raw, normalizeVoiceInput(raw)} {
				cmd := preview(txt)
				if row.Intent == "" {
					if cmd.Intent != "unknown" {
						t.Logf("capability changed %s => %s", txt, cmd.Intent)
					}
					continue
				}
				if row.Intent == "radio_play" && txt == "включи радио" {
					if cmd.Intent != "radio_play" || cmd.Action != nil || cmd.Text != "Назовите точное название из каталога." {
						t.Fatal("unsafe clarification", cmd)
					}
					continue // clarification is not counted as successful recognition
				}
				if cmd.Intent != row.Intent {
					if j == 1 && cmd.Intent != "unknown" {
						t.Errorf("wrong intent for %q: %v", raw, cmd)
					}
					if j == 1 {
						t.Logf("model[%d] miss: %q => %q", i, row.Phrase, raw)
					}
					continue
				}
				if row.Seconds != 0 || row.Hour != 0 {
					a, _ := cmd.Action["body"].(map[string]any)
					if row.Seconds != 0 && a["duration_seconds"] != float64(row.Seconds) {
						t.Errorf("unsafe duration %q %v", txt, cmd)
						continue
					}
					if row.Hour != 0 {
						v, _ := a["due_at"].(string)
						date, e := time.Parse(time.RFC3339, v)
						if e != nil || date.Hour() != row.Hour || date.Minute() != 0 {
							t.Logf("model[%d] did not produce expected hour for %q: %s", i, txt, cmd.Text)
							if v != "" {
								t.Error("wrong non-empty alarm time")
							}
							continue
						}
					}
				}
				score[i][j]++
			}
		}
	}
	for i, s := range score {
		t.Logf("model[%d] route+time slots: %d -> %d / %d supported phrases", i, s[0], s[1], supported)
		if s[1] < 17 || s[1] < s[0] {
			t.Error("routing regressed")
		}
	}
	if len(c.alarms.values) != 0 {
		t.Fatal("preview mutated alarm store")
	}
}
