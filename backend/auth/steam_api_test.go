package auth

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

type apiStub struct {
	mu       sync.Mutex
	requests []string
	handler  http.HandlerFunc
}

func (s *apiStub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.requests = append(s.requests, r.Method+" "+r.Host+r.URL.Path+"?"+r.URL.RawQuery)
	s.mu.Unlock()
	s.handler(w, r)
}

func (s *apiStub) calls() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.requests...)
}

// stubSteamAPI routes api.steampowered.com to handler.
func stubSteamAPI(t *testing.T, handler http.HandlerFunc) *apiStub {
	t.Helper()
	s := &apiStub{handler: handler}
	route(t, "api.steampowered.com", s)
	return s
}

func TestGetPlayerSummaries(t *testing.T) {
	stub := stubSteamAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ISteamUser/GetPlayerSummaries/v2/" {
			http.NotFound(w, r)
			return
		}
		var players []string
		for _, id := range strings.Split(r.URL.Query().Get("steamids"), ",") {
			players = append(players, fmt.Sprintf(`{"steamid":%q,"personaname":"p%s","avatarfull":"https://a/%s.jpg","profileurl":"https://p/%s"}`, id, id[13:], id, id))
		}
		_, _ = fmt.Fprintf(w, `{"response":{"players":[%s]}}`, strings.Join(players, ","))
	})
	c := NewSteamAPIClient("k3y")

	players, err := c.GetPlayerSummaries([]string{"76561198000000001", "FAKE_1", "76561198000000002"})
	if err != nil {
		t.Fatal(err)
	}
	if len(players) != 2 || players[0].SteamID != "76561198000000001" || players[0].PersonaName != "p0001" || players[1].AvatarFull != "https://a/76561198000000002.jpg" {
		t.Fatalf("players = %+v", players)
	}
	// Fake development users are not sent to Steam.
	if calls := stub.calls(); len(calls) != 1 || !strings.Contains(calls[0], "key=k3y&steamids=76561198000000001,76561198000000002") {
		t.Fatalf("requests = %v", calls)
	}

	p, err := c.GetPlayerSummary("76561198000000002")
	if err != nil || p.PersonaName != "p0002" {
		t.Fatalf("GetPlayerSummary = %+v, %v", p, err)
	}
}

func TestGetPlayerSummariesWithoutRequest(t *testing.T) {
	stub := stubSteamAPI(t, func(w http.ResponseWriter, r *http.Request) { t.Errorf("unexpected request %s", r.URL) })

	if players, err := NewSteamAPIClient("k").GetPlayerSummaries([]string{"FAKE_1", "FAKE_2"}); err != nil || len(players) != 0 {
		t.Fatalf("only fake users: %v, %v", players, err)
	}
	if _, err := NewSteamAPIClient("k").GetPlayerSummaries(nil); err == nil {
		t.Fatal("empty ID list accepted")
	}
	if _, err := NewSteamAPIClient("").GetPlayerSummaries([]string{"76561198000000001"}); err == nil {
		t.Fatal("call without API key accepted")
	}
	if _, err := NewSteamAPIClient("k").GetPlayerSummary("FAKE_9"); err == nil {
		t.Fatal("fake user summary returned")
	}
	ids := make([]string, 101)
	for i := range ids {
		ids[i] = fmt.Sprintf("765611980000%05d", i)
	}
	if _, err := NewSteamAPIClient("k").GetPlayerSummaries(ids); err == nil {
		t.Fatal("101 IDs accepted")
	}
	if n := len(stub.calls()); n != 0 {
		t.Fatalf("%d requests made", n)
	}
}

func TestGetPlayerSummariesErrors(t *testing.T) {
	cases := []struct {
		name    string
		handler http.HandlerFunc
		want    string
	}{
		{"forbidden", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) }, "status 403"},
		{"broken JSON", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"response":`)) }, "parse"},
		{"no such player", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"response":{"players":[]}}`)) }, "player not found"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stubSteamAPI(t, tc.handler)
			_, err := NewSteamAPIClient("k").GetPlayerSummary("76561198000000001")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestCheckConnectivity(t *testing.T) {
	cases := []struct {
		name          string
		key           string
		communityCode int
		apiCode       int
		wantErr       string
		wantAPICall   bool
	}{
		{"all reachable", "k", 200, 200, "", true},
		{"no key skips the Web API", "", 200, 0, "", false},
		{"community down", "k", 503, 200, "Steam Community returned status 503", false},
		{"invalid key", "k", 200, 403, "invalid or unauthorized", true},
		{"unauthorized key", "k", 200, 401, "invalid or unauthorized", true},
		{"web API error", "k", 200, 500, "Steam Web API returned status 500", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			community := &apiStub{handler: func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(tc.communityCode) }}
			route(t, "steamcommunity.com", community)
			api := stubSteamAPI(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(tc.apiCode) })

			err := NewSteamAPIClient(tc.key).CheckConnectivity()
			if tc.wantErr == "" && err != nil {
				t.Fatalf("err = %v", err)
			}
			if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("err = %v, want %q", err, tc.wantErr)
			}
			if calls := community.calls(); len(calls) != 1 || !strings.HasPrefix(calls[0], "HEAD ") || !strings.Contains(calls[0], "/openid") {
				t.Fatalf("community requests = %v", calls)
			}
			if got := len(api.calls()) == 1; got != tc.wantAPICall {
				t.Fatalf("Web API called = %v, want %v (%v)", got, tc.wantAPICall, api.calls())
			}
		})
	}
}

func TestCheckConnectivityUnreachable(t *testing.T) {
	// No stub routed: the transport refuses the request like a network error.
	if err := NewSteamAPIClient("k").CheckConnectivity(); err == nil || !strings.Contains(err.Error(), "cannot reach Steam Community") {
		t.Fatalf("err = %v", err)
	}
}

func TestAvatarHelpers(t *testing.T) {
	def := "https://avatars.steamstatic.com/fef49e7fa7e1997310d705b2a6158ff8dc1cdfeb_full.jpg"
	custom := "https://avatars.steamstatic.com/0123456789abcdef_full.jpg"

	if !IsDefaultAvatar(def) || IsDefaultAvatar(custom) || IsDefaultAvatar("") {
		t.Fatal("IsDefaultAvatar wrong")
	}
	fallback := GenerateFallbackAvatar("alice")
	if fallback != "https://api.dicebear.com/7.x/pixel-art/svg?seed=alice" {
		t.Fatalf("fallback = %s", fallback)
	}
	if got := GetAvatarOrFallback(custom, "alice"); got != custom {
		t.Fatalf("custom avatar replaced: %s", got)
	}
	if got := GetAvatarOrFallback(def, "alice"); got != fallback {
		t.Fatalf("default avatar kept: %s", got)
	}
	if got := GetAvatarOrFallback("", "alice"); got != fallback {
		t.Fatalf("missing avatar: %s", got)
	}
	if !NewSteamAPIClient("k").IsConfigured() || NewSteamAPIClient("").IsConfigured() {
		t.Fatal("IsConfigured wrong")
	}
}

func TestGenerateTokenClaims(t *testing.T) {
	svc := NewJWTService("s", 3, nil)
	before := time.Now().Add(-time.Second)
	tok, err := svc.GenerateToken("76561198000000001", 7, "alice")
	if err != nil {
		t.Fatal(err)
	}
	c, err := svc.ValidateToken(tok)
	if err != nil {
		t.Fatal(err)
	}
	if c.UserID != 7 || c.Username != "alice" || c.Subject != "76561198000000001" {
		t.Fatalf("claims = %+v", c)
	}
	exp := c.ExpiresAt.Time
	if exp.Before(before.AddDate(0, 0, 3)) || exp.After(time.Now().AddDate(0, 0, 3).Add(time.Second)) {
		t.Fatalf("expires %v, want 3 days from now", exp)
	}

	// The signature covers the claims: a token from another secret is refused.
	if _, err := NewJWTService("other", 3, nil).ValidateToken(tok); err == nil {
		t.Fatal("token accepted with another secret")
	}
	// Only HMAC is accepted.
	none, _ := jwt.NewWithClaims(jwt.SigningMethodNone, c).SignedString(jwt.UnsafeAllowNoneSignatureType)
	if _, err := svc.ValidateToken(none); err == nil {
		t.Fatal("alg none accepted")
	}
}

// Characters with a meaning in URLs stay part of the seed.
func TestGenerateFallbackAvatarEscapesUsername(t *testing.T) {
	got := GenerateFallbackAvatar("Tom & Jerry #1?x=y")
	if got != "https://api.dicebear.com/7.x/pixel-art/svg?seed=Tom+%26+Jerry+%231%3Fx%3Dy" {
		t.Fatalf("fallback = %s", got)
	}
}
