package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/guided-traffic/rate-your-mate/backend/config"
	"github.com/guided-traffic/rate-your-mate/backend/database"
	"github.com/guided-traffic/rate-your-mate/backend/models"
	"github.com/guided-traffic/rate-your-mate/backend/repository"
	"github.com/guided-traffic/rate-your-mate/backend/websocket"
)

const cdnHost = "steamcdn-a.akamaihd.net"

// stubCDN answers Steam CDN image requests with status and body and reports
// each requested path. The image cache downloads in the background; waiting
// for its request guarantees the goroutine is past every file system access
// before the test's temp dir goes away.
func stubCDN(t *testing.T, status int, body string) <-chan string {
	t.Helper()
	requests := make(chan string, 64)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
		requests <- r.URL.Path
	}))
	t.Cleanup(srv.Close)
	route(t, cdnHost, srv)
	return requests
}

func waitForPaths(t *testing.T, requests <-chan string, want ...string) {
	t.Helper()
	pending := map[string]bool{}
	for _, p := range want {
		pending[p] = true
	}
	timeout := time.After(5 * time.Second)
	for len(pending) > 0 {
		select {
		case p := <-requests:
			delete(pending, p)
		case <-timeout:
			t.Fatalf("CDN requests still missing: %v", pending)
		}
	}
}

func (e *testEnv) cacheGame(appID int, name string, categories ...string) {
	e.t.Helper()
	if err := e.cache.Upsert(appID, name, categories, &repository.GamePriceInfo{PriceFormatted: "9,99€", PriceCents: 999, ReviewScore: 90}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *testEnv) own(steamID string, appIDs ...int) {
	e.t.Helper()
	for _, id := range appIDs {
		if err := e.owners.Upsert(id, steamID, 60); err != nil {
			e.t.Fatal(err)
		}
	}
}

type gamesResponse struct {
	PinnedGames []models.Game `json:"pinned_games"`
	AllGames    []models.Game `json:"all_games"`
	SyncStatus  struct {
		NeedsSync bool `json:"needs_sync"`
		IsSyncing bool `json:"is_syncing"`
	} `json:"sync_status"`
}

func TestGetMultiplayerGamesFromCache(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.PinnedGameIDs = []int{440} })
	alice := e.user(aliceSteamID, "alice", 0)
	cdn := stubCDN(t, http.StatusNotFound, "")

	e.cacheGame(730, "Counter-Strike 2", "Multi-player", "Steam Achievements")
	e.cacheGame(440, "Team Fortress 2", "Online Co-op")
	e.cacheGame(570, "Dota 2", "Multi-player")
	e.cacheGame(999, "Solo Story", "Single-player")
	e.own(aliceSteamID, 730, 440, 570, 999)
	e.own(bobSteamID, 730)

	w := e.do(http.MethodGet, "/api/v1/games", e.token(alice), nil)
	wantStatus(t, w, http.StatusOK)
	got := decode[gamesResponse](t, w)

	if len(got.PinnedGames) != 1 || got.PinnedGames[0].AppID != 440 || !got.PinnedGames[0].IsPinned {
		t.Fatalf("pinned = %+v", got.PinnedGames)
	}
	// Multiplayer only, most owners first.
	if len(got.AllGames) != 2 || got.AllGames[0].AppID != 730 || got.AllGames[1].AppID != 570 {
		t.Fatalf("all games = %+v", got.AllGames)
	}
	cs := got.AllGames[0]
	if cs.OwnerCount != 2 || cs.PriceFormatted != "9,99€" || cs.ReviewScore != 90 || cs.HeaderImageURL != "/api/v1/games/images/730.jpg" {
		t.Fatalf("730 = %+v", cs)
	}
	if got.SyncStatus.NeedsSync || got.SyncStatus.IsSyncing {
		t.Fatalf("sync status = %+v", got.SyncStatus)
	}
	waitForPaths(t, cdn, "/steam/apps/730/header.jpg", "/steam/apps/440/header.jpg", "/steam/apps/570/header.jpg")
}

func TestGetMultiplayerGamesReturnsPlayerHighlight(t *testing.T) {
	e := newEnv(t, func(c *config.Config) {
		c.PlayerHighlightPrimary = 8
		c.PlayerHighlightSecondary = 4
	})
	alice := e.user(aliceSteamID, "alice", 0)

	got := decode[struct {
		PlayerHighlight map[string]int `json:"player_highlight"`
	}](t, e.do(http.MethodGet, "/api/v1/games", e.token(alice), nil)).PlayerHighlight
	if len(got) != 2 || got["primary"] != 8 || got["secondary"] != 4 {
		t.Fatalf("player_highlight = %v", got)
	}
}

func TestGetMultiplayerGamesWithoutOwnersNeedsSync(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.PinnedGameIDs = []int{440, 620} })
	alice := e.user(aliceSteamID, "alice", 0)
	e.cacheGame(440, "Team Fortress 2", "Online Co-op")

	got := decode[gamesResponse](t, e.do(http.MethodGet, "/api/v1/games", e.token(alice), nil))
	if len(got.PinnedGames) != 1 || got.PinnedGames[0].AppID != 440 || got.PinnedGames[0].Name != "Team Fortress 2" {
		t.Fatalf("pinned = %+v", got.PinnedGames)
	}
	if got.AllGames == nil || len(got.AllGames) != 0 {
		t.Fatalf("all games = %#v, want empty list", got.AllGames)
	}
	if !got.SyncStatus.NeedsSync {
		t.Fatal("needs_sync = false without any game owners")
	}
}

func TestGameSyncWithNothingToDo(t *testing.T) {
	e := newEnv(t)
	alice := e.user(aliceSteamID, "alice", 0)
	ws := e.connectWS(alice)

	w := e.do(http.MethodPost, "/api/v1/games/sync", e.token(alice), nil)
	wantStatus(t, w, http.StatusAccepted)
	var p struct {
		TotalGames int `json:"total_games"`
	}
	if err := json.Unmarshal(ws.next(string(websocket.MessageTypeGamesSyncComplete)).Payload, &p); err != nil {
		t.Fatal(err)
	}
	if p.TotalGames != 0 {
		t.Fatalf("sync complete = %+v", p)
	}

	w = e.do(http.MethodGet, "/api/v1/games/sync/status", e.token(alice), nil)
	wantStatus(t, w, http.StatusOK)
	if w.Body.String() != `{"current_game":"","is_syncing":false,"percentage":0,"phase":"","processed":0,"total":0}` {
		t.Fatalf("status = %s", w.Body)
	}
}

func TestRefreshGamesUsesPinnedCache(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.PinnedGameIDs = []int{440} })
	// FAKE_ users are skipped without a Steam call.
	alice := e.user("FAKE_alice", "alice", 0)
	cdn := stubCDN(t, http.StatusNotFound, "")
	e.cacheGame(440, "Team Fortress 2", "Online Co-op")

	w := e.do(http.MethodPost, "/api/v1/games/refresh", e.token(alice), nil)
	wantStatus(t, w, http.StatusOK)
	got := decode[models.GamesResponse](t, w)
	if len(got.PinnedGames) != 1 || got.PinnedGames[0].AppID != 440 || !got.PinnedGames[0].IsPinned || got.PinnedGames[0].ReviewScore != 90 {
		t.Fatalf("pinned = %+v", got.PinnedGames)
	}
	if len(got.AllGames) != 0 {
		t.Fatalf("all games = %+v", got.AllGames)
	}
	waitForPaths(t, cdn, "/steam/apps/440/header.jpg")
}

func TestRefreshMyGamesCooldown(t *testing.T) {
	e := newEnv(t)
	alice := e.user("FAKE_alice", "alice", 0)
	tok := e.token(alice)

	w := e.do(http.MethodPost, "/api/v1/games/refresh-my-games", tok, nil)
	wantStatus(t, w, http.StatusOK)
	got := decode[struct {
		GameCount     int       `json:"game_count"`
		NextRefreshAt time.Time `json:"next_refresh_at"`
	}](t, w)
	if got.GameCount != 0 {
		t.Fatalf("game_count = %d", got.GameCount)
	}
	if d := time.Until(got.NextRefreshAt); d < 4*time.Minute || d > 5*time.Minute {
		t.Fatalf("next_refresh_at in %v, want about 5m", d)
	}
	if u := e.reloadUser(alice.ID); u.LastGamesRefreshAt == nil || time.Since(*u.LastGamesRefreshAt) > time.Minute {
		t.Fatalf("last_games_refresh_at = %v", u.LastGamesRefreshAt)
	}

	w = e.do(http.MethodPost, "/api/v1/games/refresh-my-games", tok, nil)
	wantStatus(t, w, http.StatusTooManyRequests)
	if rem := decode[struct {
		Remaining int `json:"remaining_seconds"`
	}](t, w).Remaining; rem < 240 || rem > 300 {
		t.Fatalf("remaining_seconds = %d", rem)
	}

	// Once the cooldown has passed, a refresh is allowed again.
	if _, err := database.DB.Exec(`UPDATE users SET last_games_refresh_at = ? WHERE id = ?`, time.Now().Add(-6*time.Minute), alice.ID); err != nil {
		t.Fatal(err)
	}
	wantStatus(t, e.do(http.MethodPost, "/api/v1/games/refresh-my-games", tok, nil), http.StatusOK)
}

func TestRefreshMyGamesFailures(t *testing.T) {
	e := newEnv(t) // no STEAM_API_KEY
	alice := e.user(aliceSteamID, "alice", 0)

	w := e.do(http.MethodPost, "/api/v1/games/refresh-my-games", e.token(alice), nil)
	wantStatus(t, w, http.StatusInternalServerError)
	if u := e.reloadUser(alice.ID); u.LastGamesRefreshAt != nil {
		t.Fatal("failed refresh started the cooldown")
	}

	// A token for a user that does not exist is refused by the middleware.
	ghost := &models.User{ID: 999, SteamID: bobSteamID, Username: "ghost"}
	wantStatus(t, e.do(http.MethodPost, "/api/v1/games/refresh-my-games", e.token(ghost), nil), http.StatusUnauthorized)
}

func TestInvalidateGameCache(t *testing.T) {
	e := newEnv(t)
	admin := e.user(adminSteamID, "admin", 0)
	e.cacheGame(730, "Counter-Strike 2", "Multi-player")
	if n, _ := e.cache.CountGamesNeedingSync(24*time.Hour, 24*time.Hour); n != 0 {
		t.Fatalf("fresh cache needs sync: %d", n)
	}

	wantStatus(t, e.do(http.MethodPost, "/api/v1/admin/games/invalidate-cache", e.token(admin), nil), http.StatusOK)
	if n, _ := e.cache.CountGamesNeedingSync(24*time.Hour, 24*time.Hour); n != 1 {
		t.Fatalf("games needing sync after invalidation = %d, want 1", n)
	}
	if g, _ := e.cache.GetByAppID(730); g == nil || g.Name != "Counter-Strike 2" {
		t.Fatalf("invalidation dropped the entry: %+v", g)
	}
}

func TestServeGameImage(t *testing.T) {
	e := newEnv(t)
	if err := os.WriteFile(e.images.GetImagePath(730), []byte("CACHED"), 0o644); err != nil {
		t.Fatal(err)
	}

	w := e.do(http.MethodGet, "/api/v1/games/images/730.jpg", "", nil)
	wantStatus(t, w, http.StatusOK)
	if w.Body.String() != "CACHED" || w.Header().Get("Cache-Control") != "public, max-age=86400" {
		t.Fatalf("body %q, headers %v", w.Body, w.Header())
	}

	wantStatus(t, e.do(http.MethodGet, "/api/v1/games/images/730.png", "", nil), http.StatusBadRequest)
	wantStatus(t, e.do(http.MethodGet, "/api/v1/games/images/abc.jpg", "", nil), http.StatusBadRequest)
	wantStatus(t, e.do(http.MethodGet, "/api/v1/games/images/..%2f730.jpg", "", nil), http.StatusNotFound)
}

func TestServeGameImageDownloadsOnDemand(t *testing.T) {
	e := newEnv(t)
	cdn := stubCDN(t, http.StatusOK, "FROMCDN")

	w := e.do(http.MethodGet, "/api/v1/games/images/440.jpg", "", nil)
	wantStatus(t, w, http.StatusOK)
	if w.Body.String() != "FROMCDN" {
		t.Fatalf("body = %q", w.Body)
	}
	waitForPaths(t, cdn, "/steam/apps/440/header.jpg")
	if !e.images.HasImage(440) {
		t.Fatal("downloaded image was not cached")
	}
}

func TestServeGameImageFallsBackToCDN(t *testing.T) {
	e := newEnv(t)
	stubCDN(t, http.StatusNotFound, "")

	w := e.do(http.MethodGet, "/api/v1/games/images/440.jpg", "", nil)
	wantStatus(t, w, http.StatusTemporaryRedirect)
	if loc := w.Header().Get("Location"); loc != "https://"+cdnHost+"/steam/apps/440/header.jpg" {
		t.Fatalf("Location = %q", loc)
	}
	if e.images.HasImage(440) {
		t.Fatal("failed download left a cached file")
	}
	if strings.Contains(w.Body.String(), "data/") {
		t.Fatalf("redirect body leaks local path: %s", w.Body)
	}
	// Shorter than for an image, so that a repaired one shows up the same day.
	if cc := w.Header().Get("Cache-Control"); cc != "public, max-age=600" {
		t.Fatalf("Cache-Control = %q", cc)
	}
}

// Steam is asked once for a missing image, not again for every viewer.
func TestServeGameImageDoesNotRepeatFailedDownloads(t *testing.T) {
	e := newEnv(t)
	cdn := stubCDN(t, http.StatusNotFound, "")

	for range 3 {
		wantStatus(t, e.do(http.MethodGet, "/api/v1/games/images/440.jpg", "", nil), http.StatusTemporaryRedirect)
	}
	if n := len(cdn); n != 1 {
		t.Fatalf("%d download attempts, want 1", n)
	}
}

// After the day in the browser cache an unchanged image costs only a 304.
func TestServeGameImageRevalidates(t *testing.T) {
	e := newEnv(t)
	if err := os.WriteFile(e.images.GetImagePath(730), []byte("CACHED"), 0o644); err != nil {
		t.Fatal(err)
	}
	first := e.do(http.MethodGet, "/api/v1/games/images/730.jpg", "", nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/games/images/730.jpg", nil)
	req.Header.Set("If-Modified-Since", first.Header().Get("Last-Modified"))
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	wantStatus(t, w, http.StatusNotModified)
	if cc := w.Header().Get("Cache-Control"); w.Body.Len() != 0 || cc != "public, max-age=86400" {
		t.Fatalf("304 with %d bytes, Cache-Control %q", w.Body.Len(), cc)
	}
}
