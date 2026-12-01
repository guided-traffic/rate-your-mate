package handlers

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/guided-traffic/rate-your-mate/backend/config"
)

const (
	steamCommunity = "steamcommunity.com"
	opEndpoint     = "https://steamcommunity.com/openid/login"
	callbackPath   = "/api/v1/auth/steam/callback"
)

const xrdsServer = `<?xml version="1.0" encoding="UTF-8"?>
<xrds:XRDS xmlns:xrds="xri://$xrds" xmlns="xri://$xrd*($v*2.0)">
  <XRD>
    <Service priority="0">
      <Type>http://specs.openid.net/auth/2.0/server</Type>
      <URI>` + opEndpoint + `</URI>
    </Service>
  </XRD>
</xrds:XRDS>`

// steamOpenID is a stand-in for Steam's OpenID 2.0 provider: it serves the
// XRDS discovery documents and answers check_authentication requests.
type steamOpenID struct {
	valid  atomic.Bool
	checks atomic.Int32
}

func stubSteamOpenID(t *testing.T) *steamOpenID {
	t.Helper()
	op := &steamOpenID{}
	op.valid.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && (r.URL.Path == "/openid" || strings.HasPrefix(r.URL.Path, "/openid/id/")):
			w.Header().Set("Content-Type", "application/xrds+xml")
			_, _ = w.Write([]byte(xrdsServer))
		case r.Method == http.MethodPost && r.URL.Path == "/openid/login":
			if err := r.ParseForm(); err != nil || r.PostForm.Get("openid.mode") != "check_authentication" {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			op.checks.Add(1)
			_, _ = fmt.Fprintf(w, "ns:http://specs.openid.net/auth/2.0\nis_valid:%v\n", op.valid.Load())
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	route(t, steamCommunity, srv)
	return op
}

// assertion builds the query Steam appends to return_to for steamID.
func assertion(t *testing.T, steamID, returnTo string) url.Values {
	t.Helper()
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	claimed := "https://steamcommunity.com/openid/id/" + steamID
	return url.Values{
		"openid.ns":             {"http://specs.openid.net/auth/2.0"},
		"openid.mode":           {"id_res"},
		"openid.op_endpoint":    {opEndpoint},
		"openid.claimed_id":     {claimed},
		"openid.identity":       {claimed},
		"openid.return_to":      {returnTo},
		"openid.response_nonce": {time.Now().UTC().Format("2006-01-02T15:04:05Z") + hex.EncodeToString(b)},
		"openid.assoc_handle":   {"1234567890"},
		"openid.signed":         {"signed,op_endpoint,claimed_id,identity,return_to,response_nonce,assoc_handle"},
		"openid.sig":            {"c2lnbmF0dXJl"},
	}
}

// callback replays Steam's redirect back to the backend and returns the
// frontend redirect target.
func (e *testEnv) callback(q url.Values) *url.URL {
	e.t.Helper()
	w := e.do(http.MethodGet, callbackPath+"?"+q.Encode(), "", nil)
	wantStatus(e.t, w, http.StatusTemporaryRedirect)
	loc, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		e.t.Fatal(err)
	}
	if loc.Scheme+"://"+loc.Host != e.cfg.FrontendURL || loc.Path != "/auth/callback" {
		e.t.Fatalf("redirect to %s, want %s/auth/callback", loc, e.cfg.FrontendURL)
	}
	return loc
}

func TestSteamLoginRedirectsToSteam(t *testing.T) {
	e := newEnv(t)
	stubSteamOpenID(t)

	w := e.do(http.MethodGet, "/api/v1/auth/steam", "", nil)
	wantStatus(t, w, http.StatusTemporaryRedirect)
	loc, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if loc.Scheme+"://"+loc.Host+loc.Path != opEndpoint {
		t.Fatalf("redirect to %s, want %s", loc, opEndpoint)
	}
	q := loc.Query()
	if q.Get("openid.mode") != "checkid_setup" || q.Get("openid.return_to") != backendURL+callbackPath ||
		q.Get("openid.claimed_id") != "http://specs.openid.net/auth/2.0/identifier_select" {
		t.Fatalf("redirect query = %v", q)
	}
}

func TestSteamLoginWithoutSteamFails(t *testing.T) {
	e := newEnv(t) // steamcommunity.com is not routed: discovery fails
	w := e.do(http.MethodGet, "/api/v1/auth/steam", "", nil)
	wantStatus(t, w, http.StatusInternalServerError)
}

func TestSteamCallbackCreatesUserAndIssuesToken(t *testing.T) {
	e := newEnv(t)
	op := stubSteamOpenID(t)

	loc := e.callback(assertion(t, aliceSteamID, backendURL+callbackPath))
	q := loc.Query()
	if q.Get("error") != "" {
		t.Fatalf("login failed: %s", q.Get("error"))
	}
	if op.checks.Load() != 1 {
		t.Fatalf("check_authentication calls = %d, want 1", op.checks.Load())
	}

	u, err := e.users.GetBySteamID(aliceSteamID)
	if err != nil || u == nil {
		t.Fatalf("user not created: %v", err)
	}
	// Without STEAM_API_KEY the name is derived from the Steam ID.
	if u.Username != "Player_0001" || q.Get("username") != "Player_0001" || u.Credits != 0 {
		t.Fatalf("user = %+v, redirect username %q", u, q.Get("username"))
	}
	claims := e.claimsOf(q.Get("token"))
	if claims.SteamID != aliceSteamID || claims.UserID != u.ID || claims.Username != "Player_0001" {
		t.Fatalf("token claims = %+v", claims)
	}

	// The token works for the API.
	w := e.do(http.MethodGet, "/api/v1/auth/me", q.Get("token"), nil)
	wantStatus(t, w, http.StatusOK)

	// A second login finds the same user.
	loc = e.callback(assertion(t, aliceSteamID, backendURL+callbackPath))
	if e.claimsOf(loc.Query().Get("token")).UserID != u.ID {
		t.Fatal("second login created another user")
	}
	if all, _ := e.users.GetAll(); len(all) != 1 {
		t.Fatalf("users = %d, want 1", len(all))
	}
}

func TestSteamCallbackRejects(t *testing.T) {
	cases := []struct {
		name    string
		cfg     func(*config.Config)
		setup   func(*testEnv, *steamOpenID)
		query   func(t *testing.T) url.Values
		wantErr string
	}{
		{
			name:    "provider says invalid",
			setup:   func(_ *testEnv, op *steamOpenID) { op.valid.Store(false) },
			query:   func(t *testing.T) url.Values { return assertion(t, aliceSteamID, backendURL+callbackPath) },
			wantErr: "Steam authentication failed",
		},
		{
			name:    "cancelled at Steam",
			query:   func(t *testing.T) url.Values { return url.Values{"openid.mode": {"cancel"}} },
			wantErr: "Steam authentication failed",
		},
		{
			name: "return_to for another site",
			query: func(t *testing.T) url.Values {
				return assertion(t, aliceSteamID, "https://evil.example"+callbackPath)
			},
			wantErr: "Steam authentication failed",
		},
		{
			name: "claimed id not a Steam ID",
			query: func(t *testing.T) url.Values {
				q := assertion(t, aliceSteamID, backendURL+callbackPath)
				q.Set("openid.claimed_id", "https://steamcommunity.com/openid/id/123")
				q.Set("openid.identity", "https://steamcommunity.com/openid/id/123")
				return q
			},
			wantErr: "Steam authentication failed",
		},
		{
			name: "stale nonce",
			query: func(t *testing.T) url.Values {
				q := assertion(t, aliceSteamID, backendURL+callbackPath)
				q.Set("openid.response_nonce", time.Now().Add(-10*time.Minute).UTC().Format("2006-01-02T15:04:05Z")+"abc")
				return q
			},
			wantErr: "Steam authentication failed",
		},
		{
			name:    "banned by configuration",
			cfg:     func(c *config.Config) { c.BannedSteamIDs = []string{aliceSteamID} },
			query:   func(t *testing.T) url.Values { return assertion(t, aliceSteamID, backendURL+callbackPath) },
			wantErr: "Dein Account wurde gesperrt",
		},
		{
			name: "banned by an admin",
			setup: func(e *testEnv, _ *steamOpenID) {
				if err := e.users.BanUser(aliceSteamID, "alice", "", adminSteamID); err != nil {
					e.t.Fatal(err)
				}
			},
			query:   func(t *testing.T) url.Values { return assertion(t, aliceSteamID, backendURL+callbackPath) },
			wantErr: "Dein Account wurde gesperrt",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var opts []func(*config.Config)
			if tc.cfg != nil {
				opts = append(opts, tc.cfg)
			}
			e := newEnv(t, opts...)
			op := stubSteamOpenID(t)
			if tc.setup != nil {
				tc.setup(e, op)
			}

			q := e.callback(tc.query(t)).Query()
			if q.Get("error") != tc.wantErr || q.Get("token") != "" {
				t.Fatalf("redirect query = %v, want error %q and no token", q, tc.wantErr)
			}
			if u, _ := e.users.GetBySteamID(aliceSteamID); u != nil {
				t.Fatalf("rejected login created user %+v", u)
			}
		})
	}
}

// A captured Steam response must not log anybody in a second time.
func TestSteamCallbackRejectsReplayedAssertion(t *testing.T) {
	e := newEnv(t)
	stubSteamOpenID(t)
	q := assertion(t, aliceSteamID, backendURL+callbackPath)

	if first := e.callback(q).Query(); first.Get("token") == "" {
		t.Fatalf("first login failed: %v", first)
	}
	if second := e.callback(q).Query(); second.Get("token") != "" || second.Get("error") != "Steam authentication failed" {
		t.Fatalf("replay accepted: %v", second)
	}
}

func TestSteamCallbackWithSteamProfile(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.SteamAPIKey = "test-key" })
	stubSteamOpenID(t)

	var gotKey, gotIDs string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ISteamUser/GetPlayerSummaries/v2/" {
			http.NotFound(w, r)
			return
		}
		gotKey, gotIDs = r.URL.Query().Get("key"), r.URL.Query().Get("steamids")
		_, _ = fmt.Fprintf(w, `{"response":{"players":[{"steamid":%q,"personaname":"Alice the Great",
			"profileurl":"https://steamcommunity.com/id/alice/","avatarfull":"https://avatars.steamstatic.com/abc_full.jpg"}]}}`, aliceSteamID)
	}))
	t.Cleanup(api.Close)
	route(t, "api.steampowered.com", api)

	avatars := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("AVATAR"))
	}))
	t.Cleanup(avatars.Close)
	route(t, "avatars.steamstatic.com", avatars)

	q := e.callback(assertion(t, aliceSteamID, backendURL+callbackPath)).Query()
	if gotKey != "test-key" || gotIDs != aliceSteamID {
		t.Fatalf("GetPlayerSummaries key=%q steamids=%q", gotKey, gotIDs)
	}
	u, _ := e.users.GetBySteamID(aliceSteamID)
	if u == nil || u.Username != "Alice the Great" || u.ProfileURL != "https://steamcommunity.com/id/alice/" {
		t.Fatalf("user = %+v", u)
	}
	// The avatar is served from the local cache, not hot-linked from Steam.
	filename := e.avatars.GetAvatarFilename(aliceSteamID, "https://avatars.steamstatic.com/abc_full.jpg")
	wantAvatar := backendURL + "/api/v1/avatars/" + filename
	if u.AvatarURL != wantAvatar || u.AvatarSmall != wantAvatar || q.Get("avatar") != wantAvatar {
		t.Fatalf("avatar = %q / %q / redirect %q, want %q", u.AvatarURL, u.AvatarSmall, q.Get("avatar"), wantAvatar)
	}
	w := e.do(http.MethodGet, "/api/v1/avatars/"+filename, "", nil)
	wantStatus(t, w, http.StatusOK)
	if w.Body.String() != "AVATAR" {
		t.Fatalf("cached avatar = %q", w.Body)
	}
}

func TestMe(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.CreditMax = 5 })
	admin := e.user(adminSteamID, "admin", 0)
	// 3.5 intervals since the last credit: three are due, half an interval to the next.
	alice := e.userAt(aliceSteamID, "alice", 1, time.Now().Add(-35*time.Minute))

	type meResponse struct {
		User struct {
			ID                    uint64 `json:"id"`
			SteamID               string `json:"steam_id"`
			Credits               int    `json:"credits"`
			SecondsUntilCredit    int    `json:"seconds_until_credit"`
			CreditIntervalSeconds int    `json:"credit_interval_seconds"`
			CreditMax             int    `json:"credit_max"`
			IsAdmin               bool   `json:"is_admin"`
		} `json:"user"`
	}

	w := e.do(http.MethodGet, "/api/v1/auth/me", e.token(alice), nil)
	wantStatus(t, w, http.StatusOK)
	me := decode[meResponse](t, w).User
	if me.ID != alice.ID || me.SteamID != aliceSteamID || me.Credits != 4 || me.IsAdmin ||
		me.CreditIntervalSeconds != 600 || me.CreditMax != 5 {
		t.Fatalf("me = %+v", me)
	}
	if me.SecondsUntilCredit < 290 || me.SecondsUntilCredit > 300 {
		t.Fatalf("seconds_until_credit = %d, want about 300", me.SecondsUntilCredit)
	}
	if got := e.reloadUser(alice.ID).Credits; got != 4 {
		t.Fatalf("stored credits = %d, want 4", got)
	}

	if me := decode[meResponse](t, e.do(http.MethodGet, "/api/v1/auth/me", e.token(admin), nil)).User; !me.IsAdmin {
		t.Fatalf("admin me = %+v", me)
	}

	// A token for a user that no longer exists is refused by the middleware.
	if err := e.users.DeleteByID(alice.ID); err != nil {
		t.Fatal(err)
	}
	wantStatus(t, e.do(http.MethodGet, "/api/v1/auth/me", e.token(alice), nil), http.StatusUnauthorized)
	wantStatus(t, e.do(http.MethodGet, "/api/v1/auth/me", "", nil), http.StatusUnauthorized)
}

func TestLogout(t *testing.T) {
	e := newEnv(t)
	w := e.do(http.MethodPost, "/api/v1/auth/logout", "", nil)
	wantStatus(t, w, http.StatusOK)
}
