package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestNotePreviewAndRestart(t *testing.T) {
	p := filepath.Join(t.TempDir(), "notes.json")
	s := newNoteStore(p)
	for _, cmd := range []string{"запомни Телефон", "добавь Молоко в список покупок", "добавь Ремонт в список дел"} {
		v, ok := s.noteCommand(cmd, false)
		if !ok || v.Executed {
			t.Fatal(v)
		}
		if _, e := os.Stat(p); !os.IsNotExist(e) {
			t.Fatal(e)
		}
		break
	}
	for _, cmd := range []string{"запомни Телефон", "добавь Молоко в список покупок", "добавь Ремонт в список дел"} {
		v, _ := s.noteCommand(cmd, true)
		if !v.Executed {
			t.Fatal(v)
		}
	}
	st, e := os.Stat(p)
	if e != nil || st.Mode().Perm() != 0600 {
		t.Fatal(st, e)
	}
	s = newNoteStore(p)
	v, _ := s.noteCommand("покажи список покупок?", false)
	if v.Text != "Молоко." {
		t.Fatal(v)
	}
	v, _ = s.noteCommand("вычеркни мол", true)
	if v.Executed {
		t.Fatal(v)
	}
	v, _ = s.noteCommand("вычеркни молоко", false)
	if v.Executed {
		t.Fatal(v)
	}
	v, _ = s.noteCommand("вычеркни молоко", true)
	if !v.Executed {
		t.Fatal(v)
	}
	v, _ = s.noteCommand("покажи список покупок", true)
	if v.Text != "Список пуст." {
		t.Fatal(v)
	}
	if _, ok := s.noteCommand("как мне запомнить покупки", true); ok {
		t.Fatal("implicit recording")
	}
}
func TestNoteAmbiguousConcurrent(t *testing.T) {
	s := newNoteStore(filepath.Join(t.TempDir(), "notes.json"))
	var w sync.WaitGroup
	for i := 0; i < 12; i++ {
		w.Add(1)
		go func() {
			defer w.Done()
			if _, e := s.apply(noteOp{op: "add", kind: "shopping", text: "Хлеб"}, true); e != nil {
				t.Error(e)
			}
		}()
	}
	w.Wait()
	if _, e := s.apply(noteOp{op: "check", kind: "shopping", text: "хлеб", checked: true}, true); e != noteAmbiguous {
		t.Fatal(e)
	}
	a, e := s.apply(noteOp{op: "list"}, false)
	if e != nil || len(a) != 12 {
		t.Fatal(len(a), e)
	}
	for _, v := range a {
		if v.Checked {
			t.Fatal(v)
		}
	}
	if _, e = s.apply(noteOp{op: "delete", id: a[0].ID}, true); e != nil {
		t.Fatal(e)
	}
}
func TestNoteBoundAndCorrupt(t *testing.T) {
	s := newNoteStore(filepath.Join(t.TempDir(), "notes.json"))
	a := make([]noteItem, noteCap)
	for i := range a {
		a[i] = noteItem{ID: fmt.Sprintf("%024x", i), Kind: "note", Text: "текст"}
	}
	if e := s.persist(a); e != nil {
		t.Fatal(e)
	}
	if _, e := s.apply(noteOp{op: "add", kind: "note", text: "тест"}, true); e != noteFull {
		t.Fatal(e)
	}
	if _, e := s.apply(noteOp{op: "add", kind: "note", text: strings.Repeat("ж", 241)}, true); e != noteInvalid {
		t.Fatal(e)
	}
	if e := os.WriteFile(s.path, []byte("broken"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := s.apply(noteOp{op: "add", kind: "note", text: "тест"}, true); e == nil {
		t.Fatal("corrupt store overwritten")
	}
	b, _ := os.ReadFile(s.path)
	if string(b) != "broken" {
		t.Fatal(string(b))
	}
}
