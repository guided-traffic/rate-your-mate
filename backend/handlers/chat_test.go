package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/guided-traffic/rate-your-mate/backend/database"
	"github.com/guided-traffic/rate-your-mate/backend/models"
	"github.com/guided-traffic/rate-your-mate/backend/websocket"
)

type chatList struct {
	Messages []models.ChatMessageWithUser `json:"messages"`
}

func TestCreateChatMessageSnapshotsBadges(t *testing.T) {
	e := newEnv(t)
	alice := e.user(aliceSteamID, "alice", 0)
	bob := e.user(bobSteamID, "bob", 0)
	carol := e.user(carolSteamID, "carol", 0)
	mustVote(t, e, alice, bob, "pro-player", false)
	mustVote(t, e, carol, bob, "pro-player", false)
	mustVote(t, e, alice, bob, "toxic", true)
	ws := e.connectWS(alice)

	w := e.do(http.MethodPost, "/api/v1/chat", e.token(bob), map[string]any{"message": "  gg wp  "})
	wantStatus(t, w, http.StatusCreated)
	msg := decode[struct {
		Message models.ChatMessageWithUser `json:"message"`
	}](t, w).Message

	if msg.Message != "gg wp" {
		t.Fatalf("message = %q, want it trimmed", msg.Message)
	}
	if msg.User.ID != bob.ID || msg.User.Username != "bob" || msg.User.SteamID != bobSteamID {
		t.Fatalf("author = %+v", msg.User)
	}
	badges := map[string]int{}
	for _, b := range msg.Achievements {
		badges[b.ID] = b.Count
	}
	if len(badges) != 2 || badges["pro-player"] != 2 || badges["toxic"] != 1 {
		t.Fatalf("badges = %+v", msg.Achievements)
	}

	var p struct {
		ID           uint64                    `json:"id"`
		UserID       uint64                    `json:"user_id"`
		Username     string                    `json:"username"`
		SteamID      string                    `json:"steam_id"`
		AvatarSmall  string                    `json:"avatar_small"`
		Message      string                    `json:"message"`
		Achievements []models.AchievementBadge `json:"achievements"`
	}
	if err := json.Unmarshal(ws.next(string(websocket.MessageTypeChatMessage)).Payload, &p); err != nil {
		t.Fatal(err)
	}
	if p.ID != msg.ID || p.UserID != bob.ID || p.Username != "bob" || p.SteamID != bobSteamID ||
		p.AvatarSmall != bob.AvatarSmall || p.Message != "gg wp" || len(p.Achievements) != 2 {
		t.Fatalf("broadcast = %+v", p)
	}

	// Badges are a snapshot: votes received later do not change old messages.
	mustVote(t, e, carol, bob, "teamplayer", false)
	list := decode[chatList](t, e.do(http.MethodGet, "/api/v1/chat", e.token(alice), nil))
	if len(list.Messages) != 1 || len(list.Messages[0].Achievements) != 2 {
		t.Fatalf("stored message changed: %+v", list.Messages)
	}
}

func TestCreateChatMessageRejects(t *testing.T) {
	cases := []struct {
		name  string
		token bool
		body  any
		code  int
	}{
		{"no token", false, map[string]any{"message": "hi"}, http.StatusUnauthorized},
		{"missing message", true, map[string]any{}, http.StatusBadRequest},
		{"empty message", true, map[string]any{"message": ""}, http.StatusBadRequest},
		{"whitespace only", true, map[string]any{"message": " \t\n "}, http.StatusBadRequest},
		{"longer than 500 characters", true, map[string]any{"message": strings.Repeat("a", 501)}, http.StatusBadRequest},
		{"malformed JSON", true, `{"message":`, http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			alice := e.user(aliceSteamID, "alice", 0)
			tok := ""
			if tc.token {
				tok = e.token(alice)
			}
			wantStatus(t, e.do(http.MethodPost, "/api/v1/chat", tok, tc.body), tc.code)
			if msgs, err := e.chats.GetRecent(10); err != nil || len(msgs) != 0 {
				t.Fatalf("stored messages = %d, %v; want none", len(msgs), err)
			}
		})
	}
}

func TestCreateChatMessageAcceptsExactly500(t *testing.T) {
	e := newEnv(t)
	alice := e.user(aliceSteamID, "alice", 0)
	text := strings.Repeat("a", 500)
	w := e.do(http.MethodPost, "/api/v1/chat", e.token(alice), map[string]any{"message": text})
	wantStatus(t, w, http.StatusCreated)
	msg := decode[struct {
		Message models.ChatMessageWithUser `json:"message"`
	}](t, w).Message
	if msg.Message != text {
		t.Fatalf("stored %d bytes, want the full 500", len(msg.Message))
	}
}

func TestGetChatMessagesOrderAndLimit(t *testing.T) {
	e := newEnv(t)
	alice := e.user(aliceSteamID, "alice", 0)
	base := time.Now().Add(-2 * time.Hour)
	for i := 0; i < 60; i++ {
		// Distinct timestamps: CURRENT_TIMESTAMP has one-second resolution.
		if _, err := database.DB.Exec(`INSERT INTO chat_messages (user_id, message, achievements, created_at) VALUES (?, ?, '[]', ?)`,
			alice.ID, fmt.Sprintf("m%02d", i), base.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	tok := e.token(alice)

	cases := []struct {
		query string
		want  int
	}{
		{"", 50},
		{"?limit=5", 5},
		{"?limit=100", 60},
		{"?limit=0", 50},
		{"?limit=101", 50},
		{"?limit=-3", 50},
		{"?limit=ten", 50},
	}
	for _, tc := range cases {
		t.Run("limit"+tc.query, func(t *testing.T) {
			w := e.do(http.MethodGet, "/api/v1/chat"+tc.query, tok, nil)
			wantStatus(t, w, http.StatusOK)
			msgs := decode[chatList](t, w).Messages
			if len(msgs) != tc.want {
				t.Fatalf("got %d messages, want %d", len(msgs), tc.want)
			}
			// The newest messages are returned, oldest of them first.
			if last := msgs[len(msgs)-1].Message; last != "m59" {
				t.Fatalf("last message = %s, want m59", last)
			}
			if first, want := msgs[0].Message, fmt.Sprintf("m%02d", 60-tc.want); first != want {
				t.Fatalf("first message = %s, want %s", first, want)
			}
		})
	}
}
