package main

import (
	"context"
	"encoding/json"
	"errors"
	"hash/fnv"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
)

type queueTrack struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

func (t queueTrack) valid() bool {
	return t.Kind == "media" && mediaIDOK(t.ID) || t.Kind == "radio" && radioID.MatchString(t.ID) || t.Kind == "soundcloud" && soundCloudIDOK(t.ID) || t.Kind == "youtube" && youtubeIDOK(t.ID)
}

type namedPlaylist struct {
	Name   string       `json:"name"`
	Tracks []queueTrack `json:"tracks"`
}

func (p namedPlaylist) valid() bool {
	if !mediaTitleOK(p.Name) || strings.TrimSpace(p.Name) != p.Name || len(p.Tracks) < 1 || len(p.Tracks) > 64 {
		return false
	}
	for _, t := range p.Tracks {
		if !t.valid() {
			return false
		}
	}
	return true
}

type queueCursor struct {
	Playlist string `json:"playlist"`
	Index    int    `json:"index"`
	Shuffle  bool   `json:"shuffle"`
	Repeat   string `json:"repeat"`
	Seed     uint64 `json:"seed"`
}
type queueFile struct {
	Lists  map[string]namedPlaylist `json:"playlists"`
	Cursor queueCursor              `json:"cursor"`
}
type queueStorage struct {
	path string
	mu   sync.Mutex
}

func (f queueFile) valid() bool {
	if f.Lists == nil || len(f.Lists) > 24 || f.Cursor.Repeat != "off" && f.Cursor.Repeat != "all" {
		return false
	}
	for id, p := range f.Lists {
		if !radioID.MatchString(id) || !p.valid() {
			return false
		}
	}
	if f.Cursor.Playlist == "" {
		return f.Cursor.Index == 0
	}
	return f.Cursor.Index >= 0 && f.Cursor.Index < len(f.Lists[f.Cursor.Playlist].Tracks)
}
func (st *queueStorage) load() (queueFile, error) {
	f := queueFile{Lists: map[string]namedPlaylist{}, Cursor: queueCursor{Repeat: "off"}}
	file, e := os.OpenFile(st.path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(e, os.ErrNotExist) {
		return f, nil
	}
	if e != nil {
		return f, e
	}
	defer file.Close()
	info, e := file.Stat()
	if e != nil || !info.Mode().IsRegular() || info.Size() > 256<<10 {
		return f, errors.New("invalid queue file")
	}
	d := json.NewDecoder(io.LimitReader(file, 256<<10+1))
	d.DisallowUnknownFields()
	var got queueFile
	if d.Decode(&got) != nil || d.Decode(new(any)) != io.EOF || !got.valid() {
		return f, errors.New("invalid queue file")
	}
	return got, nil
}
func (st *queueStorage) save(f queueFile) error {
	if !f.valid() {
		return errors.New("invalid queue")
	}
	dir := filepath.Dir(st.path)
	w, e := os.CreateTemp(dir, ".playlists-")
	if e != nil {
		return e
	}
	defer os.Remove(w.Name())
	e = json.NewEncoder(w).Encode(f)
	if e == nil {
		e = w.Sync()
	}
	ce := w.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	if e = os.Rename(w.Name(), st.path); e != nil {
		return e
	}
	d, e := os.Open(dir)
	if e != nil {
		return e
	}
	defer d.Close()
	return d.Sync()
}

type queueAction struct {
	Operation string `json:"operation"`
	Playlist  string `json:"playlist,omitempty"`
	Execute   bool   `json:"execute"`
	Shuffle   *bool  `json:"shuffle,omitempty"`
	Repeat    string `json:"repeat,omitempty"`
}

func (q queueAction) valid() bool {
	if q.Playlist != "" && !radioID.MatchString(q.Playlist) {
		return false
	}
	if q.Operation == "mode" {
		return q.Playlist == "" && (q.Shuffle != nil || q.Repeat != "") && (q.Repeat == "" || q.Repeat == "all" || q.Repeat == "off")
	}
	if q.Shuffle != nil || q.Repeat != "" {
		return false
	}
	switch q.Operation {
	case "select":
		return q.Playlist != ""
	case "play":
		return true
	case "next", "previous":
		return q.Playlist == ""
	}
	return false
}

type queueDecision struct {
	Cursor   queueCursor `json:"cursor"`
	Track    *queueTrack `json:"track,omitempty"`
	Executed bool        `json:"executed"`
	Queued   bool        `json:"queued"`
}

func queueOrder(f queueFile) []int {
	c := f.Cursor
	n := len(f.Lists[c.Playlist].Tracks)
	a := make([]int, n)
	for i := range a {
		a[i] = i
	}
	if c.Shuffle && n > 1 {
		hash := fnv.New64a()
		_, _ = hash.Write([]byte(c.Playlist))
		rnd := rand.New(rand.NewPCG(c.Seed, hash.Sum64()))
		rnd.Shuffle(n, func(i, j int) { a[i], a[j] = a[j], a[i] })
	}
	return a
}
func queuePlan(f queueFile, q queueAction) (queueDecision, int) {
	c := f.Cursor
	if q.Playlist != "" {
		if _, ok := f.Lists[q.Playlist]; !ok {
			return queueDecision{}, 404
		}
		c.Playlist = q.Playlist
		c.Index = 0
		c.Seed++
	}
	if q.Operation == "mode" {
		if q.Shuffle != nil && *q.Shuffle != c.Shuffle {
			old := queueOrder(f)
			c.Shuffle = *q.Shuffle
			c.Seed++
			f.Cursor = c
			if len(old) > 0 {
				c.Index = slices.Index(queueOrder(f), old[c.Index])
			}
		}
		if q.Repeat != "" {
			c.Repeat = q.Repeat
		}
	} else if c.Playlist == "" {
		return queueDecision{}, 409
	}
	n := len(f.Lists[c.Playlist].Tracks)
	switch q.Operation {
	case "next":
		c.Index++
	case "previous":
		c.Index--
	}
	if n > 0 && (c.Index < 0 || c.Index >= n) {
		if c.Repeat != "all" {
			return queueDecision{}, 409
		}
		c.Index = (c.Index + n) % n
	}
	f.Cursor = c
	out := queueDecision{Cursor: c}
	if n > 0 {
		t := f.Lists[c.Playlist].Tracks[queueOrder(f)[c.Index]]
		out.Track = &t
	}
	return out, 200
}
func (s *core) registerMediaQueue(m *http.ServeMux) {
	s.registerQueueStore(m, &queueStorage{path: filepath.Join(dataDir, "playlists.json")})
}

type playlistInfo struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Count int    `json:"count"`
}

func (s *core) registerQueueStore(m *http.ServeMux, st *queueStorage) {
	readErr := func(w http.ResponseWriter) { fail(w, 500, "queue_storage", "Local playlist state unavailable") }
	l := s.protected(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		id := r.PathValue("id")
		if id != "" && !radioID.MatchString(id) {
			fail(w, 400, "invalid_playlist", "Invalid playlist ID")
			return
		}
		var candidate namedPlaylist
		if r.Method == "PUT" {
			if !decode(w, r, &candidate) {
				return
			}
			if !candidate.valid() {
				fail(w, 400, "invalid_playlist", "Specify a name and 1–64 catalog IDs")
				return
			}
		}
		st.mu.Lock()
		defer st.mu.Unlock()
		f, e := st.load()
		if e != nil {
			readErr(w)
			return
		}
		switch r.Method {
		case "GET":
			if id != "" {
				p, ok := f.Lists[id]
				if !ok {
					fail(w, 404, "playlist_missing", "Unknown playlist")
					return
				}
				respond(w, 200, p)
				return
			}
			a := make([]playlistInfo, 0, len(f.Lists))
			for id, p := range f.Lists {
				a = append(a, playlistInfo{id, p.Name, len(p.Tracks)})
			}
			sort.Slice(a, func(i, j int) bool { return a[i].ID < a[j].ID })
			respond(w, 200, map[string]any{"items": a})
			return
		case "PUT":
			if _, ok := f.Lists[id]; !ok && len(f.Lists) >= 24 {
				fail(w, 409, "playlist_limit", "Too many playlists")
				return
			}
			f.Lists[id] = candidate
			if f.Cursor.Playlist == id {
				f.Cursor.Index = 0
			}
		case "DELETE":
			if _, ok := f.Lists[id]; !ok {
				fail(w, 404, "playlist_missing", "Unknown playlist")
				return
			}
			delete(f.Lists, id)
			if f.Cursor.Playlist == id {
				f.Cursor.Playlist = ""
				f.Cursor.Index = 0
			}
		}
		if st.save(f) != nil {
			readErr(w)
			return
		}
		w.WriteHeader(204)
	})
	for _, p := range []string{"GET /v1/playlists", "GET /v1/playlists/{id}", "PUT /v1/playlists/{id}", "DELETE /v1/playlists/{id}"} {
		m.HandleFunc(p, l)
	}
	m.HandleFunc("GET /v1/media/queue", s.protected(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		st.mu.Lock()
		defer st.mu.Unlock()
		f, e := st.load()
		if e != nil {
			readErr(w)
			return
		}
		d, _ := queuePlan(f, queueAction{Operation: "mode"})
		respond(w, 200, d)
	}))
	m.HandleFunc("POST /v1/media/queue/action", s.protected(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var q queueAction
		if !decode(w, r, &q) {
			return
		}
		if !q.valid() {
			fail(w, 400, "invalid_queue_action", "Invalid queue operation")
			return
		}
		st.mu.Lock()
		defer st.mu.Unlock()
		f, e := st.load()
		if e != nil {
			readErr(w)
			return
		}
		out, code := queuePlan(f, q)
		if code != 200 {
			fail(w, code, "queue_unavailable", "No selected item in that direction or playlist")
			return
		}
		playing := q.Operation == "play" || q.Operation == "next" || q.Operation == "previous"
		if playing && !s.queueTrackExists(r.Context(), m, *out.Track) {
			fail(w, 409, "track_missing", "Catalog item is missing or unavailable")
			return
		}
		if q.Execute {
			if r.Context().Err() != nil {
				fail(w, 408, "queue_cancelled", "Request cancelled before execution")
				return
			}
			old := f.Cursor
			f.Cursor = out.Cursor
			if st.save(f) != nil {
				readErr(w)
				return
			}
			if playing {
				j := jobRequest{Operation: "media_play", MediaID: out.Track.ID}
				if out.Track.Kind == "radio" {
					j = jobRequest{Operation: "radio_play", RadioID: out.Track.ID}
				} else if out.Track.Kind == "soundcloud" {
					j = jobRequest{Operation: "soundcloud_play", SoundCloudID: out.Track.ID}
				} else if out.Track.Kind == "youtube" {
					j = jobRequest{Operation: "youtube_play", YouTubeID: out.Track.ID}
				}
				b, _ := json.Marshal(j)
				code := turnLocal(r.Context(), s, m, "POST", "/v1/device/jobs", b, nil)
				if code != 201 {
					f.Cursor = old
					if st.save(f) != nil {
						readErr(w)
						return
					}
					fail(w, code, "queue_job_failed", "Station did not accept the play request")
					return
				}
				out.Queued = true
			}
			out.Executed = true
		}
		respond(w, 200, out)
	}))
}
func (s *core) queueTrackExists(ctx context.Context, h http.Handler, t queueTrack) bool {
	if ctx.Err() != nil {
		return false
	}
	if t.Kind == "radio" {
		var entry radioEntry
		return turnLocal(ctx, s, h, "GET", "/v1/radio/"+t.ID, nil, &entry) == 200 && entry.ID == t.ID && validRadio(entry)
	}
	if t.Kind == "soundcloud" {
		if !soundCloudIDOK(t.ID) || s.soundcloud == nil {
			return false
		}
		var d struct {
			ID string `json:"id"`
		}
		return turnLocal(ctx, s, h, "GET", "/v1/soundcloud/stream/"+t.ID, nil, &d) == 200 && d.ID == t.ID
	}
	if t.Kind == "youtube" {
		if !youtubeIDOK(t.ID) || s.youtube == nil {
			return false
		}
		var d struct {
			ID string `json:"id"`
		}
		return turnLocal(ctx, s, h, "GET", "/v1/youtube/stream/"+t.ID, nil, &d) == 200 && d.ID == t.ID
	}
	var cat struct{ Items []struct{ ID string } }
	if turnLocal(ctx, s, h, "GET", "/v1/media", nil, &cat) != 200 {
		return false
	}
	for _, entry := range cat.Items {
		if entry.ID == t.ID {
			return true
		}
	}
	return false
}
func (s *core) queueVoiceCommand(ctx context.Context, h http.Handler, text string, execute bool) (localCommand, bool) {
	v := normalizeCommand(text)
	q := queueAction{Execute: execute}
	var name string
	switch v {
	case "следующий трек", "следующая запись":
		q.Operation = "next"
	case "предыдущий трек", "предыдущая запись":
		q.Operation = "previous"
	case "перемешай очередь", "выключи перемешивание":
		b := v == "перемешай очередь"
		q.Operation = "mode"
		q.Shuffle = &b
	case "повторяй очередь", "выключи повтор очереди":
		q.Operation = "mode"
		q.Repeat = "off"
		if v == "повторяй очередь" {
			q.Repeat = "all"
		}
	default:
		if !strings.HasPrefix(v, "включи плейлист ") {
			return localCommand{}, false
		}
		q.Operation = "play"
		name = strings.TrimSpace(strings.TrimPrefix(v, "включи плейлист "))
	}
	c := localCommand{Intent: "media_queue"}
	if ctx.Err() != nil {
		c.Text = "Команда отменена."
		return c, true
	}
	if name != "" {
		var cat struct{ Items []playlistInfo }
		if turnLocal(ctx, s, h, "GET", "/v1/playlists", nil, &cat) != 200 {
			c.Text = "Каталог плейлистов недоступен."
			return c, true
		}
		for _, p := range cat.Items {
			if normalizeCommand(p.Name) == name && radioID.MatchString(p.ID) {
				if q.Playlist != "" {
					c.Text = "Несколько плейлистов имеют такое название."
					return c, true
				}
				q.Playlist = p.ID
			}
		}
		if q.Playlist == "" {
			c.Text = "Плейлист не найден."
			return c, true
		}
	}
	b, _ := json.Marshal(q)
	var out queueDecision
	code := turnLocal(ctx, s, h, "POST", "/v1/media/queue/action", b, &out)
	if code != 200 {
		c.Text = "Очередь не изменилась: проверьте выбранный плейлист, границы очереди и доступность записи."
		return c, true
	}
	c.Action = map[string]any{"operation": q.Operation, "playlist": out.Cursor.Playlist, "position": out.Cursor.Index + 1}
	c.Executed = out.Executed
	switch {
	case out.Queued:
		c.Text = "Запись поставлена в очередь станции."
	case out.Executed:
		c.Text = "Настройки очереди сохранены."
	default:
		c.Text = "Предпросмотр: очередь и воспроизведение не изменены."
	}
	return c, true
}
