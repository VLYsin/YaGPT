package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestDialogGrantScopeAndReplay(t *testing.T) {
	st := new(sessionStore)
	job := strings.Repeat("a", 32)
	expires := time.Now().Add(time.Minute)
	if _, e := st.openDialog(job, "station", "mock", "mock"); e != errSessionMissing {
		t.Fatal(e)
	}
	if !st.grantDialog(job, "station", expires) {
		t.Fatal("stateless grant")
	}
	v0, e0 := st.openDialog(job, "station", "mock", "mock")
	if e0 != nil || v0.ID != "" || len(st.items) != 0 {
		t.Fatal("should be stateless", e0)
	}
	if _, e := st.openDialog(job, "station", "mock", "mock"); e != errSessionMissing {
		t.Fatal("replay", e)
	}
	st.enabled = true
	if _, e := st.openDialog(job, "station", "mock", "mock"); e != errSessionMissing {
		t.Fatal(e)
	}
	if !st.grantDialog(job, "station", expires) {
		t.Fatal("grant")
	}
	if _, e := st.openDialog(job, "other", "mock", "mock"); e != errSessionMissing {
		t.Fatal(e)
	}
	v, e := st.openDialog(job, "station", "mock", "mock")
	if e != nil {
		t.Fatal(e)
	}
	if ok := st.grantDialog(strings.Repeat("b", 32), "station", expires); !ok {
		t.Fatal("second grant")
	}
	if _, e := st.openDialog(strings.Repeat("b", 32), "station", "mock", "mock"); e != errSessionFull {
		t.Fatal(e)
	}
	if e := st.closeDialog("other", v.ID); e != errSessionMissing {
		t.Fatal(e)
	}
	if e := st.closeDialog("station", v.ID); e != nil {
		t.Fatal(e)
	}
	if _, e := st.openDialog(job, "station", "mock", "mock"); e != errSessionMissing {
		t.Fatal(e)
	}
	regular, e := st.create("station", "mock", "mock")
	if e != nil {
		t.Fatal(e)
	}
	if e := st.closeDialog("station", regular.ID); e != errSessionMissing {
		t.Fatal(e)
	}
	st.mu.Lock()
	st.clearLocked()
	st.mu.Unlock()
}
func TestDialogAbsoluteExpiryAndCancel(t *testing.T) {
	st := sessionStore{enabled: true}
	deadline := time.Now().Add(200 * time.Millisecond)
	st.mu.Lock()
	v, e := st.createLocked("station", "mock", "mock", deadline)
	st.mu.Unlock()
	if e != nil {
		t.Fatal(e)
	}
	ask := func(ctx context.Context, p, m string, v []message) (string, error) { return "answer", nil }
	if _, e := st.turn(context.Background(), "station", v.ID, "mock", "wrong", "hi", ask); e != errSessionMissing {
		t.Fatal(e)
	}
	if _, e := st.turn(context.Background(), "station", v.ID, "mock", "mock", "hi", ask); e != nil {
		t.Fatal(e)
	}
	st.mu.Lock()
	same := st.items[v.ID].Expires.Equal(deadline)
	st.mu.Unlock()
	if !same {
		t.Fatal("extended")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, e = st.turn(ctx, "station", v.ID, "mock", "mock", "again", func(ctx context.Context, p, m string, v []message) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	})
	if !errors.Is(e, errSessionMissing) || ctx.Err() != nil {
		t.Fatalf("expected expiry cancellation: %v", e)
	}
}
