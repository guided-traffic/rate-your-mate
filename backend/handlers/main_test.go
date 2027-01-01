package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	gorillaws "github.com/gorilla/websocket"
	"github.com/guided-traffic/rate-your-mate/backend/auth"
	"github.com/guided-traffic/rate-your-mate/backend/config"
	"github.com/guided-traffic/rate-your-mate/backend/database"
	"github.com/guided-traffic/rate-your-mate/backend/middleware"
	"github.com/guided-traffic/rate-your-mate/backend/models"
	"github.com/guided-traffic/rate-your-mate/backend/repository"
	"github.com/guided-traffic/rate-your-mate/backend/services"
	"github.com/guided-traffic/rate-your-mate/backend/websocket"
)

// TestMain pins the process time zone to UTC (see repository_test.go for the
// SQLite reason) and replaces http.DefaultTransport with testTransport, so no
// test in this package can reach the internet: every client that does not set
// its own transport (openid-go, the image and avatar caches) goes through it.
func TestMain(m *testing.M) {
	time.Local = time.UTC
	gin.SetMode(gin.TestMode)
	log.SetOutput(io.Discard)
	testTransport.base = http.DefaultTransport
	http.DefaultTransport = testTransport
	os.Exit(m.Run())
}

// routingTransport sends requests for registered hosts to a local stub server
// and refuses every other non-loopback host.
type routingTransport struct {
	base   http.RoundTripper
	mu     sync.RWMutex
	routes map[string]*url.URL
}

var testTransport = &routingTransport{routes: map[string]*url.URL{}}

var errOffline = errors.New("network access is disabled in tests")

func (rt *routingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	host := req.URL.Hostname()
	rt.mu.RLock()
	target, ok := rt.routes[host]
	rt.mu.RUnlock()
	if ok {
		r := req.Clone(req.Context())
		r.URL.Scheme = target.Scheme
		r.URL.Host = target.Host
		r.Host = target.Host
		return rt.base.RoundTrip(r)
	}
	if ip := net.ParseIP(host); host == "localhost" || (ip != nil && ip.IsLoopback()) {
		return rt.base.RoundTrip(req)
	}
	return nil, fmt.Errorf("%w: %s", errOffline, req.URL.Host)
}

// route sends every request for host to srv for the duration of the test.
func route(t *testing.T, host string, srv *httptest.Server) {
	t.Helper()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	testTransport.mu.Lock()
	testTransport.routes[host] = u
	testTransport.mu.Unlock()
	t.Cleanup(func() {
		testTransport.mu.Lock()
		delete(testTransport.routes, host)
		testTransport.mu.Unlock()
	})
}

const backendURL = "http://backend.test"

// testEnv is a fully wired API on a fresh SQLite database.
type testEnv struct {
	t        *testing.T
	cfg      *config.Config
	hub      *websocket.Hub
	router   *gin.Engine
	users    *repository.UserRepository
	votes    *repository.VoteRepository
	chats    *repository.ChatRepository
	cache    *repository.GameCacheRepository
	owners   *repository.GameOwnerRepository
	credits  *services.CreditService
	games    *services.GameService
	images   *services.ImageCacheService
	avatars  *services.AvatarCacheService
	authH    *AuthHandler
	dataRoot string
}

// newEnv builds the API the way main.go does. The working directory is moved
// into a temp dir first because the image and avatar caches create their
// directories relative to it.
func newEnv(t *testing.T, opts ...func(*config.Config)) *testEnv {
	t.Helper()
	root := t.TempDir()
	t.Chdir(root)

	if err := database.Init(database.Config{
		Type:       database.DBTypeSQLite,
		SQLitePath: filepath.Join(root, "test.db"),
	}); err != nil {
		t.Fatalf("database.Init: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	cfg := &config.Config{
		FrontendURL:           "http://frontend.test",
		BackendURL:            backendURL,
		JWTSecret:             "handler-test-secret",
		JWTExpirationDays:     7,
		CreditIntervalMinutes: 10,
		CreditMax:             10,
		NegativeVoteMaxPoints: 1,
		NegativeVoteCost:      3,
		VoteVisibilityMode:    "user_choice",
		MinVotesForRanking:    3,
		AdminSteamIDs:         []string{adminSteamID},
		GameMetadataPath:      filepath.Join(root, "no-metadata.json"),
	}
	for _, o := range opts {
		o(cfg)
	}

	hub := websocket.NewHub()
	go hub.Run()

	env := &testEnv{
		t:        t,
		cfg:      cfg,
		hub:      hub,
		users:    repository.NewUserRepository(),
		votes:    repository.NewVoteRepository(),
		chats:    repository.NewChatRepository(),
		cache:    repository.NewGameCacheRepository(),
		owners:   repository.NewGameOwnerRepository(),
		dataRoot: root,
	}
	env.credits = services.NewCreditService(cfg, env.users)
	env.images = services.NewImageCacheService()
	env.avatars = services.NewAvatarCacheService(cfg.BackendURL)
	env.games = services.NewGameService(cfg, env.users, env.cache, env.owners, env.images, services.NewGameMetadataService(cfg.GameMetadataPath))

	// The auth handler gets no game service: the background library sync of a
	// new user is not under test here.
	env.authH = NewAuthHandler(cfg, env.users, env.credits, nil, env.avatars, hub)
	env.router = buildRouter(env)
	return env
}

// buildRouter mirrors the route table in main.go.
func buildRouter(env *testEnv) *gin.Engine {
	cfg := env.cfg
	userHandler := NewUserHandler(env.users, env.avatars)
	achievementHandler := NewAchievementHandler()
	voteHandler := NewVoteHandler(env.votes, env.users, env.credits, env.hub, cfg)
	wsHandler := NewWebSocketHandler(env.hub, env.authH.GetJWTService(), env.users)
	settingsStore, err := services.NewSettingsStore(cfg, repository.NewSettingsRepository())
	if err != nil {
		env.t.Fatalf("NewSettingsStore: %v", err)
	}
	settingsHandler := NewSettingsHandler(cfg, env.hub, env.users, env.votes, settingsStore)
	chatHandler := NewChatHandler(env.chats, env.users, env.hub)
	gameHandler := NewGameHandler(env.games, env.images, env.cache, repository.NewHighlightedGameRepository(), env.users, cfg, env.hub)

	r := gin.New()
	r.Use(gin.Recovery())
	api := r.Group("/api/v1")

	api.GET("/auth/steam", env.authH.SteamLogin)
	api.GET("/auth/steam/callback", env.authH.SteamCallback)
	api.POST("/auth/logout", env.authH.Logout)
	api.GET("/achievements", achievementHandler.GetAll)
	api.GET("/achievements/:id", achievementHandler.GetByID)
	api.GET("/games/images/:filename", gameHandler.ServeGameImage)
	api.GET("/avatars/:filename", userHandler.ServeAvatar)
	api.GET("/countdown", settingsHandler.GetCountdown)
	api.GET("/ws", wsHandler.HandleConnection)

	protected := api.Group("")
	protected.Use(middleware.Gzip(), middleware.AuthMiddleware(env.authH.GetJWTService(), env.users))
	protected.GET("/auth/me", env.authH.Me)
	protected.GET("/ws/status", wsHandler.GetStatus)
	protected.GET("/users", userHandler.GetAll)
	protected.GET("/users/others", userHandler.GetOthers)
	protected.GET("/users/:id", userHandler.GetByID)
	protected.POST("/votes", voteHandler.Create)
	protected.GET("/votes", voteHandler.GetTimeline)
	protected.GET("/chat", chatHandler.GetMessages)
	protected.POST("/chat", chatHandler.Create)
	protected.GET("/voting-status", settingsHandler.GetVotingStatus)
	protected.GET("/leaderboard", voteHandler.GetLeaderboard)
	protected.GET("/champions", voteHandler.GetChampions)
	protected.GET("/ranking", voteHandler.GetGlobalRanking)
	protected.GET("/ranking/me", voteHandler.GetMyRanking)
	protected.GET("/games", gameHandler.GetMultiplayerGames)
	protected.POST("/games/refresh", gameHandler.RefreshGames)
	protected.POST("/games/refresh-my-games", gameHandler.RefreshMyGames)
	protected.POST("/games/sync", gameHandler.StartBackgroundSync)
	protected.GET("/games/sync/status", gameHandler.GetSyncStatus)

	admin := protected.Group("/admin")
	admin.Use(settingsHandler.AdminMiddleware())
	admin.GET("/password-required", settingsHandler.CheckAdminPasswordRequired)
	admin.POST("/verify-password", settingsHandler.VerifyAdminPassword)
	admin.GET("/settings", settingsHandler.GetSettings)
	admin.PUT("/settings", settingsHandler.UpdateSettings)
	admin.POST("/credits/reset", settingsHandler.ResetAllCredits)
	admin.POST("/credits/give", settingsHandler.GiveEveryoneCredit)
	admin.POST("/votes/delete-all", settingsHandler.DeleteAllVotes)
	admin.POST("/games/invalidate-cache", gameHandler.InvalidateDBCache)
	admin.PUT("/games/:app_id/highlight", gameHandler.SetHighlight)
	admin.PUT("/votes/:id/invalidate", voteHandler.ToggleInvalidation)
	admin.GET("/users", settingsHandler.GetAllUsersForAdmin)
	admin.GET("/users/banned", settingsHandler.GetAllBannedUsers)
	admin.POST("/users/:id/kick", settingsHandler.KickUser)
	admin.POST("/users/:id/ban", settingsHandler.BanUser)
	admin.POST("/users/unban/:steam_id", settingsHandler.UnbanUser)
	return r
}

const (
	adminSteamID = "76561198000000100"
	aliceSteamID = "76561198000000001"
	bobSteamID   = "76561198000000002"
	carolSteamID = "76561198000000003"
)

// user inserts a user with the given credits whose last credit was just now,
// so no refill happens during the test unless it moves lastCreditAt.
func (e *testEnv) user(steamID, name string, credits int) *models.User {
	e.t.Helper()
	return e.userAt(steamID, name, credits, time.Now())
}

func (e *testEnv) userAt(steamID, name string, credits int, lastCreditAt time.Time) *models.User {
	e.t.Helper()
	u := &models.User{
		SteamID:      steamID,
		Username:     name,
		AvatarURL:    "https://avatars.test/" + name + "_full.jpg",
		AvatarSmall:  "https://avatars.test/" + name + ".jpg",
		ProfileURL:   "https://steamcommunity.com/id/" + name,
		Credits:      credits,
		LastCreditAt: lastCreditAt,
	}
	if err := e.users.Create(u); err != nil {
		e.t.Fatalf("Create user %s: %v", name, err)
	}
	return u
}

func (e *testEnv) token(u *models.User) string {
	e.t.Helper()
	tok, err := e.authH.GetJWTService().GenerateToken(u.SteamID, u.ID, u.Username)
	if err != nil {
		e.t.Fatalf("GenerateToken: %v", err)
	}
	return tok
}

func (e *testEnv) reloadUser(id uint64) *models.User {
	e.t.Helper()
	u, err := e.users.GetByID(id)
	if err != nil {
		e.t.Fatalf("GetByID(%d): %v", id, err)
	}
	return u
}

// do sends a request through the router. body is JSON-encoded unless it is
// a string, which is sent verbatim.
func (e *testEnv) do(method, path, token string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.doWith(method, path, token, body, nil)
}

// doWith is do with extra request headers.
func (e *testEnv) doWith(method, path, token string, body any, headers map[string]string) *httptest.ResponseRecorder {
	e.t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	default:
		data, err := json.Marshal(b)
		if err != nil {
			e.t.Fatal(err)
		}
		rd = bytes.NewReader(data)
	}
	req := httptest.NewRequest(method, backendURL+path, rd)
	if rd != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	return w
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %T from %q: %v", v, w.Body.String(), err)
	}
	return v
}

func wantStatus(t *testing.T, w *httptest.ResponseRecorder, code int) {
	t.Helper()
	if w.Code != code {
		t.Fatalf("status %d, want %d; body %s", w.Code, code, w.Body)
	}
}

func errorOf(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	return decode[struct {
		Error string `json:"error"`
	}](t, w).Error
}

// wsMessage is a hub message with the payload left raw.
type wsMessage struct {
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
}

// wsClient is a real WebSocket connection to the hub through /api/v1/ws.
type wsClient struct {
	t    *testing.T
	conn *gorillaws.Conn
}

func (e *testEnv) connectWS(u *models.User) *wsClient {
	e.t.Helper()
	srv := httptest.NewServer(e.router)
	e.t.Cleanup(srv.Close)

	before := e.hub.GetConnectedUserCount()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/v1/ws?token=" + url.QueryEscape(e.token(u))
	conn, _, err := gorillaws.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		e.t.Fatalf("dial websocket: %v", err)
	}
	e.t.Cleanup(func() { conn.Close() })

	// Registration happens on the hub goroutine; wait for it so no broadcast
	// sent by the test can overtake it.
	deadline := time.Now().Add(5 * time.Second)
	for e.hub.GetConnectedUserCount() <= before {
		if time.Now().After(deadline) {
			e.t.Fatal("websocket client was not registered with the hub")
		}
		time.Sleep(5 * time.Millisecond)
	}
	return &wsClient{t: e.t, conn: conn}
}

// next returns the next message of the given type, skipping others.
func (c *wsClient) next(msgType string) wsMessage {
	c.t.Helper()
	if err := c.conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		c.t.Fatal(err)
	}
	for {
		_, data, err := c.conn.ReadMessage()
		if err != nil {
			c.t.Fatalf("waiting for %q: %v", msgType, err)
		}
		var m wsMessage
		if err := json.Unmarshal(data, &m); err != nil {
			c.t.Fatalf("bad websocket message %q: %v", data, err)
		}
		if m.Type == msgType {
			return m
		}
	}
}

// claimsOf validates a token with the environment's JWT service.
func (e *testEnv) claimsOf(token string) *auth.Claims {
	e.t.Helper()
	c, err := e.authH.GetJWTService().ValidateToken(token)
	if err != nil {
		e.t.Fatalf("ValidateToken: %v", err)
	}
	return c
}
