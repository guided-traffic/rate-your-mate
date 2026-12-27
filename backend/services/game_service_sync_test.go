package services

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/guided-traffic/rate-your-mate/backend/config"
	"github.com/guided-traffic/rate-your-mate/backend/database"
	"github.com/guided-traffic/rate-your-mate/backend/models"
	"github.com/guided-traffic/rate-your-mate/backend/repository"
)

const steamID = "76561198000000001"

// steamStub fakes the three Steam endpoints GameService uses. All of them are
// reached through redirectTransport, so the production URLs stay untouched.
type steamStub struct {
	mu       sync.Mutex
	owned    map[string]string // steam ID -> GetOwnedGames body
	details  map[int]string    // app ID -> appdetails "data" object
	status   map[int]int       // app ID -> forced appdetails status
	reviews  map[int]int       // app ID -> percent positive
	requests []string          // "<host><path>?<query>" of every request
}

func newSteamStub() *steamStub {
	return &steamStub{owned: map[string]string{}, details: map[int]string{}, status: map[int]int{}, reviews: map[int]int{}}
}

func (s *steamStub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, r.Header.Get("X-Original-Host")+r.URL.Path+"?"+r.URL.RawQuery)

	switch r.URL.Path {
	case "/IPlayerService/GetOwnedGames/v1/":
		body, ok := s.owned[r.URL.Query().Get("steamid")]
		if !ok {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	case "/api/appdetails":
		appID, _ := strconv.Atoi(r.URL.Query().Get("appids"))
		if code, ok := s.status[appID]; ok {
			w.WriteHeader(code)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		data, ok := s.details[appID]
		if !ok {
			_, _ = fmt.Fprintf(w, `{"%d":{"success":false}}`, appID)
			return
		}
		_, _ = fmt.Fprintf(w, `{"%d":{"success":true,"data":%s}}`, appID, data)
	case "/IStoreBrowseService/GetItems/v1/":
		var in struct {
			IDs []struct {
				AppID int `json:"appid"`
			} `json:"ids"`
		}
		_ = json.Unmarshal([]byte(r.URL.Query().Get("input_json")), &in)
		appID := in.IDs[0].AppID
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"response":{"store_items":[{"appid":%d,"success":1,"reviews":{"summary_filtered":{"review_count":500,"percent_positive":%d}}}]}}`,
			appID, s.reviews[appID])
	default:
		http.NotFound(w, r)
	}
}

// count returns how many requests contained substr.
func (s *steamStub) count(substr string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, r := range s.requests {
		if strings.Contains(r, substr) {
			n++
		}
	}
	return n
}

// unwritableDir makes the image cache fail before any download, so the
// background image goroutines neither touch the network nor outlive a test's
// temp dir.
const unwritableDir = "/dev/null/game_images"

type gameFixture struct {
	svc    *GameService
	stub   *steamStub
	cfg    *config.Config
	cache  *repository.GameCacheRepository
	owners *repository.GameOwnerRepository
}

func newGameFixture(t *testing.T, cfgMod func(*config.Config)) *gameFixture {
	t.Helper()
	initDB(t)
	cfg := &config.Config{SteamAPIKey: "test-key"}
	if cfgMod != nil {
		cfgMod(cfg)
	}
	stub := newSteamStub()
	f := &gameFixture{
		stub:   stub,
		cfg:    cfg,
		cache:  repository.NewGameCacheRepository(),
		owners: repository.NewGameOwnerRepository(),
	}
	images := &ImageCacheService{httpClient: stubClient(t, http.NotFoundHandler()), baseDir: unwritableDir}
	metaPath := filepath.Join(t.TempDir(), "game_metadata.json")
	if err := os.WriteFile(metaPath, []byte(`{"730":{"max_players":5},"440":{"max_players":24}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	f.svc = NewGameService(cfg, repository.NewUserRepository(), f.cache, f.owners, images, NewGameMetadataService(metaPath))
	f.svc.httpClient = stubClient(t, stub)
	return f
}

func (f *gameFixture) cached(t *testing.T, appID int, name string, categories ...string) {
	t.Helper()
	if err := f.cache.Upsert(appID, name, categories, &repository.GamePriceInfo{ReviewScore: 80, PriceFormatted: "5,00€", PriceCents: 500}); err != nil {
		t.Fatal(err)
	}
}

func (f *gameFixture) makeStale(t *testing.T, appID int) {
	t.Helper()
	if _, err := database.DB.Exec(`UPDATE game_cache SET fetched_at = ? WHERE app_id = ?`, time.Now().Add(-48*time.Hour), appID); err != nil {
		t.Fatal(err)
	}
}

func (f *gameFixture) own(t *testing.T, steamID string, appIDs ...int) {
	t.Helper()
	for _, id := range appIDs {
		if err := f.owners.Upsert(id, steamID, 10); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFetchUserGamesPersistsOwnership(t *testing.T) {
	f := newGameFixture(t, nil)
	f.stub.owned[steamID] = `{"response":{"game_count":2,"games":[
		{"appid":730,"name":"Counter-Strike 2","playtime_forever":1200,"img_icon_url":"abc"},
		{"appid":440,"name":"Team Fortress 2","playtime_forever":5}]}}`

	games, err := f.svc.fetchUserGames(steamID)
	if err != nil {
		t.Fatal(err)
	}
	if len(games) != 2 || games[0].AppID != 730 || games[0].Name != "Counter-Strike 2" || games[0].PlaytimeForever != 1200 ||
		games[0].IconURL != "abc" || games[0].SteamID != steamID {
		t.Fatalf("games = %+v", games)
	}
	if f.stub.count("api.steampowered.com/IPlayerService/GetOwnedGames/v1/?key=test-key&steamid="+steamID+"&include_appinfo=true") != 1 {
		t.Fatalf("requests = %v", f.stub.requests)
	}

	stored, err := f.owners.GetGamesByUserSteamID(steamID)
	if err != nil || len(stored) != 2 {
		t.Fatalf("stored ownership = %+v, %v", stored, err)
	}
	byApp := map[int]int{}
	for _, o := range stored {
		byApp[o.AppID] = o.PlaytimeForever
	}
	if byApp[730] != 1200 || byApp[440] != 5 {
		t.Fatalf("playtimes = %v", byApp)
	}
}

func TestFetchUserGamesFailures(t *testing.T) {
	t.Run("fake user is skipped without a request", func(t *testing.T) {
		f := newGameFixture(t, nil)
		games, err := f.svc.fetchUserGames("FAKE_42")
		if err != nil || len(games) != 0 || len(f.stub.requests) != 0 {
			t.Fatalf("games=%v err=%v requests=%v", games, err, f.stub.requests)
		}
	})
	t.Run("no API key", func(t *testing.T) {
		f := newGameFixture(t, func(c *config.Config) { c.SteamAPIKey = "" })
		if _, err := f.svc.fetchUserGames(steamID); err == nil || len(f.stub.requests) != 0 {
			t.Fatalf("err=%v requests=%v", err, f.stub.requests)
		}
	})
	t.Run("private profile", func(t *testing.T) {
		f := newGameFixture(t, nil) // the stub answers 403 for unknown IDs
		if _, err := f.svc.fetchUserGames(steamID); err == nil || !strings.Contains(err.Error(), "403") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("broken JSON", func(t *testing.T) {
		f := newGameFixture(t, nil)
		f.stub.owned[steamID] = `{"response":`
		if _, err := f.svc.fetchUserGames(steamID); err == nil {
			t.Fatal("broken JSON accepted")
		}
		if stored, _ := f.owners.GetGamesByUserSteamID(steamID); len(stored) != 0 {
			t.Fatalf("stored ownership = %+v", stored)
		}
	})
}

func TestRefreshUserGamesInvalidatesResponseCache(t *testing.T) {
	f := newGameFixture(t, nil)
	f.stub.owned[steamID] = `{"response":{"games":[{"appid":730,"name":"CS2"}]}}`
	f.svc.cache.games = &models.GamesResponse{}
	f.svc.cache.expiresAt = time.Now().Add(time.Hour)

	n, err := f.svc.RefreshUserGames(steamID)
	if err != nil || n != 1 {
		t.Fatalf("RefreshUserGames = %d, %v", n, err)
	}
	if f.svc.cache.games != nil {
		t.Fatal("response cache not invalidated")
	}
	if _, err := f.svc.RefreshUserGames("76561198000000999"); err == nil {
		t.Fatal("refresh of a private profile succeeded")
	}
}

func TestFetchGameCategoriesFromStorePrices(t *testing.T) {
	cases := []struct {
		name string
		data string
		want GameStoreData
	}{
		{
			name: "free to play",
			data: `{"name":"Dota 2","is_free":true,"header_image":"https://cdn/h.jpg","categories":[{"id":1,"description":"Multi-player"}]}`,
			want: GameStoreData{Name: "Dota 2", HeaderImageURL: "https://cdn/h.jpg", Categories: []string{"Multi-player"}, IsFree: true, PriceFormatted: "Free", ReviewScore: 77},
		},
		{
			name: "discounted",
			data: `{"name":"Deep Rock","categories":[{"description":"Online Co-op"},{"description":"Single-player"}],
				"price_overview":{"currency":"EUR","initial":2999,"final":1499,"discount_percent":50,"final_formatted":"14,99€"}}`,
			want: GameStoreData{Name: "Deep Rock", Categories: []string{"Online Co-op", "Single-player"}, PriceCents: 1499, OriginalCents: 2999, DiscountPercent: 50, PriceFormatted: "14,99€", ReviewScore: 77},
		},
		{
			name: "no price yet",
			data: `{"name":"Coming Soon"}`,
			want: GameStoreData{Name: "Coming Soon", ReviewScore: 77},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newGameFixture(t, nil)
			f.stub.details[100] = tc.data
			f.stub.reviews[100] = 77

			got, err := f.svc.fetchGameCategoriesFromStore(100)
			if err != nil {
				t.Fatal(err)
			}
			if fmt.Sprintf("%+v", *got) != fmt.Sprintf("%+v", tc.want) {
				t.Fatalf("got  %+v\nwant %+v", *got, tc.want)
			}
			if f.stub.count("store.steampowered.com/api/appdetails?appids=100&cc=de") != 1 {
				t.Fatalf("requests = %v", f.stub.requests)
			}
		})
	}
}

func TestFetchGameCategoriesFromStoreErrors(t *testing.T) {
	f := newGameFixture(t, nil)
	f.stub.status[1] = http.StatusInternalServerError
	f.stub.status[3] = http.StatusTooManyRequests

	if _, err := f.svc.fetchGameCategoriesFromStore(1); err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("500: err = %v", err)
	}
	if _, err := f.svc.fetchGameCategoriesFromStore(2); err == nil || !strings.Contains(err.Error(), "game not found") {
		t.Fatalf("unknown app: err = %v", err)
	}
	if f.svc.isRateLimited() {
		t.Fatal("rate limited before any 429")
	}
	if _, err := f.svc.fetchGameCategoriesFromStore(3); err == nil || !strings.Contains(err.Error(), "429") {
		t.Fatalf("429: err = %v", err)
	}
	if !f.svc.isRateLimited() {
		t.Fatal("429 did not pause Store calls")
	}
	f.svc.rateLimiter.pausedUntil = time.Now().Add(-time.Second)
	if f.svc.isRateLimited() {
		t.Fatal("rate limit did not expire")
	}
}

func TestFetchGameCategoriesCachesResultsAndFailures(t *testing.T) {
	f := newGameFixture(t, nil)
	f.stub.details[730] = `{"name":"Counter-Strike 2","categories":[{"description":"Multi-player"}],"price_overview":{"final":0,"initial":0,"final_formatted":""}}`
	f.stub.reviews[730] = 88
	f.stub.status[570] = http.StatusBadGateway

	games := []*models.Game{
		{AppID: 730, Name: "cs2"},
		{AppID: 404, Name: "Removed Game"},
		{AppID: 570, Name: "Dota 2"},
	}
	f.svc.fetchGameCategories(games)

	if games[0].Name != "Counter-Strike 2" || !games[0].HasMultiplayerCategory() || games[0].ReviewScore != 88 {
		t.Fatalf("730 = %+v", games[0])
	}
	if c, _ := f.cache.GetByAppID(730); c == nil || c.FetchFailed || c.ReviewScore != 88 || len(c.GetCategories()) != 1 {
		t.Fatalf("730 cache = %+v", c)
	}
	// Not in the store: remembered so it is not asked for again for a day.
	if c, _ := f.cache.GetByAppID(404); c == nil || !c.FetchFailed || c.Name != "Removed Game" {
		t.Fatalf("404 cache = %+v", c)
	}
	// A transient error is not cached as a failure.
	if c, _ := f.cache.GetByAppID(570); c != nil {
		t.Fatalf("570 cache = %+v, want none", c)
	}
}

func TestFetchGameCategoriesStopsAfterRateLimit(t *testing.T) {
	f := newGameFixture(t, nil)
	f.stub.status[1] = http.StatusTooManyRequests
	f.stub.details[2] = `{"name":"Two"}`

	f.svc.fetchGameCategories([]*models.Game{{AppID: 1}, {AppID: 2}})
	if n := f.stub.count("appids=2"); n != 0 {
		t.Fatalf("app 2 requested %d times after a 429", n)
	}

	// While paused, nothing is requested at all.
	before := f.stub.count("appdetails")
	f.svc.fetchGameCategories([]*models.Game{{AppID: 2}})
	f.svc.fetchGameCategoriesWithProgress([]*models.Game{{AppID: 2}}, nil)
	if f.stub.count("appdetails") != before {
		t.Fatal("Store called while rate limited")
	}
}

func TestFetchGameDetails(t *testing.T) {
	t.Run("fresh cache answers without a request", func(t *testing.T) {
		f := newGameFixture(t, nil)
		f.cached(t, 440, "Team Fortress 2", "Online Co-op")
		g, err := f.svc.fetchGameDetails(440)
		if err != nil || g.Name != "Team Fortress 2" || g.PriceFormatted != "5,00€" || g.ReviewScore != 80 || g.OwnerCount != 0 {
			t.Fatalf("game = %+v, %v", g, err)
		}
		if len(f.stub.requests) != 0 {
			t.Fatalf("requests = %v", f.stub.requests)
		}
	})
	t.Run("recent failure is not retried", func(t *testing.T) {
		f := newGameFixture(t, nil)
		if err := f.cache.UpsertWithStatus(404, "Gone", nil, nil, true); err != nil {
			t.Fatal(err)
		}
		if _, err := f.svc.fetchGameDetails(404); err == nil || len(f.stub.requests) != 0 {
			t.Fatalf("err=%v requests=%v", err, f.stub.requests)
		}
	})
	t.Run("uncached game is fetched and cached", func(t *testing.T) {
		f := newGameFixture(t, nil)
		f.stub.details[620] = `{"name":"Portal 2","categories":[{"description":"Online Co-op"}]}`
		f.stub.reviews[620] = 98
		g, err := f.svc.fetchGameDetails(620)
		if err != nil || g.Name != "Portal 2" || g.ReviewScore != 98 || g.HeaderImageURL != "/api/v1/games/images/620.jpg" {
			t.Fatalf("game = %+v, %v", g, err)
		}
		if c, _ := f.cache.GetByAppID(620); c == nil || c.Name != "Portal 2" || c.ReviewScore != 98 {
			t.Fatalf("cache = %+v", c)
		}
	})
	t.Run("unknown game is cached as failure", func(t *testing.T) {
		f := newGameFixture(t, nil)
		if _, err := f.svc.fetchGameDetails(999); err == nil {
			t.Fatal("unknown game returned")
		}
		if c, _ := f.cache.GetByAppID(999); c == nil || !c.FetchFailed || c.Name != "Unknown Game 999" {
			t.Fatalf("cache = %+v", c)
		}
	})
	t.Run("rate limited serves stale cache", func(t *testing.T) {
		f := newGameFixture(t, nil)
		f.cached(t, 440, "Team Fortress 2", "Online Co-op")
		f.makeStale(t, 440)
		f.svc.setRateLimited()
		g, err := f.svc.fetchGameDetails(440)
		if err != nil || g.Name != "Team Fortress 2" || len(f.stub.requests) != 0 {
			t.Fatalf("game=%+v err=%v requests=%v", g, err, f.stub.requests)
		}
		if _, err := f.svc.fetchGameDetails(441); err == nil {
			t.Fatal("rate limited without cache returned a game")
		}
	})
}

func TestBuildGamesFromCache(t *testing.T) {
	f := newGameFixture(t, func(c *config.Config) { c.PinnedGameIDs = []int{620, 440, 9999} })
	f.cached(t, 730, "Counter-Strike 2", "Multi-player")
	f.cached(t, 440, "Team Fortress 2", "Online Co-op")
	f.cached(t, 570, "Dota 2", "Multi-player")
	f.makeStale(t, 570)
	f.cached(t, 999, "Solo Story", "Single-player")
	f.cached(t, 620, "Portal 2", "Online Co-op") // pinned, owned by nobody
	if err := f.cache.UpsertWithStatus(222, "Delisted", []string{"Multi-player"}, nil, true); err != nil {
		t.Fatal(err)
	}
	f.own(t, "a", 730, 440, 570, 999, 111, 222)
	f.own(t, "b", 730, 570)
	f.own(t, "c", 730)

	got, needsSync, err := f.svc.buildGamesFromCache()
	if err != nil {
		t.Fatal(err)
	}
	// 111 has no cache entry, 570 is stale, pinned 9999 is unknown.
	if !needsSync {
		t.Fatal("needsSync = false")
	}

	var pinned []int
	for _, g := range got.PinnedGames {
		pinned = append(pinned, g.AppID)
		if !g.IsPinned {
			t.Fatalf("%d not marked pinned", g.AppID)
		}
	}
	// Config order, not owner count or name.
	if fmt.Sprint(pinned) != "[620 440]" {
		t.Fatalf("pinned = %v, want [620 440]", pinned)
	}
	if got.PinnedGames[1].MaxPlayers != 24 {
		t.Fatalf("440 max players = %d, want 24 from metadata", got.PinnedGames[1].MaxPlayers)
	}

	var all []string
	for _, g := range got.AllGames {
		all = append(all, fmt.Sprintf("%d:%d", g.AppID, g.OwnerCount))
	}
	// Multiplayer only, by owner count; the delisted and the single-player game are dropped.
	if fmt.Sprint(all) != "[730:3 570:2]" {
		t.Fatalf("all games = %v, want [730:3 570:2]", all)
	}
	if got.AllGames[0].MaxPlayers != 5 || got.AllGames[0].CapsuleImageURL != steamCDNBaseURL+"/730/capsule_231x87.jpg" {
		t.Fatalf("730 = %+v", got.AllGames[0])
	}
}

func TestBuildGamesFromCacheUpToDate(t *testing.T) {
	f := newGameFixture(t, nil)
	f.cached(t, 730, "Counter-Strike 2", "Multi-player")
	f.own(t, "a", 730)
	if _, needsSync, err := f.svc.buildGamesFromCache(); err != nil || needsSync {
		t.Fatalf("needsSync=%v err=%v, want false", needsSync, err)
	}
}

func TestGetMultiplayerGamesCachedKeepsResponseInMemory(t *testing.T) {
	f := newGameFixture(t, nil)
	f.cached(t, 730, "Counter-Strike 2", "Multi-player")
	f.own(t, "a", 730)

	first, _, err := f.svc.GetMultiplayerGamesCached()
	if err != nil || len(first.AllGames) != 1 {
		t.Fatalf("first = %+v, %v", first, err)
	}
	if err := f.owners.DeleteAll(); err != nil {
		t.Fatal(err)
	}
	second, needsSync, _ := f.svc.GetMultiplayerGamesCached()
	if second != first || needsSync {
		t.Fatal("second call did not come from memory")
	}

	f.svc.InvalidateCache()
	third, needsSync, _ := f.svc.GetMultiplayerGamesCached()
	if len(third.AllGames) != 0 || !needsSync {
		t.Fatalf("after invalidation: %+v, needsSync=%v", third, needsSync)
	}
}

// All clients reload at once after a sync; the response is built only once.
func TestGetMultiplayerGamesCachedBuildsOnce(t *testing.T) {
	f := newGameFixture(t, nil)
	f.cached(t, 730, "Counter-Strike 2", "Multi-player")
	f.own(t, "a", 730)

	results := make([]*models.GamesResponse, 20)
	var wg sync.WaitGroup
	for i := range results {
		wg.Go(func() { results[i], _, _ = f.svc.GetMultiplayerGamesCached() })
	}
	wg.Wait()
	for _, got := range results {
		if got == nil || got != results[0] {
			t.Fatal("response was built more than once")
		}
	}
}

func TestBuildGamesFromCacheReportsDatabaseErrors(t *testing.T) {
	f := newGameFixture(t, nil)
	f.own(t, "a", 730)
	if _, err := database.DB.Exec(`DROP TABLE game_cache`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.svc.GetMultiplayerGamesCached(); err == nil {
		t.Fatal("a database error was served, and cached, as an empty list")
	}
}

type syncEvent struct {
	phase            string
	processed, total int
}

func collectSync(t *testing.T) (SyncProgressCallback, func() []syncEvent) {
	t.Helper()
	events := make(chan syncEvent, 100)
	cb := func(phase, _ string, processed, total int) {
		events <- syncEvent{phase, processed, total}
	}
	wait := func() []syncEvent {
		t.Helper()
		var got []syncEvent
		timeout := time.After(10 * time.Second)
		for {
			select {
			case e := <-events:
				got = append(got, e)
				if e.phase == "complete" {
					return got
				}
			case <-timeout:
				t.Fatalf("sync did not complete; events %v", got)
			}
		}
	}
	return cb, wait
}

func waitIdle(t *testing.T, s *GameService) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for s.IsSyncing() {
		if time.Now().After(deadline) {
			t.Fatal("sync still running")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestTriggerSyncWithNothingToDo(t *testing.T) {
	f := newGameFixture(t, nil)
	f.cached(t, 730, "Counter-Strike 2", "Multi-player")
	cb, wait := collectSync(t)

	f.svc.TriggerSyncIfNeeded(cb)
	if got := wait(); len(got) != 1 || got[0] != (syncEvent{"complete", 0, 0}) {
		t.Fatalf("events = %v", got)
	}
	if len(f.stub.requests) != 0 {
		t.Fatalf("requests = %v", f.stub.requests)
	}
}

func TestRegisterUserGamesSyncsNewLibrary(t *testing.T) {
	f := newGameFixture(t, nil)
	f.stub.owned[steamID] = `{"response":{"games":[{"appid":730,"name":"cs"},{"appid":404,"name":"Removed"}]}}`
	f.stub.details[730] = `{"name":"Counter-Strike 2","categories":[{"description":"Multi-player"}]}`
	f.stub.reviews[730] = 85
	// A game already known keeps its data; it is not fetched again.
	f.cached(t, 440, "Team Fortress 2", "Online Co-op")
	cb, wait := collectSync(t)

	f.svc.RegisterUserGames(steamID, cb)
	events := wait()
	waitIdle(t, f.svc)

	if events[0] != (syncEvent{"fetching_categories", 0, 2}) {
		t.Fatalf("first event = %v", events[0])
	}
	// One multiplayer game out of two fetched.
	if last := events[len(events)-1]; last != (syncEvent{"complete", 1, 2}) {
		t.Fatalf("last event = %v", last)
	}
	if c, _ := f.cache.GetByAppID(730); c == nil || c.Name != "Counter-Strike 2" || c.ReviewScore != 85 || c.FetchFailed {
		t.Fatalf("730 = %+v", c)
	}
	if c, _ := f.cache.GetByAppID(404); c == nil || !c.FetchFailed {
		t.Fatalf("404 = %+v", c)
	}
	if owned, _ := f.owners.GetGamesByUserSteamID(steamID); len(owned) != 2 {
		t.Fatalf("ownership = %+v", owned)
	}
	if f.stub.count("appids=440") != 0 {
		t.Fatal("already cached game fetched again")
	}
	if n, _ := f.cache.CountGamesNeedingSync(gameCacheMaxAge, failedFetchRetryDelay); n != 0 {
		t.Fatalf("%d games still need sync", n)
	}
}

// Newer games have their image only under the URL the store returns.
func TestSyncCachesImageFromStoreURL(t *testing.T) {
	f := newGameFixture(t, nil)
	f.stub.details[730] = `{"name":"Counter-Strike 2","header_image":"https://shared.example/730/hash/header.jpg","categories":[{"description":"Multi-player"}]}`
	srv := &imageServer{status: http.StatusOK, body: "JPEG"}
	images := newImageCache(t, srv)
	f.svc.imageCacheService = images
	if err := f.cache.InsertIfNotExists(730, "cs"); err != nil {
		t.Fatal(err)
	}
	cb, wait := collectSync(t)

	f.svc.TriggerSyncIfNeeded(cb)
	wait()
	waitIdle(t, f.svc)

	deadline := time.Now().Add(5 * time.Second)
	for !images.HasImage(730) {
		if time.Now().After(deadline) {
			t.Fatal("image not cached by the sync")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got, _ := srv.last.Load().(string); got != "shared.example/730/hash/header.jpg" {
		t.Fatalf("downloaded from %s", got)
	}
}

func TestPrefetchPinnedGames(t *testing.T) {
	f := newGameFixture(t, func(c *config.Config) { c.PinnedGameIDs = []int{730, 440} })
	f.cached(t, 730, "Counter-Strike 2", "Multi-player")
	f.stub.details[440] = `{"name":"Team Fortress 2","categories":[{"description":"Online Co-op"}]}`

	f.svc.PrefetchPinnedGames()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if c, _ := f.cache.GetByAppID(440); c != nil {
			if c.Name != "Team Fortress 2" {
				t.Fatalf("440 = %+v", c)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("pinned game not prefetched")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if f.stub.count("appids=730") != 0 {
		t.Fatal("cached pinned game fetched again")
	}
}
