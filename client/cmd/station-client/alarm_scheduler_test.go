package main

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func testAlarm(id string, t time.Time) scheduledAlarm {
	return scheduledAlarm{ID: id, DueAt: t.UTC().Format(time.RFC3339Nano)}
}
func waitAlarm[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(2 * time.Second):
		t.Fatal("scheduler timeout")
		var zero T
		return zero
	}
}
func startAlarmTest(t *testing.T, cache alarmCache, interval time.Duration, io alarmIO) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); scheduleAlarms(ctx, cache, interval, io) }()
	stop := func() { cancel(); waitAlarm(t, done) }
	t.Cleanup(stop)
	return stop
}
func TestAlarmCachedDeadlineWhileNetworkBlocked(t *testing.T) {
	due := time.Now().Add(60 * time.Millisecond)
	a := testAlarm("first", due)
	stale := testAlarm("expired", time.Now().Add(-alarmGrace-time.Second))
	began := make(chan time.Time, 2)
	acked := make(chan scheduledAlarm, 2)
	io := alarmIO{now: time.Now, retry: time.Second, fetch: func(c context.Context) ([]scheduledAlarm, error) { <-c.Done(); return nil, c.Err() }, save: func(alarmCache) error { return nil },
		play: func(_ context.Context, a scheduledAlarm) error {
			if a.ID != "first" {
				t.Errorf("played stale row")
			}
			began <- time.Now()
			return nil
		},
		ack: func(_ context.Context, a scheduledAlarm) error { acked <- a; return nil }}
	startAlarmTest(t, alarmCache{[]scheduledAlarm{stale, a}}, time.Hour, io)
	got := waitAlarm(t, began)
	if delta := got.Sub(due); delta < 0 || delta > 500*time.Millisecond {
		t.Fatalf("deadline drift %s", delta)
	}
	if actual := waitAlarm(t, acked); actual.key() != a.key() {
		t.Fatal("wrong occurrence")
	}
}
func TestAlarmBusyOfflineRetryAndDurability(t *testing.T) {
	a := testAlarm("alarm", time.Now())
	var attempts, plays, acks, writes atomic.Int32
	var persisted atomic.Bool
	done := make(chan struct{}, 1)
	io := alarmIO{now: time.Now, retry: 10 * time.Millisecond, fetch: func(context.Context) ([]scheduledAlarm, error) { return nil, errors.New("offline") },
		play: func(context.Context, scheduledAlarm) error {
			if attempts.Add(1) == 1 {
				return errors.New("native busy")
			}
			plays.Add(1)
			return nil
		},
		save: func(c alarmCache) error {
			if writes.Add(1) == 1 {
				return errors.New("disk busy")
			}
			persisted.Store(c.Alarms[0].Played)
			return nil
		},
		ack: func(context.Context, scheduledAlarm) error {
			if !persisted.Load() {
				t.Error("early ack")
			}
			if acks.Add(1) == 1 {
				return errors.New("offline")
			}
			done <- struct{}{}
			return nil
		}}
	stop := startAlarmTest(t, alarmCache{[]scheduledAlarm{a}}, 20*time.Millisecond, io)
	waitAlarm(t, done)
	stop()
	if plays.Load() != 1 || attempts.Load() != 2 || acks.Load() != 2 || writes.Load() != 2 {
		t.Fatalf("unexpected retry counts %d %d %d %d", plays.Load(), attempts.Load(), acks.Load(), writes.Load())
	}
}
func TestAlarmOverlapSnoozeAndCancel(t *testing.T) {
	now := time.Now()
	a := testAlarm("a", now)
	b := testAlarm("b", now)
	replacement := testAlarm("a", now.Add(time.Hour))
	started := make(chan string, 3)
	release := make(chan struct{})
	synced := make(chan struct{}, 1)
	ackIDs := make(chan string, 4)
	io := alarmIO{now: time.Now, retry: time.Second,
		fetch: func(ctx context.Context) ([]scheduledAlarm, error) {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-release:
				return []scheduledAlarm{replacement, b}, nil
			}
		},
		save: func(c alarmCache) error {
			if len(c.Alarms) > 0 && c.Alarms[0].DueAt == replacement.DueAt {
				select {
				case synced <- struct{}{}:
				default:
				}
			}
			return nil
		},
		play: func(c context.Context, item scheduledAlarm) error {
			started <- item.ID
			if item.ID == "a" {
				select {
				case <-synced:
					return nil
				case <-c.Done():
					return c.Err()
				}
			}
			<-c.Done()
			return c.Err()
		},
		ack: func(_ context.Context, item scheduledAlarm) error { ackIDs <- item.ID; return nil }}
	stop := startAlarmTest(t, alarmCache{[]scheduledAlarm{a, b}}, time.Hour, io)
	if waitAlarm(t, started) != "a" {
		t.Fatal("wrong first row")
	}
	close(release)
	if waitAlarm(t, started) != "b" {
		t.Fatal("snoozed row played")
	}
	stop()
	if len(ackIDs) != 0 {
		t.Fatal("ACK on canceled or replaced occurrence")
	}
}
func TestAlarmRestartRetriesOnlyAck(t *testing.T) {
	a := testAlarm("played", time.Now().Add(-time.Hour))
	a.Played = true
	acked := make(chan struct{}, 1)
	io := alarmIO{now: time.Now, retry: time.Second, fetch: func(context.Context) ([]scheduledAlarm, error) { return []scheduledAlarm{a, a}, nil }, play: func(context.Context, scheduledAlarm) error { t.Error("replayed"); return nil }, ack: func(context.Context, scheduledAlarm) error { acked <- struct{}{}; return nil }, save: func(alarmCache) error { return nil }}
	stop := startAlarmTest(t, alarmCache{[]scheduledAlarm{a}}, time.Hour, io)
	waitAlarm(t, acked)
	stop()
}

func TestAlarmOwnerRejectsSecondScheduler(t *testing.T) {
	dir := t.TempDir()
	release, e := alarmOwner(dir)
	if e != nil {
		t.Fatal(e)
	}
	if another, e := alarmOwner(dir); e == nil {
		another()
		t.Fatal("two alarm scheduler owners")
	}
	release()
	release, e = alarmOwner(dir)
	if e != nil {
		t.Fatal(e)
	}
	release()
}
