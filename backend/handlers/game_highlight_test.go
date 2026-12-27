package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"testing"

	"github.com/guided-traffic/rate-your-mate/backend/config"
	"github.com/guided-traffic/rate-your-mate/backend/websocket"
)

func highlightPath(appID any) string {
	return fmt.Sprintf("/api/v1/admin/games/%v/highlight", appID)
}

type highlights struct {
	AppIDs []int `json:"highlighted_app_ids"`
}

func (e *testEnv) highlighted(token string) []int {
	e.t.Helper()
	w := e.do(http.MethodGet, "/api/v1/games", token, nil)
	wantStatus(e.t, w, http.StatusOK)
	return decode[highlights](e.t, w).AppIDs
}

func TestSetHighlight(t *testing.T) {
	e := newEnv(t)
	admin := e.token(e.user(adminSteamID, "admin", 0))
	alice := e.user(aliceSteamID, "alice", 0)
	e.cacheGame(730, "Counter-Strike 2", "Multi-player")
	e.cacheGame(440, "Team Fortress 2", "Multi-player")
	ws := e.connectWS(alice)

	if got := e.highlighted(e.token(alice)); got == nil || len(got) != 0 {
		t.Fatalf("initially highlighted = %#v, want empty list", got)
	}

	steps := []struct {
		appID int
		on    bool
		want  []int
	}{
		{730, true, []int{730}},
		{440, true, []int{440, 730}},
		{440, true, []int{440, 730}},
		{730, false, []int{440}},
		{440, false, []int{}},
	}
	for _, s := range steps {
		w := e.do(http.MethodPut, highlightPath(s.appID), admin, map[string]bool{"highlighted": s.on})
		wantStatus(t, w, http.StatusOK)
		if got := decode[highlights](t, w).AppIDs; !slices.Equal(got, s.want) {
			t.Fatalf("%+v: response = %v", s, got)
		}
		// Every player gets the full list, and an empty one as [], not null.
		var p highlights
		if err := json.Unmarshal(ws.next(string(websocket.MessageTypeGamesHighlight)).Payload, &p); err != nil {
			t.Fatal(err)
		}
		if p.AppIDs == nil || !slices.Equal(p.AppIDs, s.want) {
			t.Fatalf("%+v: broadcast = %#v", s, p.AppIDs)
		}
		if got := e.highlighted(e.token(alice)); !slices.Equal(got, s.want) {
			t.Fatalf("%+v: GET /games = %v", s, got)
		}
	}
}

func TestSetHighlightRejects(t *testing.T) {
	e := newEnv(t)
	admin := e.token(e.user(adminSteamID, "admin", 0))
	alice := e.token(e.user(aliceSteamID, "alice", 0))
	e.cacheGame(730, "Counter-Strike 2", "Multi-player")
	on := map[string]bool{"highlighted": true}

	for _, tc := range []struct {
		name, token string
		appID       any
		body        any
		want        int
	}{
		{"no login", "", 730, on, http.StatusUnauthorized},
		{"player", alice, 730, on, http.StatusForbidden},
		{"not a number", admin, "abc", on, http.StatusBadRequest},
		{"zero", admin, 0, on, http.StatusBadRequest},
		{"missing field", admin, 730, "{}", http.StatusBadRequest},
		{"unknown game", admin, 12345, on, http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantStatus(t, e.do(http.MethodPut, highlightPath(tc.appID), tc.token, tc.body), tc.want)
		})
	}
	if got := e.highlighted(admin); len(got) != 0 {
		t.Fatalf("rejected requests highlighted %v", got)
	}
	// Removing works for a game that is not (or no longer) in the cache.
	wantStatus(t, e.do(http.MethodPut, highlightPath(12345), admin, map[string]bool{"highlighted": false}), http.StatusOK)
}

// Highlighting needs an admin, but never the admin password.
func TestSetHighlightWorksWithoutAdminPassword(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.AdminPassword = "s3cret" })
	admin := e.token(e.user(adminSteamID, "admin", 0))
	alice := e.token(e.user(aliceSteamID, "alice", 0))
	e.cacheGame(730, "Counter-Strike 2", "Multi-player")
	on := map[string]bool{"highlighted": true}

	wantStatus(t, e.do(http.MethodPut, highlightPath(730), alice, on), http.StatusForbidden)
	wantStatus(t, e.do(http.MethodPut, highlightPath(730), admin, on), http.StatusOK)
	if got := e.highlighted(alice); !slices.Equal(got, []int{730}) {
		t.Fatalf("highlighted = %v", got)
	}
}

// The last broadcast must be the stored state, whatever order concurrent
// admins' requests are handled in.
func TestSetHighlightConcurrent(t *testing.T) {
	e := newEnv(t)
	adminUser := e.user(adminSteamID, "admin", 0)
	admin := e.token(adminUser)
	const n = 8
	for i := 1; i <= n; i++ {
		e.cacheGame(i, fmt.Sprintf("Game %d", i), "Multi-player")
	}
	ws := e.connectWS(adminUser)

	var wg sync.WaitGroup
	for i := 1; i <= n; i++ {
		wg.Go(func() {
			if w := e.do(http.MethodPut, highlightPath(i), admin, map[string]bool{"highlighted": true}); w.Code != http.StatusOK {
				t.Errorf("game %d: status %d: %s", i, w.Code, w.Body)
			}
		})
	}
	wg.Wait()

	for i := 1; i <= n; i++ {
		var p highlights
		if err := json.Unmarshal(ws.next(string(websocket.MessageTypeGamesHighlight)).Payload, &p); err != nil {
			t.Fatal(err)
		}
		if len(p.AppIDs) != i {
			t.Fatalf("broadcast %d lists %v", i, p.AppIDs)
		}
	}
}
