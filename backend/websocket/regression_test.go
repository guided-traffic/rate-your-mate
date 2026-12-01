package websocket

import (
	"sync"
	"testing"
)

// Dropping a slow client must not write the client maps while readers hold
// the read lock. Run with -race.
func TestDropSlowClientIsRaceFree(t *testing.T) {
	h := startHub(t)
	fakeClient(h, 1, 0) // never has room
	fakeClient(h, 2, 0)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			h.GetConnectedUserCount()
			h.IsUserConnected(1)
		}
	}()
	h.BroadcastCreditsGiven()
	h.NotifyVoteReceived(2, &VotePayload{VoteID: 1})
	wg.Wait()
	barrier(h)
	if h.GetConnectedUserCount() != 0 {
		t.Fatalf("slow clients still registered: %d", h.GetConnectedUserCount())
	}
}

// Closing one tab of a user leaves the other tab connected and reachable.
func TestTwoConnectionsOfOneUser(t *testing.T) {
	for _, closeFirst := range []bool{true, false} {
		h := startHub(t)
		older := fakeClient(h, 7, 4)
		newer := fakeClient(h, 7, 4)
		closing, staying := newer, older
		if closeFirst {
			closing, staying = older, newer
		}

		h.unregister <- closing
		barrier(h)
		if !h.IsUserConnected(7) || h.GetConnectedUserCount() != 1 {
			t.Fatalf("closeFirst=%v: connected=%v count=%d", closeFirst, h.IsUserConnected(7), h.GetConnectedUserCount())
		}
		h.NotifyVoteReceived(7, &VotePayload{VoteID: 1})
		if m := receive(t, staying); m.Type != MessageTypeVoteReceived {
			t.Fatalf("closeFirst=%v: remaining tab got %s", closeFirst, m.Type)
		}

		h.unregister <- staying
		barrier(h)
		if h.IsUserConnected(7) || h.GetConnectedUserCount() != 0 {
			t.Fatalf("closeFirst=%v: user still connected after closing both", closeFirst)
		}
	}
}

// A targeted message reaches every open tab of the user.
func TestNotifyReachesAllTabs(t *testing.T) {
	h := startHub(t)
	a := fakeClient(h, 7, 4)
	b := fakeClient(h, 7, 4)
	other := fakeClient(h, 8, 4)
	h.NotifyVoteReceived(7, &VotePayload{VoteID: 1})
	receive(t, a)
	receive(t, b)
	barrier(h)
	expectNothing(t, other)
}
