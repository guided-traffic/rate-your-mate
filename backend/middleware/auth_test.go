package middleware

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/guided-traffic/rate-your-mate/backend/auth"
)

const (
	testSecret  = "middleware-test-secret"
	allowedID   = "76561198000000001"
	bannedSteam = "76561198000000666"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(m.Run())
}

func isBanned(steamID string) bool { return steamID == bannedSteam }

// fakeAccounts answers IsAccountActive from a fixed result and records calls.
type fakeAccounts struct {
	active bool
	err    error
	calls  []string
}

func (f *fakeAccounts) IsAccountActive(userID uint64, steamID string) (bool, error) {
	f.calls = append(f.calls, fmt.Sprintf("%d/%s", userID, steamID))
	return f.active, f.err
}

// newRouter returns a router with AuthMiddleware in front of a handler that
// echoes what the middleware put into the context.
func newRouter(svc *auth.JWTService) (*gin.Engine, *bool) {
	return newRouterWith(svc, &fakeAccounts{active: true})
}

func newRouterWith(svc *auth.JWTService, accounts AccountChecker) (*gin.Engine, *bool) {
	reached := new(bool)
	r := gin.New()
	r.GET("/protected", AuthMiddleware(svc, accounts), func(c *gin.Context) {
		*reached = true
		claims, okClaims := GetClaims(c)
		userID, okUser := GetUserID(c)
		steamID, okSteam := GetSteamID(c)
		if !okClaims || !okUser || !okSteam {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "claims missing in context"})
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"user_id":  userID,
			"steam_id": steamID,
			"username": claims.Username,
		})
	})
	return r, reached
}

func do(r http.Handler, authHeader string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/protected", nil)
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// signClaims signs arbitrary claims, so tests can produce tokens the service
// itself would never issue (expired, not yet valid, other key, other alg).
func signClaims(t *testing.T, method jwt.SigningMethod, key any, claims auth.Claims) string {
	t.Helper()
	s, err := jwt.NewWithClaims(method, claims).SignedString(key)
	if err != nil {
		t.Fatalf("SignedString: %v", err)
	}
	return s
}

func claimsFor(steamID string, issued, expires time.Time) auth.Claims {
	return auth.Claims{
		SteamID:  steamID,
		UserID:   42,
		Username: "alice",
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   steamID,
			IssuedAt:  jwt.NewNumericDate(issued),
			NotBefore: jwt.NewNumericDate(issued),
			ExpiresAt: jwt.NewNumericDate(expires),
		},
	}
}

func TestAuthMiddlewareAcceptsValidToken(t *testing.T) {
	svc := auth.NewJWTService(testSecret, 7, isBanned)
	token, err := svc.GenerateToken(allowedID, 42, "alice")
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}

	for _, scheme := range []string{"Bearer", "bearer", "BEARER"} {
		t.Run(scheme, func(t *testing.T) {
			r, reached := newRouter(svc)
			w := do(r, scheme+" "+token)
			if w.Code != http.StatusOK || !*reached {
				t.Fatalf("status %d, reached=%v, body %s", w.Code, *reached, w.Body)
			}
			var got struct {
				UserID   uint64 `json:"user_id"`
				SteamID  string `json:"steam_id"`
				Username string `json:"username"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got.UserID != 42 || got.SteamID != allowedID || got.Username != "alice" {
				t.Fatalf("context claims = %+v", got)
			}
		})
	}
}

func TestAuthMiddlewareRejects(t *testing.T) {
	svc := auth.NewJWTService(testSecret, 7, isBanned)
	now := time.Now()

	valid, err := svc.GenerateToken(allowedID, 42, "alice")
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}
	// Issued by the same secret before the ban came into force.
	bannedToken, err := auth.NewJWTService(testSecret, 7, nil).GenerateToken(bannedSteam, 66, "mallory")
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}
	// SteamID claim looks harmless but the subject is banned.
	subjectBanned := claimsFor(allowedID, now, now.Add(time.Hour))
	subjectBanned.Subject = bannedSteam
	noneAlg := signClaims(t, jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType, claimsFor(allowedID, now, now.Add(time.Hour)))

	cases := []struct {
		name   string
		header string
		want   string
	}{
		{"missing header", "", "Authorization header required"},
		{"basic scheme", "Basic dXNlcjpwYXNz", "Invalid authorization format. Use: Bearer <token>"},
		{"bearer without token", "Bearer", "Invalid authorization format. Use: Bearer <token>"},
		{"token without scheme", valid, "Invalid authorization format. Use: Bearer <token>"},
		{"empty token", "Bearer ", "Invalid or expired token"},
		{"garbage token", "Bearer not.a.jwt", "Invalid or expired token"},
		{"tampered token", "Bearer " + valid + "x", "Invalid or expired token"},
		{"other secret", "Bearer " + signClaims(t, jwt.SigningMethodHS256, []byte("other-secret"), claimsFor(allowedID, now, now.Add(time.Hour))), "Invalid or expired token"},
		{"alg none", "Bearer " + noneAlg, "Invalid or expired token"},
		{"expired", "Bearer " + signClaims(t, jwt.SigningMethodHS256, []byte(testSecret), claimsFor(allowedID, now.Add(-2*time.Hour), now.Add(-time.Hour))), "Invalid or expired token"},
		{"not yet valid", "Bearer " + signClaims(t, jwt.SigningMethodHS256, []byte(testSecret), claimsFor(allowedID, now.Add(time.Hour), now.Add(2*time.Hour))), "Invalid or expired token"},
		{"banned steam id", "Bearer " + bannedToken, "Invalid or expired token"},
		{"banned subject", "Bearer " + signClaims(t, jwt.SigningMethodHS256, []byte(testSecret), subjectBanned), "Invalid or expired token"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, reached := newRouter(svc)
			w := do(r, tc.header)
			if w.Code != http.StatusUnauthorized {
				t.Fatalf("status %d, want 401; body %s", w.Code, w.Body)
			}
			if *reached {
				t.Fatal("handler behind the middleware was reached")
			}
			var body struct {
				Error string `json:"error"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if body.Error != tc.want {
				t.Fatalf("error = %q, want %q", body.Error, tc.want)
			}
		})
	}
}

func TestContextHelpersWithoutClaims(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())

	if _, ok := GetClaims(c); ok {
		t.Fatal("GetClaims reported claims on an empty context")
	}
	if id, ok := GetUserID(c); ok || id != 0 {
		t.Fatalf("GetUserID = %d, %v", id, ok)
	}
	if id, ok := GetSteamID(c); ok || id != "" {
		t.Fatalf("GetSteamID = %q, %v", id, ok)
	}

	// A value of the wrong type under the claims key must not be trusted.
	c.Set(ContextKeyClaims, "forged")
	if _, ok := GetClaims(c); ok {
		t.Fatal("GetClaims accepted a non-*auth.Claims value")
	}
	if _, ok := GetUserID(c); ok {
		t.Fatal("GetUserID accepted a non-*auth.Claims value")
	}
}

// A valid token for an account that was removed or banned is refused, and a
// failing account lookup fails closed.
func TestAuthMiddlewareChecksAccount(t *testing.T) {
	svc := auth.NewJWTService(testSecret, 7, isBanned)
	token, err := svc.GenerateToken(allowedID, 42, "alice")
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name     string
		accounts *fakeAccounts
		code     int
		msg      string
	}{
		{"active", &fakeAccounts{active: true}, http.StatusOK, ""},
		{"removed or banned", &fakeAccounts{active: false}, http.StatusUnauthorized, "Account removed or banned"},
		{"lookup fails", &fakeAccounts{err: errors.New("db down")}, http.StatusInternalServerError, "Failed to verify account"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, reached := newRouterWith(svc, tc.accounts)
			w := do(r, "Bearer "+token)
			if w.Code != tc.code || *reached != (tc.code == http.StatusOK) {
				t.Fatalf("status %d, reached=%v; want %d", w.Code, *reached, tc.code)
			}
			if len(tc.accounts.calls) != 1 || tc.accounts.calls[0] != "42/"+allowedID {
				t.Fatalf("account checks = %v", tc.accounts.calls)
			}
			if tc.msg != "" {
				var body struct {
					Error string `json:"error"`
				}
				_ = json.Unmarshal(w.Body.Bytes(), &body)
				if body.Error != tc.msg {
					t.Fatalf("error = %q, want %q", body.Error, tc.msg)
				}
			}
		})
	}

	// An invalid token never reaches the database.
	accounts := &fakeAccounts{active: true}
	r, _ := newRouterWith(svc, accounts)
	if w := do(r, "Bearer garbage"); w.Code != http.StatusUnauthorized || len(accounts.calls) != 0 {
		t.Fatalf("status %d, account checks %v", w.Code, accounts.calls)
	}
}
