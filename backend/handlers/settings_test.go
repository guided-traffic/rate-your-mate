package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/guided-traffic/rate-your-mate/backend/config"
	"github.com/guided-traffic/rate-your-mate/backend/database"
	"github.com/guided-traffic/rate-your-mate/backend/models"
	"github.com/guided-traffic/rate-your-mate/backend/repository"
	"github.com/guided-traffic/rate-your-mate/backend/services"
	"github.com/guided-traffic/rate-your-mate/backend/websocket"
)

// adminRoutes lists every route behind AdminMiddleware.
var adminRoutes = []struct{ method, path string }{
	{http.MethodGet, "/api/v1/admin/password-required"},
	{http.MethodPost, "/api/v1/admin/verify-password"},
	{http.MethodGet, "/api/v1/admin/settings"},
	{http.MethodPut, "/api/v1/admin/settings"},
	{http.MethodPost, "/api/v1/admin/credits/reset"},
	{http.MethodPost, "/api/v1/admin/credits/give"},
	{http.MethodPost, "/api/v1/admin/votes/delete-all"},
	{http.MethodPost, "/api/v1/admin/games/invalidate-cache"},
	{http.MethodPut, "/api/v1/admin/votes/1/invalidate"},
	{http.MethodGet, "/api/v1/admin/users"},
	{http.MethodGet, "/api/v1/admin/users/banned"},
	{http.MethodPost, "/api/v1/admin/users/2/kick"},
	{http.MethodPost, "/api/v1/admin/users/2/ban"},
	{http.MethodPost, "/api/v1/admin/users/unban/" + bobSteamID},
}

// None of the admin routes may act for a caller who is not an admin. The
// state checks after the loop prove that nothing was changed.
func TestAdminRoutesRejectNonAdmins(t *testing.T) {
	e := newEnv(t)
	alice := e.user(aliceSteamID, "alice", 4)
	bob := e.user(bobSteamID, "bob", 4)
	mustVote(t, e, alice, bob, "pro-player", false)
	if err := e.users.BanUser(carolSteamID, "carol", "", adminSteamID); err != nil {
		t.Fatal(err)
	}
	if err := e.cache.Upsert(10, "Game", []string{"Multi-player"}, nil); err != nil {
		t.Fatal(err)
	}
	aliceTok := e.token(alice)

	for _, r := range adminRoutes {
		t.Run(r.method+" "+r.path, func(t *testing.T) {
			w := e.do(r.method, r.path, "", map[string]any{})
			wantStatus(t, w, http.StatusUnauthorized)

			w = e.do(r.method, r.path, aliceTok, map[string]any{"voting_paused": true, "password": "x"})
			wantStatus(t, w, http.StatusForbidden)
			if got := errorOf(t, w); got != "Admin access required" {
				t.Fatalf("error = %q", got)
			}
		})
	}

	if e.cfg.VotingPaused {
		t.Fatal("settings changed by non-admin")
	}
	if u := e.reloadUser(bob.ID); u == nil || u.Credits != 4 {
		t.Fatalf("bob after non-admin requests = %+v", u)
	}
	if n, _ := e.votes.GetTotalVoteCount(); n != 1 {
		t.Fatalf("votes = %d, want 1", n)
	}
	if banned, _ := e.users.IsBanned(carolSteamID); !banned {
		t.Fatal("carol unbanned by non-admin")
	}
	if g, _ := e.cache.GetByAppID(10); g == nil || g.IsStale(time.Hour) {
		t.Fatalf("game cache invalidated by non-admin: %+v", g)
	}
}

// An admin who is also listed in BANNED_STEAM_IDS loses admin access: the ban
// invalidates the token itself.
func TestBannedAdminIsLockedOut(t *testing.T) {
	e := newEnv(t)
	admin := e.user(adminSteamID, "admin", 0)
	tok := e.token(admin)
	wantStatus(t, e.do(http.MethodGet, "/api/v1/admin/settings", tok, nil), http.StatusOK)

	e.cfg.BannedSteamIDs = []string{adminSteamID}
	wantStatus(t, e.do(http.MethodGet, "/api/v1/admin/settings", tok, nil), http.StatusUnauthorized)
}

func TestGetSettings(t *testing.T) {
	target := time.Date(2026, 12, 24, 18, 0, 0, 0, time.UTC)
	e := newEnv(t, func(c *config.Config) {
		c.VotingPaused = true
		c.NegativeVotingDisabled = true
		c.VoteVisibilityMode = "all_secret"
		c.CountdownTarget = target
	})
	admin := e.user(adminSteamID, "admin", 0)
	alice := e.user(aliceSteamID, "alice", 0)

	got := decode[GetSettingsResponse](t, e.do(http.MethodGet, "/api/v1/admin/settings", e.token(admin), nil))
	if got.CreditIntervalMinutes != 10 || got.CreditMax != 10 || !got.VotingPaused || got.VoteVisibilityMode != "all_secret" ||
		got.MinVotesForRanking != 3 || !got.NegativeVotingDisabled || got.CountdownTarget == nil || *got.CountdownTarget != "2026-12-24T18:00:00Z" {
		t.Fatalf("settings = %+v", got)
	}

	status := decode[VotingStatusResponse](t, e.do(http.MethodGet, "/api/v1/voting-status", e.token(alice), nil))
	if !status.VotingPaused || !status.NegativeVotingDisabled || status.CountdownTarget == nil || *status.CountdownTarget != "2026-12-24T18:00:00Z" {
		t.Fatalf("voting status = %+v", status)
	}

	// The public countdown endpoint needs no token and reveals nothing else.
	w := e.do(http.MethodGet, "/api/v1/countdown", "", nil)
	wantStatus(t, w, http.StatusOK)
	if w.Body.String() != `{"countdown_target":"2026-12-24T18:00:00Z"}` {
		t.Fatalf("countdown body = %s", w.Body)
	}
}

func TestCountdownOmittedWhenUnset(t *testing.T) {
	e := newEnv(t)
	alice := e.user(aliceSteamID, "alice", 0)
	w := e.do(http.MethodGet, "/api/v1/countdown", "", nil)
	wantStatus(t, w, http.StatusOK)
	if w.Body.String() != `{}` {
		t.Fatalf("countdown body = %s", w.Body)
	}
	w = e.do(http.MethodGet, "/api/v1/voting-status", e.token(alice), nil)
	if w.Body.String() != `{"voting_paused":false,"negative_voting_disabled":false,"negative_vote_max_points":1,"negative_vote_cost":3}` {
		t.Fatalf("voting status body = %s", w.Body)
	}
}

func TestUpdateSettingsAppliesAndBroadcasts(t *testing.T) {
	e := newEnv(t)
	admin := e.user(adminSteamID, "admin", 0)
	ws := e.connectWS(admin)

	w := e.do(http.MethodPut, "/api/v1/admin/settings", e.token(admin), map[string]any{
		"credit_interval_minutes":  60,
		"credit_max":               100,
		"vote_visibility_mode":     "all_public",
		"min_votes_for_ranking":    0,
		"negative_voting_disabled": true,
		"countdown_target":         "2026-12-31T23:00:00+01:00",
	})
	wantStatus(t, w, http.StatusOK)

	got := decode[GetSettingsResponse](t, w)
	if got.CreditIntervalMinutes != 60 || got.CreditMax != 100 || got.VoteVisibilityMode != "all_public" ||
		got.MinVotesForRanking != 0 || !got.NegativeVotingDisabled || got.CountdownTarget == nil {
		t.Fatalf("response = %+v", got)
	}
	if e.cfg.CreditIntervalMinutes != 60 || e.cfg.CreditMax != 100 || e.cfg.VoteVisibilityMode != "all_public" ||
		e.cfg.MinVotesForRanking != 0 || !e.cfg.NegativeVotingDisabled {
		t.Fatalf("config not updated: %+v", e.cfg)
	}
	if want := time.Date(2026, 12, 31, 22, 0, 0, 0, time.UTC); !e.cfg.CountdownTarget.Equal(want) {
		t.Fatalf("countdown = %v, want %v", e.cfg.CountdownTarget, want)
	}

	var p websocket.SettingsPayload
	if err := json.Unmarshal(ws.next(string(websocket.MessageTypeSettingsUpdate)).Payload, &p); err != nil {
		t.Fatal(err)
	}
	if p.CreditIntervalMinutes != 60 || p.CreditMax != 100 || p.VoteVisibilityMode != "all_public" || !p.NegativeVotingDisabled || p.CountdownTarget == nil {
		t.Fatalf("broadcast = %+v", p)
	}

	// An empty string clears the countdown.
	w = e.do(http.MethodPut, "/api/v1/admin/settings", e.token(admin), map[string]any{"countdown_target": ""})
	wantStatus(t, w, http.StatusOK)
	if !e.cfg.CountdownTarget.IsZero() || decode[GetSettingsResponse](t, w).CountdownTarget != nil {
		t.Fatalf("countdown not cleared: %v", e.cfg.CountdownTarget)
	}
}

// Each invalid value is rejected on its own and leaves the setting unchanged.
func TestUpdateSettingsValidation(t *testing.T) {
	cases := []struct {
		name string
		body any
		msg  string
	}{
		{"interval 0", map[string]any{"credit_interval_minutes": 0}, "credit_interval_minutes must be between 1 and 60"},
		{"interval 61", map[string]any{"credit_interval_minutes": 61}, "credit_interval_minutes must be between 1 and 60"},
		{"max 0", map[string]any{"credit_max": 0}, "credit_max must be between 1 and 100"},
		{"max 101", map[string]any{"credit_max": 101}, "credit_max must be between 1 and 100"},
		{"unknown mode", map[string]any{"vote_visibility_mode": "everyone"}, "vote_visibility_mode must be 'user_choice', 'all_secret', or 'all_public'"},
		{"min votes -1", map[string]any{"min_votes_for_ranking": -1}, "min_votes_for_ranking must be between 0 and 1000"},
		{"min votes 1001", map[string]any{"min_votes_for_ranking": 1001}, "min_votes_for_ranking must be between 0 and 1000"},
		{"countdown not RFC3339", map[string]any{"countdown_target": "24.12.2026 18:00"}, "countdown_target must be in RFC3339 format (e.g., 2024-12-31T18:00:00Z)"},
		{"voting start alone", map[string]any{"voting_start": "2026-12-28T08:00:00Z"}, "voting_start and voting_end must be set together"},
		{"voting end empty", map[string]any{"voting_start": "2026-12-28T08:00:00Z", "voting_end": ""}, "voting_start and voting_end must be set together"},
		{"voting window not RFC3339", map[string]any{"voting_start": "2026-12-28T08:00:00Z", "voting_end": "29.12.2026"}, "voting_start and voting_end must be in RFC3339 format (e.g., 2024-12-31T18:00:00Z)"},
		{"voting window reversed", map[string]any{"voting_start": "2026-12-29T01:00:00Z", "voting_end": "2026-12-28T08:00:00Z"}, "voting_end must be after voting_start"},
		{"wrong type", map[string]any{"credit_max": "ten"}, "Invalid request body"},
		{"malformed JSON", `{"credit_max":`, "Invalid request body"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			admin := e.user(adminSteamID, "admin", 0)
			before := e.cfg.Runtime()

			w := e.do(http.MethodPut, "/api/v1/admin/settings", e.token(admin), tc.body)
			wantStatus(t, w, http.StatusBadRequest)
			if got := errorOf(t, w); got != tc.msg {
				t.Fatalf("error = %q, want %q", got, tc.msg)
			}
			if after := e.cfg.Runtime(); after != before {
				t.Fatalf("config changed by rejected request: %+v -> %+v", before, after)
			}
		})
	}
}

func TestPauseFreezesAndResumeShiftsCreditClock(t *testing.T) {
	e := newEnv(t)
	admin := e.user(adminSteamID, "admin", 0)
	start := time.Now().Add(-30 * time.Minute)
	alice := e.userAt(aliceSteamID, "alice", 0, start)
	tok := e.token(admin)

	w := e.do(http.MethodPut, "/api/v1/admin/settings", tok, map[string]any{"voting_paused": true})
	wantStatus(t, w, http.StatusOK)
	if !e.cfg.VotingPaused || e.cfg.VotingPausedAt.IsZero() || time.Since(e.cfg.VotingPausedAt) > time.Minute {
		t.Fatalf("pause not recorded: paused=%v at=%v", e.cfg.VotingPaused, e.cfg.VotingPausedAt)
	}

	// Pretend the pause started ten minutes ago.
	e.cfg.VotingPausedAt = time.Now().Add(-10 * time.Minute)

	w = e.do(http.MethodPut, "/api/v1/admin/settings", tok, map[string]any{"voting_paused": false})
	wantStatus(t, w, http.StatusOK)
	if e.cfg.VotingPaused || !e.cfg.VotingPausedAt.IsZero() {
		t.Fatalf("resume: paused=%v at=%v", e.cfg.VotingPaused, e.cfg.VotingPausedAt)
	}

	// The ten paused minutes do not count towards the next credit.
	got := e.reloadUser(alice.ID).LastCreditAt
	want := start.Add(10 * time.Minute)
	if d := got.Sub(want); d < -5*time.Second || d > 5*time.Second {
		t.Fatalf("last_credit_at = %v, want about %v", got, want)
	}
}

func TestResetAndGiveCredits(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.CreditMax = 5 })
	admin := e.user(adminSteamID, "admin", 0)
	alice := e.user(aliceSteamID, "alice", 4)
	bob := e.user(bobSteamID, "bob", 5)
	tok := e.token(admin)
	ws := e.connectWS(admin)

	type result struct {
		UsersAffected int64 `json:"users_affected"`
	}

	// Give: everyone below the maximum gets one credit, nobody exceeds it.
	w := e.do(http.MethodPost, "/api/v1/admin/credits/give", tok, nil)
	wantStatus(t, w, http.StatusOK)
	if n := decode[result](t, w).UsersAffected; n != 2 {
		t.Fatalf("give affected %d users, want 2 (admin and alice)", n)
	}
	ws.next(string(websocket.MessageTypeCreditsGiven))
	for _, c := range []struct {
		u    *models.User
		want int
	}{{admin, 1}, {alice, 5}, {bob, 5}} {
		if got := e.reloadUser(c.u.ID).Credits; got != c.want {
			t.Fatalf("%s credits = %d, want %d", c.u.Username, got, c.want)
		}
	}

	// Reset: everyone to zero.
	w = e.do(http.MethodPost, "/api/v1/admin/credits/reset", tok, nil)
	wantStatus(t, w, http.StatusOK)
	if n := decode[result](t, w).UsersAffected; n != 3 {
		t.Fatalf("reset affected %d users, want 3", n)
	}
	ws.next(string(websocket.MessageTypeCreditsReset))
	for _, u := range []*models.User{admin, alice, bob} {
		if got := e.reloadUser(u.ID); got.Credits != 0 || time.Since(got.LastCreditAt) > time.Minute {
			t.Fatalf("%s after reset: credits %d, last credit %v", u.Username, got.Credits, got.LastCreditAt)
		}
	}
}

func TestDeleteAllVotes(t *testing.T) {
	e := newEnv(t)
	admin := e.user(adminSteamID, "admin", 0)
	alice := e.user(aliceSteamID, "alice", 0)
	bob := e.user(bobSteamID, "bob", 0)
	mustVote(t, e, alice, bob, "pro-player", false)
	mustVote(t, e, bob, alice, "toxic", true)
	ws := e.connectWS(admin)

	w := e.do(http.MethodPost, "/api/v1/admin/votes/delete-all", e.token(admin), nil)
	wantStatus(t, w, http.StatusOK)
	if n := decode[DeleteAllVotesResponse](t, w).VotesDeleted; n != 2 {
		t.Fatalf("deleted %d, want 2", n)
	}
	ws.next(string(websocket.MessageTypeVotesReset))
	if votes, err := e.votes.GetRecent(10); err != nil || len(votes) != 0 {
		t.Fatalf("votes left: %d, %v", len(votes), err)
	}
}

func TestAdminPassword(t *testing.T) {
	t.Run("not configured", func(t *testing.T) {
		e := newEnv(t)
		tok := e.token(e.user(adminSteamID, "admin", 0))
		w := e.do(http.MethodGet, "/api/v1/admin/password-required", tok, nil)
		if w.Body.String() != `{"password_required":false}` {
			t.Fatalf("password-required = %s", w.Body)
		}
		w = e.do(http.MethodPost, "/api/v1/admin/verify-password", tok, nil)
		wantStatus(t, w, http.StatusOK)
		if w.Body.String() != `{"password_required":false,"valid":true}` {
			t.Fatalf("verify = %s", w.Body)
		}
	})

	t.Run("configured", func(t *testing.T) {
		e := newEnv(t, func(c *config.Config) { c.AdminPassword = "s3cret" })
		tok := e.token(e.user(adminSteamID, "admin", 0))
		w := e.do(http.MethodGet, "/api/v1/admin/password-required", tok, nil)
		if w.Body.String() != `{"password_required":true}` {
			t.Fatalf("password-required = %s", w.Body)
		}

		type verify struct {
			Valid            bool `json:"valid"`
			PasswordRequired bool `json:"password_required"`
		}
		w = e.do(http.MethodPost, "/api/v1/admin/verify-password", tok, map[string]any{"password": "s3cret"})
		wantStatus(t, w, http.StatusOK)
		if got := decode[verify](t, w); !got.Valid || !got.PasswordRequired {
			t.Fatalf("correct password = %+v", got)
		}

		w = e.do(http.MethodPost, "/api/v1/admin/verify-password", tok, map[string]any{"password": "S3CRET"})
		wantStatus(t, w, http.StatusForbidden)
		if got := decode[verify](t, w); got.Valid {
			t.Fatal("wrong password accepted")
		}

		wantStatus(t, e.do(http.MethodPost, "/api/v1/admin/verify-password", tok, map[string]any{}), http.StatusBadRequest)
		wantStatus(t, e.do(http.MethodPost, "/api/v1/admin/verify-password", tok, map[string]any{"password": ""}), http.StatusBadRequest)
	})
}

func TestAdminUserListing(t *testing.T) {
	e := newEnv(t)
	admin := e.user(adminSteamID, "admin", 0)
	e.user(aliceSteamID, "alice", 0)
	if err := e.users.BanUser(carolSteamID, "carol", "cheating", adminSteamID); err != nil {
		t.Fatal(err)
	}
	tok := e.token(admin)

	users := decode[struct {
		Users []models.AdminUserInfo `json:"users"`
	}](t, e.do(http.MethodGet, "/api/v1/admin/users", tok, nil)).Users
	if len(users) != 2 || users[0].Username != "admin" || users[1].SteamID != aliceSteamID {
		t.Fatalf("users = %+v", users)
	}

	banned := decode[struct {
		Banned []models.BannedUser `json:"banned_users"`
	}](t, e.do(http.MethodGet, "/api/v1/admin/users/banned", tok, nil)).Banned
	if len(banned) != 1 || banned[0].SteamID != carolSteamID || banned[0].Reason != "cheating" || banned[0].BannedBy != adminSteamID {
		t.Fatalf("banned = %+v", banned)
	}
}

func TestKickUser(t *testing.T) {
	e := newEnv(t)
	admin := e.user(adminSteamID, "admin", 0)
	alice := e.user(aliceSteamID, "alice", 0)
	bob := e.user(bobSteamID, "bob", 0)
	mustVote(t, e, alice, bob, "pro-player", false)
	mustVote(t, e, bob, alice, "pro-player", false)
	tok := e.token(admin)
	ws := e.connectWS(admin)

	wantStatus(t, e.do(http.MethodPost, "/api/v1/admin/users/abc/kick", tok, nil), http.StatusBadRequest)
	wantStatus(t, e.do(http.MethodPost, "/api/v1/admin/users/999/kick", tok, nil), http.StatusNotFound)

	w := e.do(http.MethodPost, fmt.Sprintf("/api/v1/admin/users/%d/kick", alice.ID), tok, nil)
	wantStatus(t, w, http.StatusOK)
	var p websocket.UserActionPayload
	if err := json.Unmarshal(ws.next(string(websocket.MessageTypeUserKicked)).Payload, &p); err != nil {
		t.Fatal(err)
	}
	if p.UserID != alice.ID || p.Username != "alice" {
		t.Fatalf("broadcast = %+v", p)
	}

	if e.reloadUser(alice.ID) != nil {
		t.Fatal("kicked user still exists")
	}
	// Votes from and to the kicked user are removed with them.
	if votes, err := e.votes.GetRecent(10); err != nil || len(votes) != 0 {
		t.Fatalf("votes left: %+v, %v", votes, err)
	}
	// A kick is not a ban.
	if banned, _ := e.users.IsBanned(aliceSteamID); banned {
		t.Fatal("kick banned the user")
	}
}

func TestBanAndUnbanUser(t *testing.T) {
	e := newEnv(t)
	admin := e.user(adminSteamID, "admin", 0)
	alice := e.user(aliceSteamID, "alice", 0)
	tok := e.token(admin)
	ws := e.connectWS(admin)

	w := e.do(http.MethodPost, fmt.Sprintf("/api/v1/admin/users/%d/ban", admin.ID), tok, map[string]any{"reason": "oops"})
	wantStatus(t, w, http.StatusForbidden)
	if e.reloadUser(admin.ID) == nil {
		t.Fatal("admin banned themselves")
	}
	wantStatus(t, e.do(http.MethodPost, "/api/v1/admin/users/x/ban", tok, nil), http.StatusBadRequest)
	wantStatus(t, e.do(http.MethodPost, "/api/v1/admin/users/999/ban", tok, nil), http.StatusNotFound)

	w = e.do(http.MethodPost, fmt.Sprintf("/api/v1/admin/users/%d/ban", alice.ID), tok, map[string]any{"reason": "smurfing"})
	wantStatus(t, w, http.StatusOK)
	var p websocket.UserActionPayload
	if err := json.Unmarshal(ws.next(string(websocket.MessageTypeUserBanned)).Payload, &p); err != nil {
		t.Fatal(err)
	}
	if p.UserID != alice.ID {
		t.Fatalf("broadcast = %+v", p)
	}
	if e.reloadUser(alice.ID) != nil {
		t.Fatal("banned user still exists")
	}
	ban, err := e.users.GetBannedUser(aliceSteamID)
	if err != nil || ban == nil || ban.Reason != "smurfing" || ban.BannedBy != adminSteamID || ban.Username != "alice" {
		t.Fatalf("ban = %+v, %v", ban, err)
	}

	// The reason is optional.
	bob := e.user(bobSteamID, "bob", 0)
	wantStatus(t, e.do(http.MethodPost, fmt.Sprintf("/api/v1/admin/users/%d/ban", bob.ID), tok, nil), http.StatusOK)
	if banned, _ := e.users.IsBanned(bobSteamID); !banned {
		t.Fatal("ban without body did not ban")
	}

	wantStatus(t, e.do(http.MethodPost, "/api/v1/admin/users/unban/"+carolSteamID, tok, nil), http.StatusNotFound)
	w = e.do(http.MethodPost, "/api/v1/admin/users/unban/"+aliceSteamID, tok, nil)
	wantStatus(t, w, http.StatusOK)
	if banned, _ := e.users.IsBanned(aliceSteamID); banned {
		t.Fatal("unban did not lift the ban")
	}
	if banned, _ := e.users.IsBanned(bobSteamID); !banned {
		t.Fatal("unban lifted another user's ban")
	}
}

// The voting window applies at once, reaches every client and is stored, so
// main.go finds it again after a restart.
func TestVotingWindow(t *testing.T) {
	e := newEnv(t)
	admin := e.user(adminSteamID, "admin", 0)
	alice := e.user(aliceSteamID, "alice", 5)
	bob := e.user(bobSteamID, "bob", 0)
	tok := e.token(admin)
	ws := e.connectWS(admin)
	stored := func() string {
		t.Helper()
		all, err := repository.NewSettingsRepository().GetAll()
		if err != nil {
			t.Fatal(err)
		}
		return all["voting_window"]
	}

	put := func(start, end string) *websocket.SettingsPayload {
		t.Helper()
		wantStatus(t, e.do(http.MethodPut, "/api/v1/admin/settings", tok, map[string]any{"voting_start": start, "voting_end": end}), http.StatusOK)
		var p websocket.SettingsPayload
		if err := json.Unmarshal(ws.next(string(websocket.MessageTypeSettingsUpdate)).Payload, &p); err != nil {
			t.Fatal(err)
		}
		return &p
	}
	vote := func(want int) {
		t.Helper()
		wantStatus(t, e.do(http.MethodPost, "/api/v1/votes", e.token(alice), voteBody(bob.ID, "pro-player")), want)
	}
	status := func() VotingStatusResponse {
		t.Helper()
		return decode[VotingStatusResponse](t, e.do(http.MethodGet, "/api/v1/voting-status", e.token(alice), nil))
	}

	// A window in the past closes voting.
	p := put("2020-12-28T09:00:00+01:00", "2020-12-29T02:00:00+01:00")
	if p.VotingStart == nil || *p.VotingStart != "2020-12-28T09:00:00+01:00" || p.VotingEnd == nil {
		t.Fatalf("broadcast = %+v", p)
	}
	if s := status(); s.VotingStart == nil || s.VotingEnd == nil || *s.VotingEnd != "2020-12-29T02:00:00+01:00" {
		t.Fatalf("voting status = %+v", s)
	}
	vote(http.StatusForbidden)
	if got := stored(); got != "2020-12-28T08:00:00Z/2020-12-29T01:00:00Z" {
		t.Fatalf("stored window = %q", got)
	}

	// Another setting leaves the window alone.
	wantStatus(t, e.do(http.MethodPut, "/api/v1/admin/settings", tok, map[string]any{"credit_max": 7}), http.StatusOK)
	ws.next(string(websocket.MessageTypeSettingsUpdate))
	vote(http.StatusForbidden)

	// A current window opens it.
	put(time.Now().Add(-time.Hour).Format(time.RFC3339), time.Now().Add(time.Hour).Format(time.RFC3339))
	vote(http.StatusCreated)

	// Removing the window opens voting without a limit.
	if p := put("", ""); p.VotingStart != nil || p.VotingEnd != nil {
		t.Fatalf("broadcast after removal = %+v", p)
	}
	if s := status(); s.VotingStart != nil || s.VotingEnd != nil {
		t.Fatalf("voting status after removal = %+v", s)
	}
	vote(http.StatusCreated)
	if got := stored(); got != "" {
		t.Fatalf("window still stored: %q", got)
	}
}

// Every admin setting is stored: a new process with the same database starts
// with it instead of the value from its environment.
func TestAdminSettingsSurviveRestart(t *testing.T) {
	e := newEnv(t)
	deployed := e.cfg.Runtime()
	tok := e.token(e.user(adminSteamID, "admin", 0))
	put := func(body map[string]any) {
		t.Helper()
		wantStatus(t, e.do(http.MethodPut, "/api/v1/admin/settings", tok, body), http.StatusOK)
	}
	restarted := func() GetSettingsResponse {
		t.Helper()
		cfg := &config.Config{}
		cfg.UpdateRuntime(func(r *config.RuntimeSettings) { *r = deployed })
		if _, err := services.NewSettingsStore(cfg, repository.NewSettingsRepository()); err != nil {
			t.Fatal(err)
		}
		return settingsResponse(cfg.Runtime())
	}

	put(map[string]any{
		"credit_interval_minutes":  20,
		"credit_max":               7,
		"min_votes_for_ranking":    0,
		"negative_voting_disabled": true,
		"vote_visibility_mode":     "all_public",
		"voting_paused":            true,
		"countdown_target":         "2099-12-28T09:00:00Z",
		"voting_start":             "2099-12-28T09:00:00Z",
		"voting_end":               "2099-12-29T02:00:00Z",
	})
	got, _ := json.Marshal(restarted())
	want, _ := json.Marshal(settingsResponse(e.cfg.Runtime()))
	if string(got) != string(want) {
		t.Fatalf("after restart: %s\nwant           %s", got, want)
	}

	// Pausing again keeps the start of the pause.
	pausedAt := e.cfg.Runtime().VotingPausedAt
	put(map[string]any{"voting_paused": true})
	if got := e.cfg.Runtime().VotingPausedAt; !got.Equal(pausedAt) {
		t.Fatalf("second pause moved the start from %v to %v", pausedAt, got)
	}

	put(map[string]any{"voting_paused": false, "negative_voting_disabled": false, "countdown_target": ""})
	if r := restarted(); r.VotingPaused || r.NegativeVotingDisabled || r.CountdownTarget != nil || r.CreditMax != 7 {
		t.Fatalf("after switching off and restart: %+v", r)
	}

	// A rejected request stores nothing.
	wantStatus(t, e.do(http.MethodPut, "/api/v1/admin/settings", tok, map[string]any{"voting_paused": true, "credit_max": 0}), http.StatusBadRequest)
	if restarted().VotingPaused {
		t.Fatal("rejected request stored the pause")
	}
}

// If the settings cannot be stored, they do not apply either.
func TestUpdateSettingsReportsStorageFailure(t *testing.T) {
	e := newEnv(t)
	tok := e.token(e.user(adminSteamID, "admin", 0))
	if _, err := database.DB.Exec(`DROP TABLE app_settings`); err != nil {
		t.Fatal(err)
	}
	before := e.cfg.Runtime()
	w := e.do(http.MethodPut, "/api/v1/admin/settings", tok, map[string]any{"voting_paused": true})
	wantStatus(t, w, http.StatusInternalServerError)
	if got := errorOf(t, w); got != "Failed to store settings" {
		t.Fatalf("error = %q", got)
	}
	if after := e.cfg.Runtime(); after != before {
		t.Fatalf("settings applied although not stored: %+v", after)
	}
}
