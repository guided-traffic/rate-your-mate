package websocket

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestMain(m *testing.M) {
	log.SetOutput(io.Discard)
	os.Exit(m.Run())
}

func startHub(t *testing.T) *Hub {
	t.Helper()
	h := NewHub()
	go h.Run()
	return h
}

// fakeClient is a hub client without a network connection; the test reads
// its send channel directly.
func fakeClient(h *Hub, userID uint64, buffer int) *Client {
	c := &Client{hub: h, send: make(chan []byte, buffer), userID: userID, username: "u"}
	h.register <- c
	return c
}

func receive(t *testing.T, c *Client) Message {
	t.Helper()
	select {
	case data, ok := <-c.send:
		if !ok {
			t.Fatalf("send channel of user %d closed", c.userID)
		}
		var m Message
		if err := json.Unmarshal(data, &m); err != nil {
			t.Fatalf("bad message %q: %v", data, err)
		}
		return m
	case <-time.After(5 * time.Second):
		t.Fatalf("user %d received nothing", c.userID)
	}
	return Message{}
}

func expectNothing(t *testing.T, c *Client) {
	t.Helper()
	select {
	case data, ok := <-c.send:
		if ok {
			t.Fatalf("user %d unexpectedly received %s", c.userID, data)
		}
	default:
	}
}

// barrier returns once the hub goroutine has finished everything sent to it
// before: it handles one request at a time, so a processed request means all
// earlier ones are done. The probe client is removed again.
func barrier(h *Hub) {
	probe := &Client{hub: h, send: make(chan []byte), userID: 1 << 62}
	h.register <- probe
	h.unregister <- probe
	<-probe.send // closed once the unregister has been applied
}

func TestRegisterAndUnregister(t *testing.T) {
	h := startHub(t)
	a := fakeClient(h, 1, 4)
	b := fakeClient(h, 2, 4)
	barrier(h)

	if n := h.GetConnectedUserCount(); n != 2 {
		t.Fatalf("connected = %d, want 2", n)
	}
	if !h.IsUserConnected(1) || !h.IsUserConnected(2) || h.IsUserConnected(3) {
		t.Fatal("IsUserConnected wrong after register")
	}

	h.unregister <- a
	barrier(h)
	if h.IsUserConnected(1) || !h.IsUserConnected(2) {
		t.Fatal("IsUserConnected wrong after unregister")
	}
	if _, ok := <-a.send; ok {
		t.Fatal("send channel of unregistered client still open")
	}

	// A second unregister of the same client must not close the channel again.
	h.unregister <- a
	barrier(h)
	if !h.IsUserConnected(2) {
		t.Fatal("other client lost")
	}
	expectNothing(t, b)
}

func TestBroadcastsReachEveryClient(t *testing.T) {
	countdown := "2026-12-24T18:00:00Z"
	cases := []struct {
		name    string
		send    func(h *Hub)
		msgType MessageType
		payload string
	}{
		{"vote", func(h *Hub) {
			h.BroadcastVote(&VotePayload{VoteID: 7, FromUserID: 1, ToUserID: 2, AchievementID: "toxic", IsSecret: true, Points: 2})
		}, MessageTypeNewVote, `{"vote_id":7,"from_user_id":1,"from_username":"","from_avatar":"","to_user_id":2,"to_username":"","to_avatar":"","achievement_id":"toxic","achievement_name":"","is_positive":false,"is_secret":true,"created_at":"","points":2}`},
		{"vote invalidation", func(h *Hub) { h.BroadcastVoteInvalidation(7, true) },
			MessageTypeVoteInvalidation, `{"is_invalidated":true,"vote_id":7}`},
		{"settings", func(h *Hub) {
			h.BroadcastSettingsUpdate(&SettingsPayload{CreditIntervalMinutes: 5, CreditMax: 9, VotingPaused: true, VoteVisibilityMode: "all_public", CountdownTarget: &countdown})
		}, MessageTypeSettingsUpdate, `{"credit_interval_minutes":5,"credit_max":9,"voting_paused":true,"voting_start":null,"voting_end":null,"vote_visibility_mode":"all_public","negative_voting_disabled":false,"countdown_target":"2026-12-24T18:00:00Z"}`},
		{"credits reset", func(h *Hub) { h.BroadcastCreditsReset() },
			MessageTypeCreditsReset, `{"message":"Alle Credits wurden zurückgesetzt"}`},
		{"credits given", func(h *Hub) { h.BroadcastCreditsGiven() },
			MessageTypeCreditsGiven, `{"message":"Du hast 1 Credit erhalten"}`},
		{"votes reset", func(h *Hub) { h.BroadcastVotesReset() },
			MessageTypeVotesReset, `{"message":"Alle Votes wurden gelöscht"}`},
		{"chat", func(h *Hub) {
			h.BroadcastChatMessage(&ChatMessagePayload{ID: 3, UserID: 1, Username: "alice", Message: "hi", Achievements: []string{}})
		}, MessageTypeChatMessage, `{"id":3,"user_id":1,"username":"alice","steam_id":"","avatar_small":"","message":"hi","achievements":[],"created_at":""}`},
		{"new king", func(h *Hub) { h.BroadcastNewKing(2, "bob", "a.jpg") },
			MessageTypeNewKing, `{"user_id":2,"username":"bob","avatar":"a.jpg"}`},
		{"sync progress", func(h *Hub) {
			h.BroadcastGamesSyncProgress(&GamesSyncProgressPayload{Phase: "fetching_categories", CurrentGame: "CS2", ProcessedCount: 1, TotalCount: 4, Percentage: 25})
		}, MessageTypeGamesSyncProgress, `{"phase":"fetching_categories","current_game":"CS2","processed_count":1,"total_count":4,"percentage":25}`},
		{"sync complete", func(h *Hub) { h.BroadcastGamesSyncComplete(12) },
			MessageTypeGamesSyncComplete, `{"message":"Spielebibliothek aktualisiert","total_games":12}`},
		{"user kicked", func(h *Hub) { h.BroadcastUserKicked(4, "carol") },
			MessageTypeUserKicked, `{"user_id":4,"username":"carol"}`},
		{"user banned", func(h *Hub) { h.BroadcastUserBanned(4, "carol") },
			MessageTypeUserBanned, `{"user_id":4,"username":"carol"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := startHub(t)
			clients := []*Client{fakeClient(h, 1, 4), fakeClient(h, 2, 4), fakeClient(h, 3, 4)}
			tc.send(h)
			for _, c := range clients {
				m := receive(t, c)
				if m.Type != tc.msgType {
					t.Fatalf("type = %s, want %s", m.Type, tc.msgType)
				}
				payload, err := json.Marshal(m.Payload)
				if err != nil {
					t.Fatal(err)
				}
				if !jsonEqual(t, payload, []byte(tc.payload)) {
					t.Fatalf("payload = %s\nwant      %s", payload, tc.payload)
				}
			}
		})
	}
}

func jsonEqual(t *testing.T, a, b []byte) bool {
	t.Helper()
	var x, y any
	if err := json.Unmarshal(a, &x); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &y); err != nil {
		t.Fatal(err)
	}
	xa, _ := json.Marshal(x)
	ya, _ := json.Marshal(y)
	return string(xa) == string(ya)
}

func TestNotifyVoteReceivedOnlyReachesTarget(t *testing.T) {
	h := startHub(t)
	target := fakeClient(h, 2, 4)
	other := fakeClient(h, 3, 4)

	h.NotifyVoteReceived(2, &VotePayload{VoteID: 9, ToUserID: 2})
	m := receive(t, target)
	if m.Type != MessageTypeVoteReceived {
		t.Fatalf("type = %s", m.Type)
	}
	// Sending to a user without a connection is a no-op.
	h.NotifyVoteReceived(99, &VotePayload{VoteID: 10})
	barrier(h)
	expectNothing(t, other)
	expectNothing(t, target)
}

// A client whose buffer is full is dropped so it cannot block everybody else.
func TestSlowClientIsDropped(t *testing.T) {
	h := startHub(t)
	slow := fakeClient(h, 1, 1)
	fast := fakeClient(h, 2, 4)

	h.BroadcastCreditsGiven() // fills the slow client's buffer
	h.BroadcastCreditsReset() // no room left: slow client is dropped
	barrier(h)

	if h.IsUserConnected(1) || !h.IsUserConnected(2) {
		t.Fatal("slow client still registered or fast client dropped")
	}
	if m := receive(t, slow); m.Type != MessageTypeCreditsGiven {
		t.Fatalf("slow client first message = %s", m.Type)
	}
	if _, ok := <-slow.send; ok {
		t.Fatal("slow client's channel not closed")
	}
	if receive(t, fast).Type != MessageTypeCreditsGiven || receive(t, fast).Type != MessageTypeCreditsReset {
		t.Fatal("fast client missed a message")
	}

	// Its later unregister (from readPump) must not close the channel twice.
	h.unregister <- slow
	barrier(h)
}

func TestServeWsDeliversAndUnregisters(t *testing.T) {
	h := startHub(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ServeWs(h, w, r, 5, "76561198000000005", "eve")
	}))
	defer srv.Close()

	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return h.IsUserConnected(5) })

	h.BroadcastNewKing(5, "eve", "")
	h.BroadcastVotesReset()
	for _, want := range []MessageType{MessageTypeNewKing, MessageTypeVotesReset} {
		if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
			t.Fatal(err)
		}
		kind, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatal(err)
		}
		var m Message
		if kind != websocket.TextMessage || json.Unmarshal(data, &m) != nil || m.Type != want {
			t.Fatalf("frame kind %d, data %s; want one %s message per frame", kind, data, want)
		}
	}

	conn.Close()
	waitFor(t, func() bool { return !h.IsUserConnected(5) })
}

func TestServeWsRejectsPlainHTTP(t *testing.T) {
	h := startHub(t)
	w := httptest.NewRecorder()
	ServeWs(h, w, httptest.NewRequest(http.MethodGet, "/ws", nil), 5, "s", "eve")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 for a request without upgrade", w.Code)
	}
	barrier(h)
	if h.GetConnectedUserCount() != 0 {
		t.Fatal("failed upgrade registered a client")
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not reached")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
