package auth

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestMain routes the default transport through testTransport: openid-go
// uses http.DefaultClient, and hosts without a stub are refused, so no test
// reaches Steam.
func TestMain(m *testing.M) {
	log.SetOutput(io.Discard)
	testTransport.base = http.DefaultTransport
	http.DefaultTransport = testTransport
	os.Exit(m.Run())
}

type routingTransport struct {
	base   http.RoundTripper
	mu     sync.RWMutex
	routes map[string]*url.URL
}

var testTransport = &routingTransport{routes: map[string]*url.URL{}}

func (rt *routingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	rt.mu.RLock()
	target, ok := rt.routes[req.URL.Hostname()]
	rt.mu.RUnlock()
	if ok {
		r := req.Clone(req.Context())
		r.URL.Scheme, r.URL.Host, r.Host = target.Scheme, target.Host, target.Host
		return rt.base.RoundTrip(r)
	}
	if ip := net.ParseIP(req.URL.Hostname()); ip != nil && ip.IsLoopback() {
		return rt.base.RoundTrip(req)
	}
	return nil, fmt.Errorf("network access is disabled in tests: %s", req.URL.Host)
}

func route(t *testing.T, host string, h http.Handler) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	testTransport.mu.Lock()
	testTransport.routes[host] = u
	testTransport.mu.Unlock()
	t.Cleanup(func() {
		testTransport.mu.Lock()
		delete(testTransport.routes, host)
		testTransport.mu.Unlock()
	})
}

func xrds(endpoint string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<xrds:XRDS xmlns:xrds="xri://$xrds" xmlns="xri://$xrd*($v*2.0)"><XRD>
<Service priority="0"><Type>http://specs.openid.net/auth/2.0/server</Type><URI>` + endpoint + `</URI></Service>
</XRD></xrds:XRDS>`
}

// openIDProvider stubs an OpenID 2.0 provider on host: discovery documents
// under /openid and check_authentication at /openid/login.
func openIDProvider(t *testing.T, host string, valid bool) {
	t.Helper()
	endpoint := "https://" + host + "/openid/login"
	route(t, host, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/openid"):
			w.Header().Set("Content-Type", "application/xrds+xml")
			_, _ = w.Write([]byte(xrds(endpoint)))
		case r.Method == http.MethodPost && r.URL.Path == "/openid/login":
			_, _ = fmt.Fprintf(w, "ns:http://specs.openid.net/auth/2.0\nis_valid:%v\n", valid)
		default:
			http.NotFound(w, r)
		}
	}))
}

const (
	backend  = "https://rym.test"
	callback = backend + "/api/v1/auth/steam/callback"
	steamOP  = "https://steamcommunity.com/openid/login"
	aliceID  = "76561198000000001"
)

func callbackURL(t *testing.T, opEndpoint, claimedID string) string {
	t.Helper()
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	q := url.Values{
		"openid.ns":             {"http://specs.openid.net/auth/2.0"},
		"openid.mode":           {"id_res"},
		"openid.op_endpoint":    {opEndpoint},
		"openid.claimed_id":     {claimedID},
		"openid.identity":       {claimedID},
		"openid.return_to":      {callback},
		"openid.response_nonce": {time.Now().UTC().Format("2006-01-02T15:04:05Z") + hex.EncodeToString(b)},
		"openid.assoc_handle":   {"1234567890"},
		"openid.signed":         {"signed,op_endpoint,claimed_id,identity,return_to,response_nonce,assoc_handle"},
		"openid.sig":            {"c2ln"},
	}
	return callback + "?" + q.Encode()
}

func TestGetAuthURL(t *testing.T) {
	openIDProvider(t, "steamcommunity.com", true)

	got, err := NewSteamAuth(backend).GetAuthURL()
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(got)
	if u.Scheme+"://"+u.Host+u.Path != steamOP {
		t.Fatalf("auth URL %s does not point at %s", got, steamOP)
	}
	if u.Query().Get("openid.return_to") != callback || u.Query().Get("openid.mode") != "checkid_setup" {
		t.Fatalf("auth URL query = %v", u.Query())
	}
}

func TestGetAuthURLWithoutSteam(t *testing.T) {
	if _, err := NewSteamAuth(backend).GetAuthURL(); err == nil {
		t.Fatal("GetAuthURL succeeded without reaching Steam")
	}
}

func TestValidateCallbackAcceptsSteamAssertion(t *testing.T) {
	openIDProvider(t, "steamcommunity.com", true)

	id, err := NewSteamAuth(backend).ValidateCallback(callbackURL(t, steamOP, "https://steamcommunity.com/openid/id/"+aliceID))
	if err != nil || id != aliceID {
		t.Fatalf("ValidateCallback = %q, %v; want %s", id, err, aliceID)
	}
}

func TestValidateCallbackRejects(t *testing.T) {
	steamClaim := "https://steamcommunity.com/openid/id/" + aliceID
	cases := []struct {
		name  string
		setup func(t *testing.T)
		url   func(t *testing.T) string
	}{
		{
			name:  "Steam says the signature is invalid",
			setup: func(t *testing.T) { openIDProvider(t, "steamcommunity.com", false) },
			url:   func(t *testing.T) string { return callbackURL(t, steamOP, steamClaim) },
		},
		{
			// Another provider vouches for a Steam identity: discovery on the
			// claimed ID points at Steam, not at that provider.
			name: "foreign provider asserts a Steam ID",
			setup: func(t *testing.T) {
				openIDProvider(t, "steamcommunity.com", false)
				openIDProvider(t, "evil.example", true)
			},
			url: func(t *testing.T) string { return callbackURL(t, "https://evil.example/openid/login", steamClaim) },
		},
		{
			// A fully valid OpenID login, but not one from Steam.
			name:  "identity outside steamcommunity.com",
			setup: func(t *testing.T) { openIDProvider(t, "evil.example", true) },
			url: func(t *testing.T) string {
				return callbackURL(t, "https://evil.example/openid/login", "https://evil.example/openid/id/"+aliceID)
			},
		},
		{
			name:  "malformed Steam ID",
			setup: func(t *testing.T) { openIDProvider(t, "steamcommunity.com", true) },
			url: func(t *testing.T) string {
				return callbackURL(t, steamOP, "https://steamcommunity.com/openid/id/7656119800000000x")
			},
		},
		{
			name:  "cancelled login",
			setup: func(t *testing.T) {},
			url:   func(t *testing.T) string { return callback + "?openid.mode=cancel" },
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.setup(t)
			if id, err := NewSteamAuth(backend).ValidateCallback(tc.url(t)); err == nil {
				t.Fatalf("accepted, Steam ID %q", id)
			}
		})
	}
}

func TestValidateCallbackRejectsReplay(t *testing.T) {
	openIDProvider(t, "steamcommunity.com", true)
	s := NewSteamAuth(backend)
	u := callbackURL(t, steamOP, "https://steamcommunity.com/openid/id/"+aliceID)

	if _, err := s.ValidateCallback(u); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ValidateCallback(u); err == nil {
		t.Fatal("replayed assertion accepted")
	}
}

func TestExtractSteamID(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"https://steamcommunity.com/openid/id/76561198012345678", "76561198012345678", true},
		{"http://steamcommunity.com/openid/id/76561198012345678", "76561198012345678", true},
		{"https://steamcommunity.com/openid/id/7656119801234567", "", false},
		{"https://steamcommunity.com/openid/id/765611980123456789", "", false},
		{"https://steamcommunity.com/openid/id/76561198012345678/", "", false},
		{"https://steamcommunity.com.evil.example/openid/id/76561198012345678", "", false},
		{"https://evil.example/steamcommunity.com/openid/id/76561198012345678", "", false},
		{"https://steamcommunityXcom/openid/id/76561198012345678", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		got, err := extractSteamID(tc.in)
		if (err == nil) != tc.ok || got != tc.want {
			t.Errorf("extractSteamID(%q) = %q, %v; want %q, ok=%v", tc.in, got, err, tc.want, tc.ok)
		}
	}
}

func TestParseSteamID64(t *testing.T) {
	cases := []struct {
		in, want string
		ok       bool
	}{
		{"76561198012345678", "76561198012345678", true},
		{"  76561198012345678\n", "76561198012345678", true},
		{"7656119801234567", "", false},
		{"7656119801234567a", "", false},
		{"-7656119801234567", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		got, err := ParseSteamID64(tc.in)
		if (err == nil) != tc.ok || got != tc.want {
			t.Errorf("ParseSteamID64(%q) = %q, %v; want %q, ok=%v", tc.in, got, err, tc.want, tc.ok)
		}
	}
}

// The callback is verified against the same URL the login sent to Steam as
// return_to, plus the query Steam appended.
func TestCallbackURLMatchesReturnTo(t *testing.T) {
	openIDProvider(t, "steamcommunity.com", true)
	s := NewSteamAuth(backend)

	authURL, err := s.GetAuthURL()
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(authURL)
	if returnTo := u.Query().Get("openid.return_to"); returnTo != s.CallbackURL("") {
		t.Fatalf("return_to %q != CallbackURL %q", returnTo, s.CallbackURL(""))
	}
	if got := s.CallbackURL("openid.mode=id_res&x=1"); got != callback+"?openid.mode=id_res&x=1" {
		t.Fatalf("CallbackURL = %s", got)
	}
}
