package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/guided-traffic/rate-your-mate/backend/auth"
	"github.com/guided-traffic/rate-your-mate/backend/config"
	"github.com/guided-traffic/rate-your-mate/backend/middleware"
	"github.com/guided-traffic/rate-your-mate/backend/models"
	"github.com/guided-traffic/rate-your-mate/backend/websocket"
)

// A Steam response issued for another site must not log anybody in here,
// whatever forwarding headers the request carries.
func TestSteamCallbackIgnoresForwardedHeaders(t *testing.T) {
	e := newEnv(t)
	stubSteamOpenID(t)
	q := assertion(t, aliceSteamID, "https://evil.example"+callbackPath)

	w := e.doWith(http.MethodGet, callbackPath+"?"+q.Encode(), "", nil, map[string]string{
		"X-Forwarded-Host":  "evil.example",
		"X-Forwarded-Proto": "https",
	})
	wantStatus(t, w, http.StatusTemporaryRedirect)
	loc := w.Header().Get("Location")
	if strings.Contains(loc, "token=") || !strings.Contains(loc, "error=Steam+authentication+failed") {
		t.Fatalf("forged forwarding headers were trusted: %s", loc)
	}
	if u, _ := e.users.GetBySteamID(aliceSteamID); u != nil {
		t.Fatalf("user created: %+v", u)
	}
}

// Behind the ingress the request reaches the pod on an internal address; the
// verification URL comes from BACKEND_URL, the same value Steam was given as
// return_to by SteamLogin.
func TestSteamCallbackBehindProxy(t *testing.T) {
	e := newEnv(t)
	stubSteamOpenID(t)
	q := assertion(t, aliceSteamID, backendURL+callbackPath)

	req := httptest.NewRequest(http.MethodGet, "http://10.0.0.5:8080"+callbackPath+"?"+q.Encode(), nil)
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	wantStatus(t, w, http.StatusTemporaryRedirect)
	if loc := w.Header().Get("Location"); !strings.Contains(loc, "token=") {
		t.Fatalf("login behind proxy failed: %s", loc)
	}
}

// A vote rejected for its comment must not cost anything.
func TestCreateVoteLongCommentCostsNothing(t *testing.T) {
	e := newEnv(t)
	alice := e.user(aliceSteamID, "alice", 5)
	bob := e.user(bobSteamID, "bob", 0)

	w := e.do(http.MethodPost, "/api/v1/votes", e.token(alice), voteBody(bob.ID, "pro-player", "points", 2, "comment", strings.Repeat("x", 161)))
	wantStatus(t, w, http.StatusBadRequest)
	if got := errorOf(t, w); got != "Comment must be at most 160 characters" {
		t.Fatalf("error = %q", got)
	}
	if got := e.reloadUser(alice.ID).Credits; got != 5 {
		t.Fatalf("credits = %d after rejected vote, want 5", got)
	}
	if n, _ := e.votes.GetTotalVoteCount(); n != 0 {
		t.Fatalf("votes = %d", n)
	}
}

// The comment limit counts characters, not UTF-8 bytes.
func TestCreateVoteCommentLimitCountsCharacters(t *testing.T) {
	e := newEnv(t)
	alice := e.user(aliceSteamID, "alice", 5)
	bob := e.user(bobSteamID, "bob", 0)

	ok := strings.Repeat("ä", 160)
	w := e.do(http.MethodPost, "/api/v1/votes", e.token(alice), voteBody(bob.ID, "pro-player", "comment", ok))
	wantStatus(t, w, http.StatusCreated)
	if v := decode[voteResponse](t, w).Vote; v.Comment == nil || *v.Comment != ok {
		t.Fatalf("comment = %v", v.Comment)
	}

	w = e.do(http.MethodPost, "/api/v1/votes", e.token(alice), voteBody(bob.ID, "pro-player", "comment", ok+"ä"))
	wantStatus(t, w, http.StatusBadRequest)
	if got := e.reloadUser(alice.ID).Credits; got != 4 {
		t.Fatalf("credits = %d, want 4 (one accepted vote)", got)
	}
}

// A token of a kicked user is refused before any handler runs.
func TestCreateVoteByDeletedUserIsUnauthorized(t *testing.T) {
	e := newEnv(t)
	alice := e.user(aliceSteamID, "alice", 5)
	bob := e.user(bobSteamID, "bob", 0)
	tok := e.token(alice)
	if err := e.users.DeleteByID(alice.ID); err != nil {
		t.Fatal(err)
	}

	w := e.do(http.MethodPost, "/api/v1/votes", tok, voteBody(bob.ID, "pro-player"))
	wantStatus(t, w, http.StatusUnauthorized)
	if n, _ := e.votes.GetTotalVoteCount(); n != 0 {
		t.Fatalf("votes = %d", n)
	}
}

// The vote handler itself copes with claims for a user that does not exist.
func TestVoteHandlerRejectsUnknownVoter(t *testing.T) {
	e := newEnv(t)
	bob := e.user(bobSteamID, "bob", 0)
	h := NewVoteHandler(e.votes, e.users, e.credits, e.hub, e.cfg)

	body, _ := json.Marshal(voteBody(bob.ID, "pro-player"))
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/votes", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set(middleware.ContextKeyClaims, &auth.Claims{UserID: 999, SteamID: aliceSteamID, Username: "ghost"})

	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("handler panicked: %v", r)
			}
		}()
		h.Create(c)
	}()
	wantStatus(t, w, http.StatusUnauthorized)
}

// A ban by an admin revokes the user's existing tokens, for the API and the
// WebSocket.
func TestAdminBanRevokesExistingToken(t *testing.T) {
	e := newEnv(t)
	admin := e.user(adminSteamID, "admin", 0)
	alice := e.user(aliceSteamID, "alice", 0)
	tok := e.token(alice)
	wantStatus(t, e.do(http.MethodGet, "/api/v1/users", tok, nil), http.StatusOK)

	wantStatus(t, e.do(http.MethodPost, fmt.Sprintf("/api/v1/admin/users/%d/ban", alice.ID), e.token(admin), nil), http.StatusOK)

	for _, p := range []string{"/api/v1/users", "/api/v1/votes", "/api/v1/chat", "/api/v1/leaderboard", "/api/v1/auth/me", "/api/v1/ws/status"} {
		if w := e.do(http.MethodGet, p, tok, nil); w.Code != http.StatusUnauthorized {
			t.Errorf("GET %s with a banned user's token: status %d, want 401", p, w.Code)
		}
	}
	if w := e.do(http.MethodGet, "/api/v1/ws?token="+tok, "", nil); w.Code != http.StatusUnauthorized {
		t.Errorf("WebSocket with a banned user's token: status %d, want 401", w.Code)
	}
}

// A ban recorded for a Steam ID also blocks a user row that still exists, e.g.
// one created again before the ban was noticed.
func TestBanListBlocksExistingUser(t *testing.T) {
	e := newEnv(t)
	alice := e.user(aliceSteamID, "alice", 0)
	if err := e.users.BanUser(aliceSteamID, "alice", "", adminSteamID); err != nil {
		t.Fatal(err)
	}
	wantStatus(t, e.do(http.MethodGet, "/api/v1/users", e.token(alice), nil), http.StatusUnauthorized)
}

// A kick ends the old session; logging in again works.
func TestKickRevokesTokenButAllowsNewLogin(t *testing.T) {
	e := newEnv(t)
	admin := e.user(adminSteamID, "admin", 0)
	alice := e.user(aliceSteamID, "alice", 0)
	old := e.token(alice)

	wantStatus(t, e.do(http.MethodPost, fmt.Sprintf("/api/v1/admin/users/%d/kick", alice.ID), e.token(admin), nil), http.StatusOK)
	wantStatus(t, e.do(http.MethodGet, "/api/v1/users", old, nil), http.StatusUnauthorized)

	again := e.user(aliceSteamID, "alice", 0)
	wantStatus(t, e.do(http.MethodGet, "/api/v1/users", e.token(again), nil), http.StatusOK)
	// The old token names the old user ID and stays dead.
	wantStatus(t, e.do(http.MethodGet, "/api/v1/users", old, nil), http.StatusUnauthorized)
}

const adminPasswordHeader = "X-Admin-Password"

// With ADMIN_PASSWORD set, admin routes need the password on every request,
// not just in the frontend's password gate.
func TestAdminPasswordEnforcedServerSide(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.AdminPassword = "s3cret" })
	admin := e.user(adminSteamID, "admin", 0)
	e.user(bobSteamID, "bob", 3)
	tok := e.token(admin)

	for _, r := range adminRoutes {
		if strings.HasSuffix(r.path, "/password-required") || strings.HasSuffix(r.path, "/verify-password") {
			continue
		}
		for _, hdr := range []map[string]string{nil, {adminPasswordHeader: "wrong"}, {adminPasswordHeader: "S3CRET"}, {adminPasswordHeader: ""}} {
			w := e.doWith(r.method, r.path, tok, map[string]any{"voting_paused": true}, hdr)
			if w.Code != http.StatusForbidden {
				t.Fatalf("%s %s with %v: status %d, want 403", r.method, r.path, hdr, w.Code)
			}
			if got := errorOf(t, w); got != "Admin password required" {
				t.Fatalf("%s %s: error = %q", r.method, r.path, got)
			}
		}
	}
	if s := decode[GetSettingsResponse](t, e.doWith(http.MethodGet, "/api/v1/admin/settings", tok, nil, map[string]string{adminPasswordHeader: "s3cret"})); s.VotingPaused {
		t.Fatal("settings changed without the admin password")
	}
	if u, _ := e.users.GetBySteamID(bobSteamID); u == nil || u.Credits != 3 {
		t.Fatalf("bob changed without the admin password: %+v", u)
	}

	// The gate itself stays reachable without the password.
	wantStatus(t, e.do(http.MethodGet, "/api/v1/admin/password-required", tok, nil), http.StatusOK)
	wantStatus(t, e.do(http.MethodPost, "/api/v1/admin/verify-password", tok, map[string]any{"password": "s3cret"}), http.StatusOK)

	w := e.doWith(http.MethodPut, "/api/v1/admin/settings", tok, map[string]any{"voting_paused": true}, map[string]string{adminPasswordHeader: "s3cret"})
	wantStatus(t, w, http.StatusOK)
	if !decode[GetSettingsResponse](t, w).VotingPaused {
		t.Fatal("update with the admin password not applied")
	}
	// The password does not replace admin rights.
	alice := e.user(aliceSteamID, "alice", 0)
	wantStatus(t, e.doWith(http.MethodGet, "/api/v1/admin/settings", e.token(alice), nil, map[string]string{adminPasswordHeader: "s3cret"}), http.StatusForbidden)
}

// Without ADMIN_PASSWORD the header is not needed.
func TestAdminRoutesWithoutConfiguredPassword(t *testing.T) {
	e := newEnv(t)
	tok := e.token(e.user(adminSteamID, "admin", 0))
	wantStatus(t, e.do(http.MethodGet, "/api/v1/admin/settings", tok, nil), http.StatusOK)
	wantStatus(t, e.doWith(http.MethodGet, "/api/v1/admin/settings", tok, nil, map[string]string{adminPasswordHeader: "anything"}), http.StatusOK)
}

// A request with one invalid field changes nothing; the next valid update is
// the first one broadcast.
func TestUpdateSettingsIsAllOrNothing(t *testing.T) {
	e := newEnv(t)
	admin := e.user(adminSteamID, "admin", 0)
	tok := e.token(admin)
	ws := e.connectWS(admin)

	w := e.do(http.MethodPut, "/api/v1/admin/settings", tok, map[string]any{
		"credit_interval_minutes": 5,
		"voting_paused":           true,
		"vote_visibility_mode":    "all_public",
		"credit_max":              0,
	})
	wantStatus(t, w, http.StatusBadRequest)

	s := decode[GetSettingsResponse](t, e.do(http.MethodGet, "/api/v1/admin/settings", tok, nil))
	if s.CreditIntervalMinutes != 10 || s.VotingPaused || s.VoteVisibilityMode != "user_choice" || s.CreditMax != 10 {
		t.Fatalf("rejected request was partly applied: %+v", s)
	}

	wantStatus(t, e.do(http.MethodPut, "/api/v1/admin/settings", tok, map[string]any{"credit_max": 20}), http.StatusOK)
	var p websocket.SettingsPayload
	if err := json.Unmarshal(ws.next(string(websocket.MessageTypeSettingsUpdate)).Payload, &p); err != nil {
		t.Fatal(err)
	}
	if p.CreditMax != 20 || p.CreditIntervalMinutes != 10 || p.VotingPaused {
		t.Fatalf("first broadcast = %+v, want only the valid update", p)
	}
}

// Requests that read the runtime settings run concurrently with admin
// updates. Run with -race.
func TestRuntimeSettingsConcurrentAccess(t *testing.T) {
	e := newEnv(t)
	admin := e.user(adminSteamID, "admin", 0)
	alice := e.user(aliceSteamID, "alice", 100)
	bob := e.user(bobSteamID, "bob", 0)
	adminTok, aliceTok := e.token(admin), e.token(alice)

	send := func(method, path, token string, body any) int {
		var data []byte
		if body != nil {
			data, _ = json.Marshal(body)
		}
		req := httptest.NewRequest(method, backendURL+path, bytes.NewReader(data))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		e.router.ServeHTTP(w, req)
		return w.Code
	}

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(2)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				mode := []string{"user_choice", "all_secret", "all_public"}[(i+j)%3]
				if code := send(http.MethodPut, "/api/v1/admin/settings", adminTok, map[string]any{
					"voting_paused": j%2 == 0, "vote_visibility_mode": mode, "credit_max": 50 + j,
				}); code != http.StatusOK {
					t.Errorf("update: status %d", code)
				}
			}
		}(i)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				send(http.MethodGet, "/api/v1/voting-status", aliceTok, nil)
				send(http.MethodGet, "/api/v1/auth/me", aliceTok, nil)
				send(http.MethodGet, "/api/v1/votes", aliceTok, nil)
				send(http.MethodGet, "/api/v1/ranking/me", aliceTok, nil)
				send(http.MethodPost, "/api/v1/votes", aliceTok, voteBody(bob.ID, "pro-player"))
			}
		}()
	}
	wg.Wait()
}

// Messages are limited in characters; multi-byte text is stored intact.
func TestChatKeepsMultibyteMessages(t *testing.T) {
	e := newEnv(t)
	alice := e.user(aliceSteamID, "alice", 0)
	for _, text := range []string{strings.Repeat("€", 200), strings.Repeat("€", 500), strings.Repeat("ä", 499) + "😀"} {
		w := e.do(http.MethodPost, "/api/v1/chat", e.token(alice), map[string]any{"message": text})
		wantStatus(t, w, http.StatusCreated)
		got := decode[struct {
			Message models.ChatMessageWithUser `json:"message"`
		}](t, w).Message.Message
		if got != text {
			t.Fatalf("stored %d runes / %d bytes, want the full %d bytes", len([]rune(got)), len(got), len(text))
		}
	}
}

// A message from a user without received votes carries an empty badge list,
// in the response, the broadcast and the history; so do rows stored as null.
func TestChatAchievementsNeverNull(t *testing.T) {
	e := newEnv(t)
	alice := e.user(aliceSteamID, "alice", 0)
	ws := e.connectWS(alice)

	w := e.do(http.MethodPost, "/api/v1/chat", e.token(alice), map[string]any{"message": "hi"})
	wantStatus(t, w, http.StatusCreated)
	if !strings.Contains(w.Body.String(), `"achievements":[]`) {
		t.Fatalf("create response = %s", w.Body)
	}
	if msg := ws.next(string(websocket.MessageTypeChatMessage)); !strings.Contains(string(msg.Payload), `"achievements":[]`) {
		t.Fatalf("broadcast = %s", msg.Payload)
	}

	// Messages stored before the fix hold the JSON literal null.
	if err := e.chats.Create(&models.ChatMessage{UserID: alice.ID, Message: "legacy", Achievements: "null"}); err != nil {
		t.Fatal(err)
	}
	body := e.do(http.MethodGet, "/api/v1/chat", e.token(alice), nil).Body.String()
	if strings.Contains(body, `"achievements":null`) || strings.Count(body, `"achievements":[]`) != 2 {
		t.Fatalf("history = %s", body)
	}
}
