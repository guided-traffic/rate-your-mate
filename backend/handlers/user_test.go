package handlers

import (
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/guided-traffic/rate-your-mate/backend/models"
)

// publicUserKeys is the complete set of fields a user listing may expose.
// Credits, timestamps and anything added to models.User later must not leak.
var publicUserKeys = []string{"avatar_small", "avatar_url", "id", "profile_url", "steam_id", "username"}

func keysOf(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func sameKeys(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestGetAllUsersExposesOnlyPublicFields(t *testing.T) {
	e := newEnv(t)
	bob := e.user(bobSteamID, "bob", 7)
	alice := e.user(aliceSteamID, "alice", 3)

	w := e.do(http.MethodGet, "/api/v1/users", e.token(alice), nil)
	wantStatus(t, w, http.StatusOK)
	users := decode[struct {
		Users []map[string]any `json:"users"`
	}](t, w).Users
	if len(users) != 2 {
		t.Fatalf("got %d users", len(users))
	}
	for _, u := range users {
		if got := keysOf(u); !sameKeys(got, publicUserKeys) {
			t.Fatalf("user fields = %v, want %v", got, publicUserKeys)
		}
	}
	// Ordered by username.
	if users[0]["username"] != "alice" || users[1]["username"] != "bob" {
		t.Fatalf("order = %v, %v", users[0]["username"], users[1]["username"])
	}
	if users[1]["steam_id"] != bob.SteamID || users[1]["avatar_small"] != bob.AvatarSmall || users[1]["profile_url"] != bob.ProfileURL {
		t.Fatalf("bob = %v", users[1])
	}
}

func TestGetOthersExcludesCaller(t *testing.T) {
	e := newEnv(t)
	alice := e.user(aliceSteamID, "alice", 0)
	e.user(bobSteamID, "bob", 0)
	e.user(carolSteamID, "carol", 0)

	users := decode[struct {
		Users []models.PublicUser `json:"users"`
	}](t, e.do(http.MethodGet, "/api/v1/users/others", e.token(alice), nil)).Users
	if len(users) != 2 || users[0].Username != "bob" || users[1].Username != "carol" {
		t.Fatalf("others = %+v", users)
	}
}

// A lone user gets an empty list, not null.
func TestGetOthersAloneIsEmptyList(t *testing.T) {
	e := newEnv(t)
	solo := e.user(aliceSteamID, "alice", 0)
	w := e.do(http.MethodGet, "/api/v1/users/others", e.token(solo), nil)
	wantStatus(t, w, http.StatusOK)
	if w.Body.String() != `{"users":[]}` {
		t.Fatalf("body = %s", w.Body)
	}
}

func TestGetUserByID(t *testing.T) {
	e := newEnv(t)
	alice := e.user(aliceSteamID, "alice", 9)
	tok := e.token(alice)

	w := e.do(http.MethodGet, "/api/v1/users/1", tok, nil)
	wantStatus(t, w, http.StatusOK)
	u := decode[struct {
		User map[string]any `json:"user"`
	}](t, w).User
	if got := keysOf(u); !sameKeys(got, publicUserKeys) {
		t.Fatalf("user fields = %v", got)
	}
	if u["username"] != "alice" {
		t.Fatalf("user = %v", u)
	}

	wantStatus(t, e.do(http.MethodGet, "/api/v1/users/999", tok, nil), http.StatusNotFound)
	wantStatus(t, e.do(http.MethodGet, "/api/v1/users/abc", tok, nil), http.StatusBadRequest)
	wantStatus(t, e.do(http.MethodGet, "/api/v1/users/-1", tok, nil), http.StatusBadRequest)
	wantStatus(t, e.do(http.MethodGet, "/api/v1/users/1", "", nil), http.StatusUnauthorized)
}

func TestServeAvatar(t *testing.T) {
	e := newEnv(t)
	dir := e.avatars.GetBaseDir()
	jpg := aliceSteamID + "_abc123.jpg"
	svg := aliceSteamID + "_def456.svg"
	if err := os.WriteFile(filepath.Join(dir, jpg), []byte("JPEGDATA"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, svg), []byte("<svg/>"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A file next to the avatar directory must never be reachable.
	if err := os.WriteFile(filepath.Join(e.dataRoot, "secret_x.jpg"), []byte("SECRET"), 0o644); err != nil {
		t.Fatal(err)
	}

	w := e.do(http.MethodGet, "/api/v1/avatars/"+jpg, "", nil)
	wantStatus(t, w, http.StatusOK)
	if w.Body.String() != "JPEGDATA" || w.Header().Get("Content-Type") != "image/jpeg" ||
		w.Header().Get("Cache-Control") != "public, max-age=604800" {
		t.Fatalf("jpg: body %q, headers %v", w.Body, w.Header())
	}

	w = e.do(http.MethodGet, "/api/v1/avatars/"+svg, "", nil)
	wantStatus(t, w, http.StatusOK)
	if w.Header().Get("Content-Type") != "image/svg+xml" {
		t.Fatalf("svg content type = %q", w.Header().Get("Content-Type"))
	}

	cases := []struct {
		name string
		path string
		code int
	}{
		{"no underscore", "/api/v1/avatars/avatar.jpg", http.StatusBadRequest},
		{"wrong extension", "/api/v1/avatars/" + aliceSteamID + "_abc123.png", http.StatusBadRequest},
		{"not cached", "/api/v1/avatars/" + aliceSteamID + "_missing.jpg", http.StatusNotFound},
		{"dot-dot in name", "/api/v1/avatars/.._secret_x.jpg", http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := e.do(http.MethodGet, tc.path, "", nil)
			wantStatus(t, w, tc.code)
		})
	}

	// Encoded slashes must not let a request climb out of the avatar directory.
	for _, p := range []string{
		"/api/v1/avatars/..%2fsecret_x.jpg",
		"/api/v1/avatars/..%2F..%2Fsecret_x.jpg",
		"/api/v1/avatars/%2e%2e%2fsecret_x.jpg",
	} {
		w := e.do(http.MethodGet, p, "", nil)
		if w.Code == http.StatusOK || w.Body.String() == "SECRET" {
			t.Fatalf("%s: status %d, body %q", p, w.Code, w.Body)
		}
	}
}

func TestGetAchievements(t *testing.T) {
	e := newEnv(t)

	w := e.do(http.MethodGet, "/api/v1/achievements", "", nil)
	wantStatus(t, w, http.StatusOK)
	got := decode[struct {
		Achievements []models.Achievement `json:"achievements"`
		Positive     []models.Achievement `json:"positive"`
		Negative     []models.Achievement `json:"negative"`
	}](t, w)
	if len(got.Achievements) != len(models.Achievements) || len(got.Positive)+len(got.Negative) != len(models.Achievements) {
		t.Fatalf("counts: all %d, positive %d, negative %d", len(got.Achievements), len(got.Positive), len(got.Negative))
	}
	for _, a := range got.Positive {
		if !a.IsPositive {
			t.Fatalf("%s listed as positive", a.ID)
		}
	}
	for _, a := range got.Negative {
		if a.IsPositive {
			t.Fatalf("%s listed as negative", a.ID)
		}
	}

	w = e.do(http.MethodGet, "/api/v1/achievements/toxic", "", nil)
	wantStatus(t, w, http.StatusOK)
	if a := decode[struct {
		Achievement models.Achievement `json:"achievement"`
	}](t, w).Achievement; a.ID != "toxic" || a.IsPositive {
		t.Fatalf("achievement = %+v", a)
	}
	wantStatus(t, e.do(http.MethodGet, "/api/v1/achievements/nope", "", nil), http.StatusNotFound)
}

func TestWebSocketEndpoint(t *testing.T) {
	e := newEnv(t)
	alice := e.user(aliceSteamID, "alice", 0)

	wantStatus(t, e.do(http.MethodGet, "/api/v1/ws", "", nil), http.StatusUnauthorized)
	wantStatus(t, e.do(http.MethodGet, "/api/v1/ws?token=garbage", "", nil), http.StatusUnauthorized)

	status := func() int {
		w := e.do(http.MethodGet, "/api/v1/ws/status", e.token(alice), nil)
		wantStatus(t, w, http.StatusOK)
		return decode[struct {
			Connected int `json:"connected_users"`
		}](t, w).Connected
	}
	if n := status(); n != 0 {
		t.Fatalf("connected before dial = %d", n)
	}
	e.connectWS(alice)
	if n := status(); n != 1 {
		t.Fatalf("connected after dial = %d", n)
	}
	wantStatus(t, e.do(http.MethodGet, "/api/v1/ws/status", "", nil), http.StatusUnauthorized)
}
