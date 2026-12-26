package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

func voiceTimezone() string {
	b, e := readLocalState(filepath.Join(dataDir, "device.json"), 8192, 0)
	if e == nil {
		var d struct {
			Timezone string `json:"timezone"`
		}
		if json.Unmarshal(b, &d) == nil {
			if _, ok := alarmLocation(d.Timezone); ok {
				return d.Timezone
			}
		}
	}
	return "Europe/Moscow"
}

func voiceLocation() (*time.Location, string) {
	tz := voiceTimezone()
	if loc, ok := alarmLocation(tz); ok {
		return loc, tz
	}
	loc, _ := alarmLocation("Europe/Moscow")
	return loc, "Europe/Moscow"
}

func russianWeekday(d time.Weekday) string {
	return [...]string{"воскресенье", "понедельник", "вторник", "среда", "четверг", "пятница", "суббота"}[d]
}

func voiceTimeNote() string {
	loc, tz := voiceLocation()
	n := time.Now().In(loc)
	return fmt.Sprintf("Сейчас %s, %s. Часовой пояс: %s. Используй это время для будильников, таймеров и напоминаний.", n.Format("02.01.2006 15:04"), russianWeekday(n.Weekday()), tz)
}

func voiceArgString(args map[string]any, key string) string {
	v, _ := args[key].(string)
	return strings.TrimSpace(v)
}

func parseVoiceClock(s string) (int, int, bool) {
	s = strings.ReplaceAll(strings.TrimSpace(s), ".", ":")
	parts := strings.Split(s, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, 0, false
	}
	h, e1 := strconv.Atoi(parts[0])
	m, e2 := strconv.Atoi(parts[1])
	if e1 != nil || e2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, 0, false
	}
	return h, m, true
}

func voiceDue(dateArg, timeArg string, loc *time.Location, repeat string) (time.Time, bool) {
	h, m, ok := parseVoiceClock(timeArg)
	if !ok {
		return time.Time{}, false
	}
	now := time.Now().In(loc)
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	d := strings.ToLower(strings.TrimSpace(dateArg))
	switch d {
	case "", "сегодня", "today":
	case "завтра", "tomorrow":
		day = day.AddDate(0, 0, 1)
	case "послезавтра":
		day = day.AddDate(0, 0, 2)
	default:
		parsed := false
		for _, layout := range []string{"2006-01-02", "02.01.2006", "2006/01/02"} {
			if t, e := time.ParseInLocation(layout, d, loc); e == nil {
				day, parsed = t, true
				break
			}
		}
		if !parsed {
			return time.Time{}, false
		}
	}
	cand := time.Date(day.Year(), day.Month(), day.Day(), h, m, 0, 0, loc)
	if d == "" || d == "сегодня" || d == "today" {
		if !cand.After(now.Add(20 * time.Second)) {
			cand = cand.AddDate(0, 0, 1)
		}
	}
	if !cand.After(now) {
		return time.Time{}, false
	}
	if repeat != "" {
		mask, ok := alarmWeekMask(repeat)
		if !ok {
			return time.Time{}, false
		}
		for i := 0; i < 8 && mask != 0 && mask&(1<<uint(cand.Weekday())) == 0; i++ {
			cand = cand.AddDate(0, 0, 1)
		}
		if mask != 0 && mask&(1<<uint(cand.Weekday())) == 0 {
			return time.Time{}, false
		}
	}
	return cand, true
}

func voiceDuration(args map[string]any) (int, bool) {
	if v, ok := numberArg(args["duration_seconds"]); ok && v >= 1 && v <= float64(timerLimitSeconds) && v == float64(int(v)) {
		return int(v), true
	}
	var total float64
	if v, ok := numberArg(args["minutes"]); ok && v >= 0 {
		total += v * 60
	}
	if v, ok := numberArg(args["seconds"]); ok && v >= 0 {
		total += v
	}
	if total < 1 || total > float64(timerLimitSeconds) || total != float64(int(total)) {
		return 0, false
	}
	return int(total), true
}

var musicNow struct {
	sync.Mutex
	track queueTrack
	title string
}

func currentMusic() (queueTrack, string) {
	musicNow.Lock()
	defer musicNow.Unlock()
	return musicNow.track, musicNow.title
}

func setCurrentMusic(t queueTrack, title string) {
	musicNow.Lock()
	musicNow.track = t
	musicNow.title = title
	musicNow.Unlock()
}

func musicScore(query, text string) int {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return 0
	}
	t := strings.ToLower(text)
	switch {
	case t == q:
		return 100
	case strings.HasPrefix(t, q):
		return 80
	case strings.Contains(t, q):
		return 60
	}
	words := strings.Fields(q)
	if len(words) == 0 {
		return 0
	}
	for _, w := range words {
		if !strings.Contains(t, w) {
			return 0
		}
	}
	return 40
}

func listMediaItems(l *mediaLibrary) ([]mediaItem, error) {
	items := []mediaItem{}
	d, e := mediaDir(l.dir, false)
	if errors.Is(e, os.ErrNotExist) {
		return items, nil
	}
	if e != nil {
		return nil, e
	}
	defer d.Close()
	names, e := d.Readdirnames(-1)
	if e != nil {
		return nil, e
	}
	for _, n := range names {
		if !mediaIDOK(n) {
			continue
		}
		f, e := mediaOpen(d, n, os.O_RDONLY)
		if e != nil {
			continue
		}
		v, _, e := mediaInspect(f, n, l.maxBytes)
		f.Close()
		if e == nil {
			items = append(items, v)
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Title < items[j].Title })
	return items, nil
}

func readRadio(radioPath string) []radioEntry {
	st := &radioStore{path: radioPath}
	st.mu.Lock()
	entries, e := st.read()
	st.mu.Unlock()
	if e != nil {
		return nil
	}
	out := make([]radioEntry, 0, len(entries))
	for _, r := range entries {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Label < out[j].Label })
	return out
}

// findMusic searches the local media library first, then the allowed radio list.
func findMusic(query, mediaDir, radioPath string) (kind, id, title string) {
	q := strings.ToLower(strings.TrimSpace(query))
	generic := q == "" || q == "музыка" || q == "музыку" || q == "песня" || q == "песню" || q == "что-нибудь" || q == "что нибудь"
	bestScore := 0
	choose := func(k, cid, ctitle string, score int) {
		if score > bestScore {
			bestScore, kind, id, title = score, k, cid, ctitle
		}
	}
	if items, e := listMediaItems(newMediaLibrary(mediaDir)); e == nil {
		for _, it := range items {
			sc := musicScore(q, it.Title)
			if generic && sc == 0 {
				sc = 10
			}
			choose("media", it.ID, it.Title, sc)
		}
	}
	for _, r := range readRadio(radioPath) {
		sc := musicScore(q, r.Label)
		if generic && sc == 0 {
			sc = 9
		}
		choose("radio", r.ID, r.Label, sc)
	}
	return
}

func numberArg(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case string:
		f, e := strconv.ParseFloat(strings.TrimSpace(n), 64)
		return f, e == nil
	default:
		return 0, false
	}
}

func volumeArg(args map[string]any) (int, bool) {
	for _, key := range []string{"value", "percent", "level", "volume"} {
		if v, ok := numberArg(args[key]); ok && v >= 0 && v <= 100 && v == float64(int(v)) {
			return int(v), true
		}
	}
	return 0, false
}

func volumeTargetArg(args map[string]any, def string) (string, bool) {
	target, _ := args["target"].(string)
	target = strings.ToLower(strings.TrimSpace(target))
	if target == "" {
		if def == "" {
			def = "speech"
		}
		return def, true
	}
	if target == "music" || target == "alarm" || target == "speech" || target == "timer" {
		return target, true
	}
	return "", false
}

func queueVoiceJob(ctx context.Context, s *core, h http.Handler, job map[string]any) bool {
	b, _ := json.Marshal(job)
	return turnLocal(ctx, s, h, "POST", "/v1/device/jobs", b, nil) == 201
}

func playMusicTrack(ctx context.Context, s *core, h http.Handler, kind, id string) bool {
	job := map[string]any{"operation": "radio_play", "radio_id": id}
	if kind == "media" {
		job = map[string]any{"operation": "media_play", "media_id": id}
	} else if kind == "soundcloud" {
		job = map[string]any{"operation": "soundcloud_play", "soundcloud_id": id}
	} else if kind == "youtube" {
		job = map[string]any{"operation": "youtube_play", "youtube_id": id}
	}
	return queueVoiceJob(ctx, s, h, job)
}

func soundCloudByVoice(ctx context.Context, s *core, query string) (kind, id, title string) {
	if s == nil || s.soundcloud == nil {
		return "", "", ""
	}
	q := strings.TrimSpace(query)
	if q == "" {
		return "", "", ""
	}
	switch strings.ToLower(q) {
	case "музыка", "музыку", "песня", "песню", "что-нибудь", "что нибудь":
		return "", "", ""
	}
	secret, e := readSoundCloudSecret(s.soundcloud.keyPath)
	if e != nil || secret.ClientID == "" && secret.AccessToken == "" {
		return "", "", ""
	}
	res, status, code := s.soundcloud.search(ctx, secret, q)
	if code != "" || status != 200 || len(res.Items) == 0 {
		return "", "", ""
	}
	item := res.Items[0]
	title = item.Title
	if item.Artist != "" {
		title += " — " + item.Artist
	}
	return "soundcloud", item.ID, title
}

func stepMusic(ctx context.Context, s *core, h http.Handler, delta int) (kind, id, title string, err error) {
	cur, _ := currentMusic()
	if cur.Kind == "" || cur.ID == "" {
		op := "next"
		if delta < 0 {
			op = "previous"
		}
		body, _ := json.Marshal(map[string]any{"operation": op, "execute": true})
		var out struct {
			Track *queueTrack "json:\"track\""
		}
		if turnLocal(ctx, s, h, "POST", "/v1/media/queue/action", body, &out) == 200 && out.Track != nil && out.Track.valid() {
			setCurrentMusic(*out.Track, "")
			return out.Track.Kind, out.Track.ID, "", nil
		}
		return "", "", "", errors.New("nothing_playing")
	}
	md := filepath.Join(dataDir, "media")
	rp := filepath.Join(dataDir, "radio.json")
	if cur.Kind == "soundcloud" {
		return "", "", "", errors.New("soundcloud_queue_unavailable")
	}
	if cur.Kind == "youtube" {
		return "", "", "", errors.New("youtube_queue_unavailable")
	}
	if cur.Kind == "media" {
		items, e := listMediaItems(newMediaLibrary(md))
		if e != nil || len(items) == 0 {
			return "", "", "", errors.New("media_unavailable")
		}
		idx := -1
		for i, it := range items {
			if it.ID == cur.ID {
				idx = i
				break
			}
		}
		if idx < 0 {
			idx = 0
		} else {
			idx = (idx + delta + len(items)) % len(items)
		}
		it := items[idx]
		if !playMusicTrack(ctx, s, h, "media", it.ID) {
			return "", "", "", errors.New("station_unavailable")
		}
		setCurrentMusic(queueTrack{Kind: "media", ID: it.ID}, it.Title)
		return "media", it.ID, it.Title, nil
	}
	radios := readRadio(rp)
	if len(radios) == 0 {
		return "", "", "", errors.New("radio_unavailable")
	}
	idx := -1
	for i, r := range radios {
		if r.ID == cur.ID {
			idx = i
			break
		}
	}
	if idx < 0 {
		idx = 0
	} else {
		idx = (idx + delta + len(radios)) % len(radios)
	}
	r := radios[idx]
	if !playMusicTrack(ctx, s, h, "radio", r.ID) {
		return "", "", "", errors.New("station_unavailable")
	}
	setCurrentMusic(queueTrack{Kind: "radio", ID: r.ID}, r.Label)
	return "radio", r.ID, r.Label, nil
}

func musicTrackTitle(t queueTrack) string {
	switch t.Kind {
	case "media":
		if items, e := listMediaItems(newMediaLibrary(filepath.Join(dataDir, "media"))); e == nil {
			for _, it := range items {
				if it.ID == t.ID {
					return it.Title
				}
			}
		}
	case "radio":
		for _, r := range readRadio(filepath.Join(dataDir, "radio.json")) {
			if r.ID == t.ID {
				return r.Label
			}
		}
	}
	return ""
}

func likeCurrent(s *core) (string, error) {
	st := &queueStorage{path: filepath.Join(dataDir, "playlists.json")}
	st.mu.Lock()
	defer st.mu.Unlock()
	f, e := st.load()
	if e != nil {
		return "", errors.New("playlist_unavailable")
	}
	cur, title := currentMusic()
	if !cur.valid() {
		if f.Cursor.Playlist == "" {
			return "", errors.New("nothing_playing")
		}
		pl, ok := f.Lists[f.Cursor.Playlist]
		if !ok || len(pl.Tracks) == 0 {
			return "", errors.New("nothing_playing")
		}
		order := queueOrder(f)
		if f.Cursor.Index < 0 || f.Cursor.Index >= len(order) {
			return "", errors.New("nothing_playing")
		}
		cur = pl.Tracks[order[f.Cursor.Index]]
		if !cur.valid() {
			return "", errors.New("nothing_playing")
		}
	}
	p, ok := f.Lists["favorites"]
	if !ok {
		p = namedPlaylist{Name: "Избранное", Tracks: []queueTrack{}}
	}
	for _, t := range p.Tracks {
		if t == cur {
			return title, nil
		}
	}
	if len(p.Tracks) >= 64 {
		return "", errors.New("favorites_full")
	}
	p.Tracks = append(p.Tracks, cur)
	f.Lists["favorites"] = p
	if st.save(f) != nil {
		return "", errors.New("playlist_unavailable")
	}
	return title, nil
}

func voiceWeatherReport(w weatherResult, when string) string {
	when = strings.ToLower(strings.TrimSpace(when))
	if when == "" {
		when = "now"
	}
	loc := strings.TrimSpace(w.Location.Name)
	if loc == "" {
		loc = "вашем городе"
	}
	parts := []string{}
	if w.Freshness == "stale" {
		parts = append(parts, "Данные о погоде устарели.")
	}
	if w.Current.Temp != nil {
		s := fmt.Sprintf("Сейчас в %s %s", loc, weatherDegrees(*w.Current.Temp))
		if w.Current.Code != nil {
			if c := weatherConditions[*w.Current.Code]; c != "" {
				s += ", " + c
			}
		}
		if when != "now" {
			if w.Current.Feels != nil {
				s += ", ощущается как " + weatherDegrees(*w.Current.Feels)
			}
			if w.Current.Wind != nil {
				s += fmt.Sprintf(", ветер %.0f км/ч", math.Round(*w.Current.Wind))
			}
			if w.Current.Humidity != nil {
				s += fmt.Sprintf(", влажность %.0f%%", *w.Current.Humidity)
			}
		}
		parts = append(parts, s+".")
	}
	if len(w.Daily) > 0 && when != "now" {
		days := make([]string, 0, 7)
		for i, d := range w.Daily {
			if i >= 7 || (when == "today" && i > 0) || (when == "tomorrow" && i != 1) {
				continue
			}
			label := d.Date
			if t, e := time.Parse("2006-01-02", d.Date); e == nil {
				label = t.Format("02.01")
			}
			cond := ""
			if d.Code != nil {
				cond = weatherConditions[*d.Code]
			}
			switch {
			case d.Min != nil && d.Max != nil:
				days = append(days, fmt.Sprintf("%s: %s, %d…%d°", label, cond, int(math.Round(*d.Min)), int(math.Round(*d.Max))))
			case d.Max != nil:
				days = append(days, fmt.Sprintf("%s: %s, до %d°", label, cond, int(math.Round(*d.Max))))
			default:
				days = append(days, fmt.Sprintf("%s: %s", label, cond))
			}
		}
		parts = append(parts, "Прогноз на неделю: "+strings.Join(days, "; ")+".")
	}
	return strings.TrimSpace(strings.Join(parts, " "))
}

func (s *core) voiceTool(ctx context.Context, h http.Handler, name string, args map[string]any) (map[string]any, error) {
	if h == nil {
		return map[string]any{"ok": false, "error": "tools_unavailable"}, nil
	}
	switch name {
	case "alarm_control":
		action, _ := args["action"].(string)
		action = strings.ToLower(strings.TrimSpace(action))
		op := ""
		switch action {
		case "pause", "snooze", "отложить":
			op = "alarm_snooze"
		case "stop", "стоп":
			op = "alarm_stop"
		case "resume", "продолжи":
			op = "alarm_resume"
		default:
			return map[string]any{"ok": false, "error": "invalid_alarm_action"}, nil
		}
		if !queueVoiceJob(ctx, s, h, map[string]any{"operation": op}) {
			return map[string]any{"ok": false, "error": "station_unavailable"}, nil
		}
		return map[string]any{"ok": true, "action": action, "status": "queued"}, nil
	case "set_alarm_tone":
		tone, _ := args["tone"].(string)
		tone = strings.ToLower(strings.TrimSpace(tone))
		if tone != "soft" && tone != "gentle" && tone != "classic" && tone != "bright" {
			return map[string]any{"ok": false, "error": "invalid_alarm_tone"}, nil
		}
		if e := s.persistAlarmTone(tone); e != nil {
			return map[string]any{"ok": false, "error": "alarm_tone_unavailable"}, nil
		}
		if !queueVoiceJob(ctx, s, h, map[string]any{"operation": "alarm_tone_set", "tone": tone}) {
			return map[string]any{"ok": false, "error": "station_unavailable"}, nil
		}
		return map[string]any{"ok": true, "action": "set_alarm_tone", "tone": tone, "status": "queued"}, nil
	case "set_volume":
		v, ok := volumeArg(args)
		if !ok {
			return map[string]any{"ok": false, "error": "invalid_volume"}, nil
		}
		target, ok := volumeTargetArg(args, "speech")
		if !ok {
			return map[string]any{"ok": false, "error": "invalid_volume_target"}, nil
		}
		if !queueVoiceJob(ctx, s, h, map[string]any{"operation": "volume_set", "value": v, "volume_target": target}) {
			return map[string]any{"ok": false, "error": "station_unavailable"}, nil
		}
		return map[string]any{"ok": true, "action": "set_volume", "value": v, "target": target, "status": "queued"}, nil
	case "play_music":
		q, _ := args["query"].(string)
		kind, id, title := findMusic(q, filepath.Join(dataDir, "media"), filepath.Join(dataDir, "radio.json"))
		if kind == "" {
			kind, id, title = soundCloudByVoice(ctx, s, q)
		}
		if kind == "" {
			kind, id, title = s.youtubeByVoice(ctx, q)
		}
		if kind == "" {
			return map[string]any{"ok": false, "error": "not_found", "message": "Ничего не найдено в локальной медиатеке, списке радио, SoundCloud и YouTube Music."}, nil
		}
		if !playMusicTrack(ctx, s, h, kind, id) {
			return map[string]any{"ok": false, "error": "station_unavailable", "message": "Станция не приняла команду воспроизведения."}, nil
		}
		setCurrentMusic(queueTrack{Kind: kind, ID: id}, title)
		return map[string]any{"ok": true, "kind": kind, "title": title, "status": "queued"}, nil
	case "music_control":
		actionRaw, _ := args["action"].(string)
		action := strings.ToLower(strings.TrimSpace(actionRaw))
		ops := map[string]string{
			"pause": "playback_pause", "resume": "playback_resume", "stop": "playback_stop", "status": "playback_status",
		}
		switch action {
		case "now_playing":
			cur, title := currentMusic()
			if !cur.valid() {
				st := &queueStorage{path: filepath.Join(dataDir, "playlists.json")}
				st.mu.Lock()
				f, e := st.load()
				st.mu.Unlock()
				if e == nil && f.Cursor.Playlist != "" {
					if pl, ok := f.Lists[f.Cursor.Playlist]; ok && len(pl.Tracks) > 0 {
						order := queueOrder(f)
						if f.Cursor.Index >= 0 && f.Cursor.Index < len(order) {
							cur = pl.Tracks[order[f.Cursor.Index]]
						}
					}
				}
			}
			if !cur.valid() {
				return map[string]any{"ok": false, "error": "nothing_playing"}, nil
			}
			if title == "" {
				title = musicTrackTitle(cur)
			}
			return map[string]any{"ok": true, "action": action, "kind": cur.Kind, "id": cur.ID, "title": title}, nil
		case "repeat", "shuffle":
			mode := strings.ToLower(strings.TrimSpace(voiceArgString(args, "mode")))
			if mode == "" {
				mode = strings.ToLower(strings.TrimSpace(voiceArgString(args, "value")))
			}
			on := mode == "on" || mode == "all" || mode == "вкл" || mode == "включи"
			off := mode == "off" || mode == "выкл" || mode == "выключи"
			if !on && !off {
				return map[string]any{"ok": false, "error": "invalid_mode"}, nil
			}
			payload := map[string]any{"operation": "mode", "execute": true}
			if action == "repeat" {
				if on {
					payload["repeat"] = "all"
				} else {
					payload["repeat"] = "off"
				}
			} else {
				payload["shuffle"] = on
			}
			b, _ := json.Marshal(payload)
			var out struct {
				Cursor queueCursor `json:"cursor"`
			}
			if turnLocal(ctx, s, h, "POST", "/v1/media/queue/action", b, &out) != 200 {
				return map[string]any{"ok": false, "error": "queue_unavailable"}, nil
			}
			return map[string]any{"ok": true, "action": action, "shuffle": out.Cursor.Shuffle, "repeat": out.Cursor.Repeat}, nil
		case "volume":
			v, valid := volumeArg(args)
			if !valid {
				return map[string]any{"ok": false, "error": "invalid_volume"}, nil
			}
			target, ok := volumeTargetArg(args, "music")
			if !ok {
				return map[string]any{"ok": false, "error": "invalid_volume_target"}, nil
			}
			if !queueVoiceJob(ctx, s, h, map[string]any{"operation": "volume_set", "value": v, "volume_target": target}) {
				return map[string]any{"ok": false, "error": "station_unavailable"}, nil
			}
			return map[string]any{"ok": true, "action": action, "target": target, "status": "queued"}, nil
		case "volume_up", "volume_down":
			op := "volume_up"
			if action == "volume_down" {
				op = "volume_down"
			}
			target, ok := volumeTargetArg(args, "speech")
			if !ok {
				return map[string]any{"ok": false, "error": "invalid_volume_target"}, nil
			}
			if !queueVoiceJob(ctx, s, h, map[string]any{"operation": op, "value": 10, "volume_target": target}) {
				return map[string]any{"ok": false, "error": "station_unavailable"}, nil
			}
			return map[string]any{"ok": true, "action": action, "target": target, "status": "queued"}, nil
		case "next", "previous":
			delta := 1
			if action == "previous" {
				delta = -1
			}
			kind, id, title, e := stepMusic(ctx, s, h, delta)
			if e != nil {
				return map[string]any{"ok": false, "error": e.Error()}, nil
			}
			return map[string]any{"ok": true, "action": action, "kind": kind, "id": id, "title": title, "status": "queued"}, nil
		case "like":
			title, e := likeCurrent(s)
			if e != nil {
				return map[string]any{"ok": false, "error": e.Error()}, nil
			}
			return map[string]any{"ok": true, "action": "like", "title": title, "playlist": "Избранное"}, nil
		}
		op, ok := ops[action]
		if !ok {
			return map[string]any{"ok": false, "error": "invalid_action"}, nil
		}
		if !queueVoiceJob(ctx, s, h, map[string]any{"operation": op}) {
			return map[string]any{"ok": false, "error": "station_unavailable"}, nil
		}
		return map[string]any{"ok": true, "action": action, "status": "queued"}, nil
	case "home_control":
		name, _ := args["name"].(string)
		action, _ := args["action"].(string)
		name = strings.TrimSpace(name)
		action = strings.ToLower(strings.TrimSpace(action))
		if name == "" || action == "" {
			return map[string]any{"ok": false, "error": "invalid_home_command"}, nil
		}
		req, _ := json.Marshal(map[string]string{"name": name, "action": action})
		var resolved struct {
			Entity  string "json:\"entity_id\""
			Action  string "json:\"action\""
			Preview bool   "json:\"preview\""
		}
		if code := turnLocal(ctx, s, h, "POST", "/v1/ha/resolve", req, &resolved); code != 200 {
			msg := "Home Assistant не настроен или устройство не найдено."
			switch code {
			case 403:
				msg = "Это действие не разрешено для устройства."
			case 404:
				msg = "Устройство с таким названием не найдено в списке умного дома."
			case 409:
				msg = "Название устройства неоднозначно или Home Assistant не настроен."
			}
			return map[string]any{"ok": false, "error": "home_unavailable", "message": msg}, nil
		}
		actBody, _ := json.Marshal(map[string]string{"entity_id": resolved.Entity, "action": action})
		var ack struct {
			Entity   string "json:\"entity_id\""
			Action   string "json:\"action\""
			Accepted bool   "json:\"accepted\""
		}
		if code := turnLocal(ctx, s, h, "POST", "/v1/ha/action", actBody, &ack); code != 200 || !ack.Accepted || ack.Entity != resolved.Entity {
			return map[string]any{"ok": false, "error": "home_failed", "message": "Home Assistant не подтвердил команду."}, nil
		}
		return map[string]any{"ok": true, "entity_id": ack.Entity, "action": action}, nil
	case "get_weather", "get_weather_week":
		whenArg := "now"
		if name == "get_weather_week" {
			whenArg = "week"
		} else if w0 := voiceArgString(args, "when"); w0 != "" {
			whenArg = w0
		}
		logDebugf("weather tool: %s", name)
		var w weatherResult
		code := turnLocal(ctx, s, h, "GET", "/v1/weather", nil, &w)
		switch code {
		case 200:
			return map[string]any{"ok": true, "location": w.Location.Name, "source": w.Source, "text": voiceWeatherReport(w, whenArg)}, nil
		case 409:
			return map[string]any{"ok": false, "error": "location_required", "message": "Город для прогноза не настроен."}, nil
		default:
			return map[string]any{"ok": false, "error": "weather_unavailable", "message": "Локальный сервис погоды временно недоступен."}, nil
		}
	case "set_alarm":
		timeArg := voiceArgString(args, "time")
		if timeArg == "" {
			return map[string]any{"ok": false, "error": "invalid_time", "message": "Укажи время будильника, например 07:30."}, nil
		}
		repeat := strings.ToLower(voiceArgString(args, "repeat"))
		if repeat == "once" {
			repeat = ""
		}
		if repeat != "" && repeat != "daily" && repeat != "weekdays" && repeat != "weekends" {
			return map[string]any{"ok": false, "error": "invalid_repeat"}, nil
		}
		loc, tz := voiceLocation()
		due, ok := voiceDue(voiceArgString(args, "date"), timeArg, loc, repeat)
		if !ok {
			return map[string]any{"ok": false, "error": "invalid_time", "message": "Не удалось разобрать дату или время будильника."}, nil
		}
		label := voiceArgString(args, "label")
		if label == "" {
			label = "Будильник"
		}
		body := map[string]any{"label": label, "due_at": due.UTC().Format(time.RFC3339Nano)}
		if repeat != "" {
			body["repeat"] = repeat
			body["timezone"] = tz
		}
		b, _ := json.Marshal(body)
		var created struct {
			ID    string    `json:"id"`
			DueAt time.Time `json:"due_at"`
		}
		if code := turnLocal(ctx, s, h, "POST", "/v1/alarms", b, &created); code != 201 {
			return map[string]any{"ok": false, "error": "alarm_create_failed", "message": "Не удалось создать будильник."}, nil
		}
		return map[string]any{"ok": true, "action": "set_alarm", "id": created.ID, "label": label, "due_at": due.Format(time.RFC3339), "repeat": repeat, "timezone": tz}, nil
	case "set_timer":
		dur, ok := voiceDuration(args)
		if !ok {
			return map[string]any{"ok": false, "error": "invalid_duration", "message": "Укажи длительность таймера в секундах, минутах или секундах."}, nil
		}
		label := voiceArgString(args, "label")
		if label == "" {
			label = "Таймер"
		}
		b, _ := json.Marshal(map[string]any{"label": label, "duration_seconds": dur})
		var created struct {
			ID    string    `json:"id"`
			DueAt time.Time `json:"due_at"`
		}
		if code := turnLocal(ctx, s, h, "POST", "/v1/timers", b, &created); code != 201 {
			return map[string]any{"ok": false, "error": "timer_create_failed", "message": "Не удалось запустить таймер."}, nil
		}
		return map[string]any{"ok": true, "action": "set_timer", "id": created.ID, "label": label, "duration_seconds": dur, "due_at": created.DueAt.Format(time.RFC3339)}, nil
	case "set_reminder":
		text := voiceArgString(args, "text")
		if text == "" {
			return map[string]any{"ok": false, "error": "invalid_text", "message": "Скажи, о чём напомнить."}, nil
		}
		repeat := strings.ToLower(voiceArgString(args, "repeat"))
		if repeat == "" {
			repeat = "once"
		}
		if repeat != "once" && repeat != "daily" {
			return map[string]any{"ok": false, "error": "invalid_repeat"}, nil
		}
		loc, tz := voiceLocation()
		due, ok := voiceDue(voiceArgString(args, "date"), voiceArgString(args, "time"), loc, "")
		if !ok {
			return map[string]any{"ok": false, "error": "invalid_time", "message": "Не удалось разобрать время напоминания."}, nil
		}
		b, _ := json.Marshal(map[string]any{"text": text, "due_at": due.UTC().Format(time.RFC3339Nano), "repeat": repeat, "timezone": tz})
		var created struct {
			ID string `json:"id"`
		}
		if code := turnLocal(ctx, s, h, "POST", "/v1/reminders", b, &created); code != 201 {
			return map[string]any{"ok": false, "error": "reminder_create_failed", "message": "Не удалось создать напоминание."}, nil
		}
		return map[string]any{"ok": true, "action": "set_reminder", "id": created.ID, "text": text, "due_at": due.Format(time.RFC3339), "repeat": repeat}, nil
	case "notes_control":
		action := strings.ToLower(voiceArgString(args, "action"))
		kind := strings.ToLower(voiceArgString(args, "kind"))
		if kind == "" {
			kind = "note"
		}
		if !noteKind(kind) {
			return map[string]any{"ok": false, "error": "invalid_kind"}, nil
		}
		var list struct {
			Items []noteItem `json:"items"`
		}
		switch action {
		case "add":
			text := voiceArgString(args, "text")
			if !noteText(text) {
				return map[string]any{"ok": false, "error": "invalid_text", "message": "Текст заметки пустой или слишком длинный."}, nil
			}
			b, _ := json.Marshal(map[string]string{"kind": kind, "text": text})
			if code := turnLocal(ctx, s, h, "POST", "/v1/notes", b, &list); code != 201 {
				return map[string]any{"ok": false, "error": "note_add_failed", "message": "Не удалось сохранить заметку."}, nil
			}
			return map[string]any{"ok": true, "action": "add", "kind": kind, "text": text}, nil
		case "list":
			if code := turnLocal(ctx, s, h, "GET", "/v1/notes?kind="+kind, nil, &list); code != 200 {
				return map[string]any{"ok": false, "error": "notes_unavailable"}, nil
			}
			texts := make([]string, 0, len(list.Items))
			for i, it := range list.Items {
				if i >= 30 {
					break
				}
				if !it.Checked {
					texts = append(texts, it.Text)
				}
			}
			return map[string]any{"ok": true, "action": "list", "kind": kind, "items": texts}, nil
		case "check", "delete":
			needle := strings.ToLower(strings.TrimSpace(voiceArgString(args, "text")))
			if needle == "" {
				return map[string]any{"ok": false, "error": "invalid_text"}, nil
			}
			if code := turnLocal(ctx, s, h, "GET", "/v1/notes?kind="+kind, nil, &list); code != 200 {
				return map[string]any{"ok": false, "error": "notes_unavailable"}, nil
			}
			id, exact := "", 0
			for _, it := range list.Items {
				t := strings.ToLower(strings.TrimSpace(it.Text))
				if t == needle {
					id, exact = it.ID, exact+1
				}
			}
			if exact == 0 {
				for _, it := range list.Items {
					if strings.Contains(strings.ToLower(it.Text), needle) {
						id, exact = it.ID, exact+1
					}
				}
			}
			if exact != 1 {
				return map[string]any{"ok": false, "error": "note_not_found", "message": "Не нашёл однозначную запись."}, nil
			}
			if action == "check" {
				body, _ := json.Marshal(map[string]bool{"checked": true})
				if code := turnLocal(ctx, s, h, "PATCH", "/v1/notes/"+id, body, &list); code != 200 {
					return map[string]any{"ok": false, "error": "note_update_failed"}, nil
				}
			} else if code := turnLocal(ctx, s, h, "DELETE", "/v1/notes/"+id, nil, &list); code != 200 {
				return map[string]any{"ok": false, "error": "note_delete_failed"}, nil
			}
			return map[string]any{"ok": true, "action": action, "kind": kind}, nil
		default:
			return map[string]any{"ok": false, "error": "invalid_action"}, nil
		}
	case "stopwatch_control":
		action := strings.ToLower(voiceArgString(args, "action"))
		if action != "start" && action != "pause" && action != "reset" && action != "status" {
			return map[string]any{"ok": false, "error": "invalid_action"}, nil
		}
		var snap stopwatchSnapshot
		if action == "status" {
			if code := turnLocal(ctx, s, h, "GET", "/v1/stopwatch", nil, &snap); code != 200 {
				return map[string]any{"ok": false, "error": "stopwatch_unavailable"}, nil
			}
		} else {
			b, _ := json.Marshal(map[string]string{"action": action})
			if code := turnLocal(ctx, s, h, "POST", "/v1/stopwatch", b, &snap); code != 200 {
				return map[string]any{"ok": false, "error": "stopwatch_unavailable"}, nil
			}
		}
		return map[string]any{"ok": true, "action": action, "elapsed_ms": snap.Elapsed, "running": snap.Running}, nil
	default:
		return map[string]any{"ok": false, "error": "unknown_tool"}, nil
	}
}

// Standalone WAV uploads (including the UI's diagnostic form) are previews
// by default, just like /turn. Do not silently drop malformed query values.
func voiceWAVExecute(w http.ResponseWriter, r *http.Request) (bool, bool) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	vals, present := q["execute"]
	if err != nil || present && (len(vals) != 1 || (vals[0] != "true" && vals[0] != "false")) {
		fail(w, 400, "invalid_voice_options", "Expected a single execute=true or execute=false")
		return false, false
	}
	return q.Get("execute") == "true", true
}

func (s *core) exchangeVoiceEngine(ctx context.Context, wav []byte, h http.Handler, engine string, execute bool) ([]byte, error) {
	var tool voiceToolFunc
	if execute {
		tool = func(tc context.Context, name string, args map[string]any) (map[string]any, error) {
			res, err := s.voiceTool(tc, h, name, args)
			// A provider may send arbitrary text in an unknown function name.
			if res["error"] == "unknown_tool" || res["error"] == "tools_unavailable" {
				name = "unknown"
			}
			if err != nil {
				logWarnf("voice tool %s: error", name)
			} else if ok, _ := res["ok"].(bool); ok {
				logInfof("voice tool %s: ok", name)
			} else {
				logInfof("voice tool %s: failed", name)
			}
			return res, err
		}
	}
	if engine != "" {
		if er, ok := s.voice.(interface {
			ExchangeWithEngine(context.Context, []byte, voiceToolFunc, string) ([]byte, error)
		}); ok {
			return er.ExchangeWithEngine(ctx, wav, tool, engine)
		}
		// Explicit wake engine must never be served by a different assistant.
		if strings.EqualFold(engine, "gemini") {
			return nil, errGeminiNotConfigured
		}
		return nil, errVoiceBridgeUnavailable
	}
	if tv, ok := s.voice.(interface {
		ExchangeWithTools(context.Context, []byte, voiceToolFunc) ([]byte, error)
	}); ok {
		return tv.ExchangeWithTools(ctx, wav, tool)
	}
	return s.voice.Exchange(ctx, wav)
}
