package events

import (
	"encoding/json"
	"math"
	"sync"
	"testing"
	"time"
)

func TestPublishAndSubscribeReplay(t *testing.T) {
	b := New()
	defer b.Close()

	// Empty bus: Subscribe(0) gives empty backlog; Subscribe(1) signals reset.
	backlog, ch0, cancel0, ok := b.Subscribe(0)
	if !ok || len(backlog) != 0 {
		t.Fatalf("Subscribe(0) on empty bus = (len=%d, ok=%v), want (0, true)", len(backlog), ok)
	}
	defer cancel0()

	resetBacklog, _, cancelReset0, ok := b.Subscribe(1)
	if !ok || len(resetBacklog) != 1 || resetBacklog[0].Type != "reset" || resetBacklog[0].ID != 0 {
		t.Fatalf("Subscribe(1) on empty bus = (%+v, ok=%v), want single reset event ID=0", resetBacklog, ok)
	}
	cancelReset0()

	b.Publish("node.online", map[string]string{"node": "alpha"})
	b.Publish("player.join", map[string]int{"count": 3})

	// Live subscriber received both events.
	for i, wantType := range []string{"node.online", "player.join"} {
		select {
		case ev := <-ch0:
			if ev.ID != uint64(i+1) || ev.Type != wantType {
				t.Fatalf("live event %d = %+v, want ID=%d Type=%q", i, ev, i+1, wantType)
			}
			if ev.Time.Location() != time.UTC {
				t.Fatalf("expected UTC timestamp, got %v", ev.Time.Location())
			}
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for live event %d", i)
		}
	}

	// Replay from 0 returns 1, 2.
	b0, _, c0, ok := b.Subscribe(0)
	if !ok || len(b0) != 2 || b0[0].ID != 1 || b0[1].ID != 2 {
		t.Fatalf("Subscribe(0) backlog = %+v, ok=%v", b0, ok)
	}
	if string(b0[0].Data) != `{"node":"alpha"}` {
		t.Fatalf("unexpected event 1 data: %s", b0[0].Data)
	}
	c0()

	// Replay after 1 returns only 2.
	b1, _, c1, ok := b.Subscribe(1)
	if !ok || len(b1) != 1 || b1[0].ID != 2 {
		t.Fatalf("Subscribe(1) backlog = %+v, ok=%v", b1, ok)
	}
	c1()

	// Replay after 2 returns empty slice.
	b2, _, c2, ok := b.Subscribe(2)
	if !ok || len(b2) != 0 {
		t.Fatalf("Subscribe(2) backlog = %+v, ok=%v", b2, ok)
	}
	c2()

	// Replay after 3 (> latest) emits reset event with ID == latest.
	b3, _, c3, ok := b.Subscribe(3)
	if !ok || len(b3) != 1 || b3[0].Type != "reset" || b3[0].ID != 2 {
		t.Fatalf("Subscribe(3) backlog = %+v, ok=%v", b3, ok)
	}
	var payload map[string]any
	if err := json.Unmarshal(b3[0].Data, &payload); err != nil {
		t.Fatalf("reset data unmarshal failed: %v", err)
	}
	if payload["reason"] != "replay_window_expired" || payload["refresh"] != true {
		t.Fatalf("unexpected reset payload: %+v", payload)
	}
	c3()
}

func TestReplayWindowBoundary(t *testing.T) {
	b := New()
	defer b.Close()

	const total = 520
	for i := 1; i <= total; i++ {
		b.Publish("tick", i)
	}

	// History retains the latest 512 events: IDs 9..520.
	all, _, cancelAll, ok := b.Subscribe(0)
	if !ok || len(all) != 512 || all[0].ID != 9 || all[511].ID != 520 {
		t.Fatalf("Subscribe(0) len=%d first=%d last=%d ok=%v", len(all), all[0].ID, all[len(all)-1].ID, ok)
	}
	cancelAll()

	// Exact boundary: after == history[0].ID - 1 == 8 has missed nothing.
	exact, _, cancelExact, ok := b.Subscribe(8)
	if !ok || len(exact) != 512 || exact[0].ID != 9 || exact[511].ID != 520 {
		t.Fatalf("Subscribe(8) len=%d ok=%v, want 512 events starting at 9", len(exact), ok)
	}
	cancelExact()

	// Expired boundary: after == 7 (< 8) missed event 8 -> reset.
	expired, _, cancelExpired, ok := b.Subscribe(7)
	if !ok || len(expired) != 1 || expired[0].Type != "reset" || expired[0].ID != 520 {
		t.Fatalf("Subscribe(7) = %+v, ok=%v, want single reset ID=520", expired, ok)
	}
	cancelExpired()
}

func TestPublishInvalidJSONIgnored(t *testing.T) {
	b := New()
	defer b.Close()

	_, ch, cancel, ok := b.Subscribe(0)
	if !ok {
		t.Fatal("Subscribe failed")
	}
	defer cancel()

	b.Publish("bad.chan", make(chan int))
	b.Publish("bad.nan", math.NaN())
	b.Publish("good", "ok")

	select {
	case ev := <-ch:
		if ev.ID != 1 || ev.Type != "good" {
			t.Fatalf("expected ID=1 Type='good', got %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for valid event")
	}
}

func TestSlowSubscriberEvictionAndCancelIdempotency(t *testing.T) {
	b := New()
	defer b.Close()

	_, slowCh, slowCancel, ok := b.Subscribe(0)
	if !ok {
		t.Fatal("slow Subscribe failed")
	}
	_, fastCh, fastCancel, ok := b.Subscribe(0)
	if !ok {
		t.Fatal("fast Subscribe failed")
	}
	defer fastCancel()

	// Buffer capacity is 64; 65th publish overflows slowCh and evicts it.
	for i := 1; i <= 65; i++ {
		b.Publish("msg", i)
		select {
		case ev, open := <-fastCh:
			if !open || ev.ID != uint64(i) {
				t.Fatalf("fastCh got ev=%+v open=%v at i=%d", ev, open, i)
			}
		case <-time.After(time.Second):
			t.Fatalf("fastCh timed out at i=%d", i)
		}
	}

	// Slow channel contains the first 64 events and is then closed.
	count := 0
	for range slowCh {
		count++
	}
	if count != 64 {
		t.Fatalf("expected slowCh to contain 64 buffered events before closing, got %d", count)
	}

	// Cancel is safe to call on an evicted subscriber and idempotent on active ones.
	slowCancel()
	slowCancel()
	fastCancel()
	fastCancel()

	if _, open := <-fastCh; open {
		t.Fatal("expected fastCh to be closed after cancel")
	}
}

func TestMaxSubscribersCap(t *testing.T) {
	b := New()
	defer b.Close()

	cancels := make([]func(), 0, 128)
	for i := 0; i < 128; i++ {
		_, _, cancel, ok := b.Subscribe(0)
		if !ok {
			t.Fatalf("Subscribe #%d failed unexpectedly", i)
		}
		cancels = append(cancels, cancel)
	}

	backlog, ch, noOpCancel, ok := b.Subscribe(0)
	if ok || backlog != nil || ch != nil {
		t.Fatalf("expected 129th Subscribe to fail, got ok=%v", ok)
	}
	noOpCancel()

	// Free one slot and subscribe again.
	cancels[0]()
	_, _, extraCancel, ok := b.Subscribe(0)
	if !ok {
		t.Fatal("expected Subscribe to succeed after canceling one subscriber")
	}
	extraCancel()
	for _, c := range cancels[1:] {
		c()
	}
}

func TestCloseBehavior(t *testing.T) {
	b := New()
	_, ch, cancel, ok := b.Subscribe(0)
	if !ok {
		t.Fatal("Subscribe failed")
	}

	b.Publish("before", 1)
	if ev := <-ch; ev.ID != 1 {
		t.Fatalf("got ID=%d, want 1", ev.ID)
	}

	b.Close()
	if _, open := <-ch; open {
		t.Fatal("expected subscriber channel to be closed after Bus.Close")
	}

	// Idempotent Close and post-Close Cancel must not panic.
	b.Close()
	cancel()

	// Publish after Close is ignored; Subscribe after Close returns ok=false.
	b.Publish("after", 2)
	if backlog, subCh, postCancel, ok := b.Subscribe(0); ok || backlog != nil || subCh != nil {
		t.Fatalf("expected Subscribe after Close to fail, got ok=%v", ok)
	} else {
		postCancel()
	}
}

func TestBusConcurrent(t *testing.T) {
	t.Run("publish subscribe and close", func(t *testing.T) {
		b := New()
		var pubWg sync.WaitGroup
		var subWg sync.WaitGroup

		for p := 0; p < 4; p++ {
			pubWg.Add(1)
			go func(worker int) {
				defer pubWg.Done()
				for i := 0; i < 100; i++ {
					b.Publish("work", map[string]int{"w": worker, "i": i})
				}
			}(p)
		}

		for s := 0; s < 8; s++ {
			subWg.Add(1)
			go func() {
				defer subWg.Done()
				backlog, ch, cancel, ok := b.Subscribe(0)
				if !ok {
					return
				}
				defer cancel()
				var lastID uint64
				for _, ev := range backlog {
					if ev.ID != lastID+1 {
						t.Errorf("non-contiguous backlog ID: got %d after %d", ev.ID, lastID)
						return
					}
					lastID = ev.ID
				}
				for ev := range ch {
					if ev.ID != lastID+1 {
						t.Errorf("non-contiguous live ID: got %d after %d", ev.ID, lastID)
						return
					}
					lastID = ev.ID
				}
			}()
		}

		pubWg.Wait()
		b.Close()
		subWg.Wait()
	})

	t.Run("close while publishing", func(t *testing.T) {
		b := New()
		var wg sync.WaitGroup
		for p := 0; p < 4; p++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := 0; i < 100; i++ {
					b.Publish("work", i)
				}
			}()
		}
		for s := 0; s < 4; s++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, ch, cancel, ok := b.Subscribe(0)
				if !ok {
					return
				}
				defer cancel()
				for range ch {
				}
			}()
		}
		b.Close()
		wg.Wait()
	})
}
