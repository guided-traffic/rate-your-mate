package services

import (
	"net/http"
	"sync"
	"testing"
	"time"
)

// A sync run whose Steam calls keep failing ends after one attempt per game
// instead of starting over and over.
func TestSyncStopsOnPersistentErrors(t *testing.T) {
	f := newGameFixture(t, nil)
	for _, id := range []int{730, 440} {
		f.stub.status[id] = http.StatusInternalServerError
		if err := f.cache.InsertIfNotExists(id, "game"); err != nil {
			t.Fatal(err)
		}
	}
	cb, wait := collectSync(t)

	f.svc.TriggerSyncIfNeeded(cb)
	events := wait()
	waitIdle(t, f.svc)

	if n := f.stub.count("appdetails"); n != 2 {
		t.Fatalf("appdetails requests = %d, want one per game", n)
	}
	if last := events[len(events)-1]; last != (syncEvent{"complete", 0, 2}) {
		t.Fatalf("last event = %v", last)
	}
	// The games stay due, so a later trigger retries them.
	if n, _ := f.cache.CountGamesNeedingSync(gameCacheMaxAge, failedFetchRetryDelay); n != 2 {
		t.Fatalf("games needing sync = %d, want 2", n)
	}
}

// A 429 ends the run; the rate-limit pause covers the following minutes.
func TestSyncStopsOnRateLimit(t *testing.T) {
	f := newGameFixture(t, nil)
	for _, id := range []int{730, 440, 570} {
		f.stub.status[id] = http.StatusTooManyRequests
		if err := f.cache.InsertIfNotExists(id, "game"); err != nil {
			t.Fatal(err)
		}
	}
	cb, wait := collectSync(t)

	f.svc.TriggerSyncIfNeeded(cb)
	wait()
	waitIdle(t, f.svc)

	if n := f.stub.count("appdetails"); n != 1 {
		t.Fatalf("appdetails requests = %d, want 1", n)
	}
	if !f.svc.isRateLimited() {
		t.Fatal("rate limit pause not set")
	}
	// While paused, another trigger makes no request.
	cb2, wait2 := collectSync(t)
	f.svc.TriggerSyncIfNeeded(cb2)
	wait2()
	waitIdle(t, f.svc)
	if n := f.stub.count("appdetails"); n != 1 {
		t.Fatalf("appdetails requests after second trigger = %d, want 1", n)
	}
}

// Games that join while a run is going are picked up by a follow-up round.
func TestSyncContinuesWhileMakingProgress(t *testing.T) {
	f := newGameFixture(t, nil)
	f.stub.details[730] = `{"name":"Counter-Strike 2","categories":[{"description":"Multi-player"}]}`
	f.stub.details[440] = `{"name":"Team Fortress 2","categories":[{"description":"Online Co-op"}]}`
	if err := f.cache.InsertIfNotExists(730, "cs"); err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	events := make(chan syncEvent, 100)
	cb := func(phase, _ string, processed, total int) {
		// A new user registers 440 during the first round.
		once.Do(func() {
			if err := f.cache.InsertIfNotExists(440, "tf2"); err != nil {
				t.Error(err)
			}
		})
		events <- syncEvent{phase, processed, total}
	}

	f.svc.TriggerSyncIfNeeded(cb)
	timeout := time.After(10 * time.Second)
	for done := false; !done; {
		select {
		case e := <-events:
			done = e.phase == "complete"
		case <-timeout:
			t.Fatal("sync did not complete")
		}
	}
	waitIdle(t, f.svc)
	for _, id := range []int{730, 440} {
		if c, _ := f.cache.GetByAppID(id); c == nil || len(c.GetCategories()) != 1 {
			t.Fatalf("%d not synced: %+v", id, c)
		}
	}
}
