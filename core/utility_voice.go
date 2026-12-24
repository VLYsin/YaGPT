package main

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Unit aliases are intentionally narrow: ambiguous "градус" requires a named scale.
type utilityUnit struct {
	dimension, name string
	factor, offset  float64
}

var utilityUnits = func() map[string]utilityUnit {
	out := map[string]utilityUnit{}
	add := func(dim, name string, factor, offset float64, aliases string) {
		for _, alias := range strings.Split(aliases, "|") {
			out[alias] = utilityUnit{dim, name, factor, offset}
		}
	}
	add("length", "мм", .001, 0, "мм|миллиметре|миллиметр|миллиметра|миллиметров|миллиметры|миллиметрах")
	add("length", "см", .01, 0, "см|сантиметре|сантиметр|сантиметра|сантиметров|сантиметры|сантиметрах")
	add("length", "м", 1, 0, "м|метре|метр|метра|метров|метры|метрах")
	add("length", "км", 1000, 0, "км|километре|километр|километра|километров|километры|километрах")
	add("length", "дюйм", .0254, 0, "дюйм|дюйма|дюймов|дюймы|дюймах")
	add("length", "фут", .3048, 0, "фут|фута|футов|футы|футах")
	add("length", "миля", 1609.344, 0, "миля|милю|мили|миль|милях")
	add("mass", "г", 1, 0, "г|грамме|грамм|грамма|граммов|граммы|граммах")
	add("mass", "кг", 1000, 0, "кг|килограмме|килограмм|килограмма|килограммов|килограммы|килограммах")
	add("mass", "т", 1000000, 0, "т|тонна|тонну|тонны|тонн|тоннах")
	add("mass", "фунт", 453.59237, 0, "фунт|фунта|фунтов|фунты|фунтах")
	add("volume", "мл", 1, 0, "мл|миллилитр|миллилитра|миллилитров|миллилитры|миллилитрах")
	add("volume", "л", 1000, 0, "л|литре|литр|литра|литров|литры|литрах")
	add("time", "с", 1, 0, "с|секунда|секунду|секунды|секунд|секундах")
	add("time", "мин", 60, 0, "мин|минуте|минута|минуту|минуты|минут|минутах")
	add("time", "ч", 3600, 0, "ч|часе|час|часа|часов|часы|часах")
	add("time", "сут.", 86400, 0, "сутки|суток|сутках|день|дня|дней|дни|днях")
	add("speed", "км/ч", 1, 0, "км/ч|километр в час|километра в час|километров в час|километры в час")
	add("speed", "м/с", 3.6, 0, "м/с|метр в секунду|метра в секунду|метров в секунду|метры в секунду")
	add("temperature", "°C", 1, 0, "°c|°с|цельсий|цельсия|цельсию|градус цельсия|градуса цельсия|градусов цельсия|градусы цельсия|градусах цельсия")
	add("temperature", "°F", 5.0/9, -32*5.0/9, "°f|фаренгейт|фаренгейта|фаренгейту|градус фаренгейта|градуса фаренгейта|градусов фаренгейта|градусы фаренгейта|градусах фаренгейта")
	return out
}()
var utilityDecimal = regexp.MustCompile(`^[+-]?[0-9]{1,9}(?:[.,][0-9]{1,6})?$`)

var utilityLocativeNumbers = map[string]string{"одном": "один", "одной": "одна", "двух": "два", "трёх": "три", "трех": "три", "четырёх": "четыре", "четырех": "четыре", "пяти": "пять", "шести": "шесть", "семи": "семь", "восьми": "восемь", "девяти": "девять", "десяти": "десять", "двадцати": "двадцать", "тридцати": "тридцать", "ста": "сто", "полутора": "полтора"}

func utilityNumber(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	neg := false
	if strings.HasPrefix(s, "минус ") {
		s = strings.TrimPrefix(s, "минус ")
		neg = true
	}
	if neg && (strings.HasPrefix(s, "-") || strings.HasPrefix(s, "+")) {
		return 0, false
	}
	fields := strings.Fields(s)
	for i, word := range fields {
		if base, ok := utilityLocativeNumbers[word]; ok {
			fields[i] = base
		}
	}
	s = strings.Join(fields, " ")
	var n float64
	if utilityDecimal.MatchString(s) {
		n, _ = strconv.ParseFloat(strings.ReplaceAll(s, ",", "."), 64)
	} else if i, ok := spokenInt(s); ok {
		n = float64(i)
	} else if s == "полтора" || s == "полторы" {
		n = 1.5
	} else {
		return 0, false
	}
	if neg {
		n = -n
	}
	return n, true
}
func utilityQuantity(s string) (float64, utilityUnit, bool) {
	for i := range s {
		if s[i] != ' ' {
			continue
		}
		unit, ok := utilityUnits[s[i+1:]]
		if !ok {
			continue
		}
		n, ok := utilityNumber(s[:i])
		if ok {
			return n, unit, true
		}
	}
	return 0, utilityUnit{}, false
}
func utilityConvert(v string) (localCommand, bool) {
	// Try every separator because compound units themselves contain " в ".
	for _, prefix := range []string{"переведи ", "пересчитай ", "сколько "} {
		rest, ok := strings.CutPrefix(v, prefix)
		if !ok {
			continue
		}
		for i := 0; i < len(rest); i++ {
			if !strings.HasPrefix(rest[i:], " в ") {
				continue
			}
			left, right := rest[:i], rest[i+len(" в "):]
			n, from, a := utilityQuantity(left)
			to, b := utilityUnits[right]
			if prefix == "сколько " {
				to, b = utilityUnits[left]
				n, from, a = utilityQuantity(right)
				if !a {
					if unit, ok := utilityUnits[right]; ok {
						n, from, a = 1, unit, true
					}
				}
			}
			if !a || !b {
				continue
			}
			if from.dimension != to.dimension {
				return localCommand{Intent: "unit_conversion", Text: "Это разные величины, напрямую их перевести нельзя."}, true
			}
			base := n*from.factor + from.offset
			if from.dimension == "temperature" && base < -273.15-1e-8 {
				return localCommand{Intent: "unit_conversion", Text: "Температура ниже абсолютного нуля."}, true
			}
			answer := (base - to.offset) / to.factor
			rounded := math.Round(answer*1e6) / 1e6
			if rounded == 0 {
				rounded = 0
			}
			display := strings.ReplaceAll(strconv.FormatFloat(rounded, 'f', -1, 64), ".", ",")
			return localCommand{Intent: "unit_conversion", Text: display + " " + to.name + ".", Action: map[string]any{"value": rounded, "unit": to.name}}, true
		}
	}
	return localCommand{}, false
}

var utilityDateOffset = regexp.MustCompile(`^(?:какое (?:будет|было) число|какой (?:будет|был) день недели|какая (?:будет|была) дата) (?:через (.+)|(.+) назад)$`)
var utilityNamedDate = regexp.MustCompile(`^(?:какое (?:было |будет )?число|какой (?:был |будет )?день недели|какая (?:была |будет )?дата) (вчера|позавчера|послезавтра)$`)

func (s *core) utilityVoiceCommand(v string, now time.Time, loc *time.Location, caches ...*weatherService) (localCommand, bool) {
	if utfLen := len(v); utfLen > 1200 {
		return localCommand{}, false
	}
	if loc == nil {
		loc = time.UTC
	}
	if out, ok := utilityConvert(v); ok {
		return out, true
	}
	d := now.In(loc)
	offset := 0
	date := false
	if m := utilityNamedDate.FindStringSubmatch(v); m != nil {
		offset = map[string]int{"вчера": -1, "позавчера": -2, "послезавтра": 2}[m[1]]
		date = true
	}
	if m := utilityDateOffset.FindStringSubmatch(v); m != nil {
		number := m[1]
		back := false
		if number == "" {
			number = m[2]
			back = true
		}
		fs := strings.Fields(number)
		if len(fs) < 2 {
			return localCommand{}, false
		}
		unit := fs[len(fs)-1]
		scale := map[string]int{"день": 1, "дня": 1, "дней": 1, "неделю": 7, "недели": 7, "недель": 7}[unit]
		n, ok := spokenInt(strings.Join(fs[:len(fs)-1], " "))
		if !ok || scale == 0 || n > 3660/scale {
			return localCommand{}, false
		}
		offset = n * scale
		if back {
			offset = -offset
		}
		date = true
	}
	if date {
		d = d.AddDate(0, 0, offset)
		return localCommand{Intent: "date", Text: fmt.Sprintf("%s, %d %s %d года.", week[d.Weekday()], d.Day(), months[d.Month()], d.Year())}, true
	}
	switch v {
	case "утренняя сводка", "дай утреннюю сводку", "покажи утреннюю сводку", "покажи сводку на день", "дай сводку на день", "сводка дня", "что у меня на сегодня":
	default:
		return localCommand{}, false
	}
	parts := []string{fmt.Sprintf("Сегодня %s, %d %s. Сейчас %s.", week[d.Weekday()], d.Day(), months[d.Month()], d.Format("15:04"))}
	if s.alarms != nil {
		alarms := s.alarms.voiceActive("alarm", "", false)
		times := []string{}
		for _, a := range alarms {
			t := a.DueAt.In(loc)
			if t.Before(d) || t.Year() != d.Year() || t.YearDay() != d.YearDay() {
				continue
			}
			times = append(times, t.Format("15:04"))
		}
		if len(times) > 0 {
			parts = append(parts, fmt.Sprintf("Будильников до конца дня: %d. Ближайший в %s.", len(times), times[0]))
		} else {
			parts = append(parts, "До конца дня будильников нет.")
		}
	}
	if s.noteStore != nil {
		rows, e := s.noteStore.apply(noteOp{op: "list", kind: "todo"}, false)
		if e == nil {
			open := 0
			for _, r := range rows {
				if !r.Checked {
					open++
				}
			}
			parts = append(parts, fmt.Sprintf("Незавершённых дел: %d.", open))
		} else {
			parts = append(parts, "Список дел сейчас недоступен.")
		}
	}
	// Never call the network: reuse only a fresh forecast already requested for the saved location.
	if len(caches) > 0 && caches[0] != nil {
		w := caches[0]
		w.mu.Lock()
		c := w.cached
		if c != nil && !c.FetchedAt.After(now) && now.Sub(c.FetchedAt) < weatherTTL && c.Current.Temp != nil && !math.IsNaN(*c.Current.Temp) && !math.IsInf(*c.Current.Temp, 0) {
			parts = append(parts, fmt.Sprintf("По последнему прогнозу сейчас %.0f °C.", *c.Current.Temp))
		}
		w.mu.Unlock()
	}
	return localCommand{Intent: "daily_briefing", Text: strings.Join(parts, " ")}, true
}
