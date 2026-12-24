package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"unicode"
)

type noteItem struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Text    string `json:"text"`
	Checked bool   `json:"checked"`
}
type noteStore struct {
	path string
	mu   sync.Mutex
}

func newNoteStore(path string) *noteStore { return &noteStore{path: path} }
func noteKind(k string) bool              { return k == "shopping" || k == "todo" || k == "note" }
func noteText(t string) bool              { return textOK(t, 240) && strings.IndexFunc(t, unicode.IsControl) < 0 }

var noteKey = regexp.MustCompile("^[0-9a-f]{24}$")

const noteCap = 128

var noteInvalid = errors.New("invalid input")
var noteAbsent = errors.New("item not found")
var noteAmbiguous = errors.New("multiple exact matches")
var noteFull = errors.New("list capacity reached")

// readLocalState opens only regular files in a trusted state directory. Nonblocking
// open avoids waiting on a FIFO swapped in between the path check and open.
func readLocalState(path string, limit int64, required os.FileMode) ([]byte, error) {
	before, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	valid := func(info os.FileInfo) bool {
		return info.Mode().IsRegular() && info.Size() <= limit && (required == 0 || info.Mode().Perm() == required)
	}
	if !valid(before) {
		return nil, errors.New("invalid state file")
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	after, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !valid(after) || !os.SameFile(before, after) {
		return nil, errors.New("state file changed")
	}
	return readLimited(f, limit)
}

func (n *noteStore) load() ([]noteItem, error) {
	b, e := readLocalState(n.path, 512<<10, 0)
	if os.IsNotExist(e) {
		return []noteItem{}, nil
	}
	if e != nil {
		return nil, e
	}
	var a []noteItem
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if e = d.Decode(&a); e != nil {
		return nil, e
	}
	if d.Decode(new(any)) != io.EOF || a == nil || len(a) > noteCap {
		return nil, errors.New("invalid store")
	}
	ids := map[string]bool{}
	for _, v := range a {
		if ids[v.ID] || !noteKey.MatchString(v.ID) || !noteKind(v.Kind) || !noteText(v.Text) {
			return nil, errors.New("invalid store")
		}
		ids[v.ID] = true
	}
	return a, nil
}
func (n *noteStore) persist(a []noteItem) error {
	dir := filepath.Dir(n.path)
	f, e := os.CreateTemp(dir, ".notes-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if e = json.NewEncoder(f).Encode(a); e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	if e = os.Rename(f.Name(), n.path); e != nil {
		return e
	}
	df, e := os.Open(dir)
	if e != nil {
		return e
	}
	defer df.Close()
	return df.Sync()
}

type noteOp struct {
	op, kind, text, id string
	checked            bool
}

func (n *noteStore) apply(o noteOp, exec bool) ([]noteItem, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	a, e := n.load()
	if e != nil {
		return nil, e
	}
	switch o.op {
	case "list":
		if o.kind != "" && !noteKind(o.kind) {
			return nil, noteInvalid
		}
		out := []noteItem{}
		for _, item := range a {
			if o.kind == "" || o.kind == item.Kind {
				out = append(out, item)
			}
		}
		return out, nil
	case "add":
		if !noteKind(o.kind) || !noteText(o.text) {
			return nil, noteInvalid
		}
		if len(a) >= noteCap {
			return nil, noteFull
		}
		v := noteItem{Kind: o.kind, Text: strings.TrimSpace(o.text)}
		if exec {
			var b [12]byte
			if _, e = rand.Read(b[:]); e != nil {
				return nil, e
			}
			v.ID = hex.EncodeToString(b[:])
			a = append(a, v)
			if e = n.persist(a); e != nil {
				return nil, e
			}
		}
		return []noteItem{v}, nil
	case "check", "delete":
		i := -1
		for j, v := range a {
			if (o.id != "" && o.id == v.ID) || (o.id == "" && o.kind == v.Kind && strings.EqualFold(v.Text, o.text)) {
				if i != -1 {
					return nil, noteAmbiguous
				}
				i = j
			}
		}
		if i < 0 {
			return nil, noteAbsent
		}
		v := a[i]
		if o.op == "delete" {
			a = append(a[:i], a[i+1:]...)
		} else {
			if v.Kind == "note" {
				return nil, noteInvalid
			}
			v.Checked = o.checked
			a[i] = v
		}
		if exec {
			if e = n.persist(a); e != nil {
				return nil, e
			}
		}
		return []noteItem{v}, nil
	}
	return nil, noteInvalid
}
func noteError(e error) (int, string) {
	switch e {
	case noteInvalid:
		return 400, "Проверьте тип и текст записи (до 240 символов)."
	case noteAbsent:
		return 404, "Точного совпадения нет."
	case noteAmbiguous:
		return 409, "Есть несколько совпадений. Выберите запись по ID."
	case noteFull:
		return 409, "Список заполнен. Удалите ненужные записи."
	}
	return 503, "Хранилище записей недоступно."
}
func (s *core) registerNotes(m *http.ServeMux, n *noteStore) {
	handle := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		o := noteOp{id: r.PathValue("id")}
		var in struct {
			Kind string `json:"kind"`
			Text string `json:"text"`
		}
		status := 200
		switch r.Method {
		case "GET":
			o.op = "list"
			o.kind = r.URL.Query().Get("kind")
		case "POST":
			if !decode(w, r, &in) {
				return
			}
			o.op, o.kind, o.text = "add", in.Kind, in.Text
			status = 201
		case "PATCH":
			var x struct {
				Checked *bool `json:"checked"`
			}
			if !decode(w, r, &x) {
				return
			}
			if x.Checked == nil {
				fail(w, 400, "invalid", "checked is required")
				return
			}
			o.op, o.checked = "check", *x.Checked
		case "DELETE":
			o.op = "delete"
		}
		a, e := n.apply(o, true)
		if e != nil {
			code, msg := noteError(e)
			fail(w, code, "notes_error", msg)
			return
		}
		respond(w, status, map[string]any{"items": a})
	}
	for _, p := range []string{"GET /v1/notes", "POST /v1/notes", "PATCH /v1/notes/{id}", "DELETE /v1/notes/{id}"} {
		m.HandleFunc(p, s.protected(handle))
	}
}

var notePhrases = []struct {
	re       *regexp.Regexp
	op, kind string
}{
	{regexp.MustCompile(`(?i)^запомни (.+)$`), "add", "note"},
	{regexp.MustCompile(`(?i)^добавь (.+) в список покупок$`), "add", "shopping"},
	{regexp.MustCompile(`(?i)^добавь (.+) в список дел$`), "add", "todo"},
	{regexp.MustCompile(`(?i)^вычеркни (.+) из списка дел$`), "check", "todo"},
	{regexp.MustCompile(`(?i)^вычеркни (.+) из списка покупок$`), "check", "shopping"},
	{regexp.MustCompile(`(?i)^вычеркни (.+)$`), "check", "shopping"},
	{regexp.MustCompile(`(?i)^удали заметку (.+)$`), "delete", "note"},
}

func (n *noteStore) noteCommand(text string, exec bool) (localCommand, bool) {
	t := strings.TrimRight(strings.Join(strings.Fields(text), " "), "!? .")
	o := noteOp{checked: true}
	switch strings.ToLower(t) {
	case "покажи список покупок", "что в списке покупок":
		o.op, o.kind = "list", "shopping"
	case "покажи список дел":
		o.op, o.kind = "list", "todo"
	case "покажи заметки":
		o.op, o.kind = "list", "note"
	default:
		for _, p := range notePhrases {
			if x := p.re.FindStringSubmatch(t); x != nil {
				o.op, o.kind, o.text = p.op, p.kind, x[1]
				break
			}
		}
	}
	if o.op == "" {
		return localCommand{}, false
	}
	c := localCommand{Intent: "notes." + o.op, Action: map[string]any{"kind": o.kind}}
	a, e := n.apply(o, exec)
	if e != nil {
		_, c.Text = noteError(e)
		return c, true
	}
	if o.op == "list" {
		var list []string
		for _, v := range a {
			if !v.Checked {
				list = append(list, v.Text)
			}
		}
		if len(list) == 0 {
			c.Text = "Список пуст."
		} else {
			total := len(list)
			if total > 8 {
				list = list[:8]
			}
			c.Text = strings.Join(list, "; ") + "."
			if total > 8 {
				c.Text += fmt.Sprintf(" Ещё записей: %d.", total-8)
			}
		}
		return c, true
	}
	if !exec {
		c.Text = "Предпросмотр, без изменений: " + a[0].Text
		return c, true
	}
	c.Executed = true
	c.Action["id"] = a[0].ID
	c.Text = map[string]string{"add": "Добавлено: ", "check": "Отмечено: ", "delete": "Удалено: "}[o.op] + a[0].Text
	return c, true
}
