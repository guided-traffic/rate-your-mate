package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/guided-traffic/rate-your-mate/backend/config"
	"github.com/guided-traffic/rate-your-mate/backend/models"
	"github.com/guided-traffic/rate-your-mate/backend/repository"
	"github.com/guided-traffic/rate-your-mate/backend/websocket"
)

type voteResponse struct {
	Vote    *models.VoteWithDetails `json:"vote"`
	Credits int                     `json:"credits"`
}

func voteBody(to uint64, achievement string, extra ...any) map[string]any {
	b := map[string]any{"to_user_id": to, "achievement_id": achievement}
	for i := 0; i+1 < len(extra); i += 2 {
		b[extra[i].(string)] = extra[i+1]
	}
	return b
}

func TestCreateVoteDeductsCreditsPerPoint(t *testing.T) {
	e := newEnv(t)
	alice := e.user(aliceSteamID, "alice", 5)
	bob := e.user(bobSteamID, "bob", 0)

	w := e.do(http.MethodPost, "/api/v1/votes", e.token(alice), voteBody(bob.ID, "clutch-king", "points", 3, "comment", "nice clutch"))
	wantStatus(t, w, http.StatusCreated)

	resp := decode[voteResponse](t, w)
	if resp.Credits != 2 {
		t.Fatalf("response credits = %d, want 2", resp.Credits)
	}
	if got := e.reloadUser(alice.ID).Credits; got != 2 {
		t.Fatalf("stored credits = %d, want 2", got)
	}
	v := resp.Vote
	if v == nil || v.FromUser.ID != alice.ID || v.ToUser.ID != bob.ID || v.AchievementID != "clutch-king" || v.Points != 3 {
		t.Fatalf("vote = %+v", v)
	}
	if v.IsSecret {
		t.Fatal("positive vote without is_secret defaulted to secret")
	}
	if v.Comment == nil || *v.Comment != "nice clutch" {
		t.Fatalf("comment = %v", v.Comment)
	}
	if got := e.reloadUser(bob.ID).Credits; got != 0 {
		t.Fatalf("target credits changed to %d", got)
	}
}

func TestCreateVoteDefaultsAndSecrecy(t *testing.T) {
	cases := []struct {
		name        string
		achievement string
		extra       []any
		wantPoints  int
		wantCost    int
		wantSecret  bool
	}{
		{"positive defaults to open, 1 point", "teamplayer", nil, 1, 1, false},
		{"negative defaults to secret", "toxic", nil, 1, 3, true},
		{"negative explicitly open", "toxic", []any{"is_secret", false}, 1, 3, false},
		{"positive explicitly secret", "teamplayer", []any{"is_secret", true, "points", 2}, 2, 2, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			alice := e.user(aliceSteamID, "alice", 3)
			bob := e.user(bobSteamID, "bob", 0)

			w := e.do(http.MethodPost, "/api/v1/votes", e.token(alice), voteBody(bob.ID, tc.achievement, tc.extra...))
			wantStatus(t, w, http.StatusCreated)
			v := decode[voteResponse](t, w).Vote
			if v.Points != tc.wantPoints || v.IsSecret != tc.wantSecret {
				t.Fatalf("points=%d secret=%v, want %d/%v", v.Points, v.IsSecret, tc.wantPoints, tc.wantSecret)
			}
			if got := e.reloadUser(alice.ID).Credits; got != 3-tc.wantCost {
				t.Fatalf("credits = %d, want %d", got, 3-tc.wantCost)
			}
		})
	}
}

// Every rejected vote must leave the voter's credits and the vote table alone.
func TestCreateVoteRejections(t *testing.T) {
	cases := []struct {
		name     string
		cfg      func(*config.Config)
		credits  int
		body     func(alice, bob *models.User) any
		status   int
		errorMsg string
	}{
		{
			name:     "voting paused",
			cfg:      func(c *config.Config) { c.VotingPaused = true },
			credits:  5,
			body:     func(_, bob *models.User) any { return voteBody(bob.ID, "pro-player") },
			status:   http.StatusForbidden,
			errorMsg: "Voting is currently paused by admin",
		},
		{
			name: "before the voting window",
			cfg: func(c *config.Config) {
				c.VotingStart, c.VotingEnd = time.Now().Add(time.Hour), time.Now().Add(2*time.Hour)
			},
			credits:  5,
			body:     func(_, bob *models.User) any { return voteBody(bob.ID, "pro-player") },
			status:   http.StatusForbidden,
			errorMsg: "Voting is closed outside the voting time",
		},
		{
			name: "after the voting window",
			cfg: func(c *config.Config) {
				c.VotingStart, c.VotingEnd = time.Now().Add(-2*time.Hour), time.Now().Add(-time.Hour)
			},
			credits:  5,
			body:     func(_, bob *models.User) any { return voteBody(bob.ID, "pro-player") },
			status:   http.StatusForbidden,
			errorMsg: "Voting is closed outside the voting time",
		},
		{
			name:     "malformed JSON",
			credits:  5,
			body:     func(_, _ *models.User) any { return `{"to_user_id":` },
			status:   http.StatusBadRequest,
			errorMsg: "Invalid request body",
		},
		{
			name:     "missing achievement",
			credits:  5,
			body:     func(_, bob *models.User) any { return map[string]any{"to_user_id": bob.ID} },
			status:   http.StatusBadRequest,
			errorMsg: "Invalid request body",
		},
		{
			name:     "unknown achievement",
			credits:  5,
			body:     func(_, bob *models.User) any { return voteBody(bob.ID, "best-dancer") },
			status:   http.StatusBadRequest,
			errorMsg: "Invalid achievement ID",
		},
		{
			name:     "negative voting disabled",
			cfg:      func(c *config.Config) { c.NegativeVotingDisabled = true },
			credits:  5,
			body:     func(_, bob *models.User) any { return voteBody(bob.ID, "rage-quitter") },
			status:   http.StatusForbidden,
			errorMsg: "Negative voting is currently disabled by admin",
		},
		{
			name:     "points above 3",
			credits:  5,
			body:     func(_, bob *models.User) any { return voteBody(bob.ID, "pro-player", "points", 4) },
			status:   http.StatusBadRequest,
			errorMsg: "Points must be between 1 and 3",
		},
		{
			name:     "negative points",
			credits:  5,
			body:     func(_, bob *models.User) any { return voteBody(bob.ID, "pro-player", "points", -1) },
			status:   http.StatusBadRequest,
			errorMsg: "Points must be between 1 and 3",
		},
		{
			name:     "self vote",
			credits:  5,
			body:     func(alice, _ *models.User) any { return voteBody(alice.ID, "pro-player") },
			status:   http.StatusBadRequest,
			errorMsg: "Cannot vote for yourself",
		},
		{
			name:     "unknown target",
			credits:  5,
			body:     func(_, _ *models.User) any { return voteBody(9999, "pro-player") },
			status:   http.StatusBadRequest,
			errorMsg: "Target user not found",
		},
		{
			name:     "not enough credits for points",
			credits:  2,
			body:     func(_, bob *models.User) any { return voteBody(bob.ID, "pro-player", "points", 3) },
			status:   http.StatusPaymentRequired,
			errorMsg: "Insufficient credits",
		},
		{
			name:     "negative vote above its point limit",
			credits:  10,
			body:     func(_, bob *models.User) any { return voteBody(bob.ID, "toxic", "points", 2) },
			status:   http.StatusBadRequest,
			errorMsg: "Negative votes can give at most 1 point(s)",
		},
		{
			name:     "not enough credits for a negative vote",
			credits:  2,
			body:     func(_, bob *models.User) any { return voteBody(bob.ID, "toxic") },
			status:   http.StatusPaymentRequired,
			errorMsg: "Insufficient credits",
		},
		{
			name:     "no credits",
			credits:  0,
			body:     func(_, bob *models.User) any { return voteBody(bob.ID, "pro-player") },
			status:   http.StatusPaymentRequired,
			errorMsg: "Insufficient credits",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var opts []func(*config.Config)
			if tc.cfg != nil {
				opts = append(opts, tc.cfg)
			}
			e := newEnv(t, opts...)
			alice := e.user(aliceSteamID, "alice", tc.credits)
			bob := e.user(bobSteamID, "bob", 0)

			w := e.do(http.MethodPost, "/api/v1/votes", e.token(alice), tc.body(alice, bob))
			wantStatus(t, w, tc.status)
			if got := errorOf(t, w); got != tc.errorMsg {
				t.Fatalf("error = %q, want %q", got, tc.errorMsg)
			}
			if got := e.reloadUser(alice.ID).Credits; got != tc.credits {
				t.Fatalf("credits = %d after rejected vote, want %d", got, tc.credits)
			}
			if n, err := e.votes.GetTotalVoteCount(); err != nil || n != 0 {
				t.Fatalf("vote count = %d, %v; want 0", n, err)
			}
		})
	}
}

// Point limit and price of negative votes come from the configuration; the
// price applies per point. Positive votes are not affected.
func TestCreateVoteNegativeLimitsConfigurable(t *testing.T) {
	e := newEnv(t, func(c *config.Config) {
		c.NegativeVoteMaxPoints = 2
		c.NegativeVoteCost = 4
	})
	alice := e.user(aliceSteamID, "alice", 10)
	bob := e.user(bobSteamID, "bob", 0)

	w := e.do(http.MethodGet, "/api/v1/voting-status", e.token(alice), nil)
	wantStatus(t, w, http.StatusOK)
	if s := decode[VotingStatusResponse](t, w); s.NegativeVoteMaxPoints != 2 || s.NegativeVoteCost != 4 {
		t.Fatalf("voting status = %+v, want 2 points at 4 credits", s)
	}

	w = e.do(http.MethodPost, "/api/v1/votes", e.token(alice), voteBody(bob.ID, "toxic", "points", 2))
	wantStatus(t, w, http.StatusCreated)
	if resp := decode[voteResponse](t, w); resp.Credits != 2 || resp.Vote.Points != 2 {
		t.Fatalf("credits = %d, points = %d, want 2/2", resp.Credits, resp.Vote.Points)
	}

	w = e.do(http.MethodPost, "/api/v1/votes", e.token(alice), voteBody(bob.ID, "pro-player", "points", 2))
	wantStatus(t, w, http.StatusCreated)
	if got := decode[voteResponse](t, w).Credits; got != 0 {
		t.Fatalf("credits after positive vote = %d, want 0", got)
	}
}

func TestCreateVoteInsufficientCreditsReportsBalance(t *testing.T) {
	e := newEnv(t)
	alice := e.user(aliceSteamID, "alice", 1)
	bob := e.user(bobSteamID, "bob", 0)

	w := e.do(http.MethodPost, "/api/v1/votes", e.token(alice), voteBody(bob.ID, "pro-player", "points", 2))
	wantStatus(t, w, http.StatusPaymentRequired)
	if got := decode[struct {
		Credits int `json:"credits"`
	}](t, w).Credits; got != 1 {
		t.Fatalf("credits in 402 response = %d, want 1", got)
	}
}

// Credits that accrued since the last refill are added before the
// affordability check, so a user at 0 can vote once an interval has passed.
func TestCreateVoteRefillsCreditsFirst(t *testing.T) {
	e := newEnv(t)
	// 2.5 intervals ago: two credits are due.
	last := time.Now().Add(-25 * time.Minute)
	alice := e.userAt(aliceSteamID, "alice", 0, last)
	bob := e.user(bobSteamID, "bob", 0)

	w := e.do(http.MethodPost, "/api/v1/votes", e.token(alice), voteBody(bob.ID, "pro-player"))
	wantStatus(t, w, http.StatusCreated)
	if got := decode[voteResponse](t, w).Credits; got != 1 {
		t.Fatalf("credits after refill and vote = %d, want 1", got)
	}
}

func TestCreateVoteNegativeAllowedWhenOnlyPositiveRequired(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.NegativeVotingDisabled = true })
	alice := e.user(aliceSteamID, "alice", 1)
	bob := e.user(bobSteamID, "bob", 0)

	w := e.do(http.MethodPost, "/api/v1/votes", e.token(alice), voteBody(bob.ID, "good-sport"))
	wantStatus(t, w, http.StatusCreated)
}

func TestCreateVoteRequiresAuthentication(t *testing.T) {
	e := newEnv(t)
	bob := e.user(bobSteamID, "bob", 0)
	w := e.do(http.MethodPost, "/api/v1/votes", "", voteBody(bob.ID, "pro-player"))
	wantStatus(t, w, http.StatusUnauthorized)
}

// The live broadcast must hide the voter exactly as the timeline does.
func TestCreateVoteBroadcastVisibility(t *testing.T) {
	cases := []struct {
		mode       string
		secret     bool
		wantHidden bool
	}{
		{"user_choice", false, false},
		{"user_choice", true, true},
		{"all_secret", false, true},
		{"all_public", true, false},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("%s/secret=%v", tc.mode, tc.secret), func(t *testing.T) {
			e := newEnv(t, func(c *config.Config) { c.VoteVisibilityMode = tc.mode })
			alice := e.user(aliceSteamID, "alice", 1)
			bob := e.user(bobSteamID, "bob", 0)
			ws := e.connectWS(bob)

			w := e.do(http.MethodPost, "/api/v1/votes", e.token(alice), voteBody(bob.ID, "stratege", "is_secret", tc.secret))
			wantStatus(t, w, http.StatusCreated)

			var p websocket.VotePayload
			if err := json.Unmarshal(ws.next(string(websocket.MessageTypeNewVote)).Payload, &p); err != nil {
				t.Fatal(err)
			}
			if p.ToUserID != bob.ID || p.AchievementID != "stratege" || p.Achievement != "Stratege" || !p.IsPositive || p.Points != 1 {
				t.Fatalf("payload = %+v", p)
			}
			if tc.wantHidden {
				if p.FromUserID != 0 || p.FromUsername != "Anonym" || p.FromAvatar != "" || !p.IsSecret {
					t.Fatalf("voter not hidden: %+v", p)
				}
			} else {
				if p.FromUserID != alice.ID || p.FromUsername != "alice" || p.FromAvatar != alice.AvatarSmall || p.IsSecret {
					t.Fatalf("voter hidden or wrong: %+v", p)
				}
			}
		})
	}
}

func TestCreateVoteBroadcastsNewKing(t *testing.T) {
	e := newEnv(t)
	alice := e.user(aliceSteamID, "alice", 1)
	bob := e.user(bobSteamID, "bob", 0)
	ws := e.connectWS(alice)

	w := e.do(http.MethodPost, "/api/v1/votes", e.token(alice), voteBody(bob.ID, "pro-player"))
	wantStatus(t, w, http.StatusCreated)

	var king websocket.NewKingPayload
	if err := json.Unmarshal(ws.next(string(websocket.MessageTypeNewKing)).Payload, &king); err != nil {
		t.Fatal(err)
	}
	if king.UserID != bob.ID || king.Username != "bob" || king.Avatar != bob.AvatarURL {
		t.Fatalf("new king = %+v, want bob", king)
	}
}

func TestTimelineAppliesVisibilityMode(t *testing.T) {
	cases := []struct {
		mode             string
		wantOpenHidden   bool
		wantSecretHidden bool
	}{
		{"user_choice", false, true},
		{"all_secret", true, true},
		{"all_public", false, false},
	}
	for _, tc := range cases {
		t.Run(tc.mode, func(t *testing.T) {
			e := newEnv(t)
			alice := e.user(aliceSteamID, "alice", 0)
			bob := e.user(bobSteamID, "bob", 0)
			carol := e.user(carolSteamID, "carol", 0)
			mustVote(t, e, alice, bob, "pro-player", false)
			mustVote(t, e, carol, bob, "toxic", true)

			e.cfg.VoteVisibilityMode = tc.mode
			w := e.do(http.MethodGet, "/api/v1/votes", e.token(bob), nil)
			wantStatus(t, w, http.StatusOK)
			votes := decode[struct {
				Votes []models.VoteWithDetails `json:"votes"`
			}](t, w).Votes
			if len(votes) != 2 {
				t.Fatalf("got %d votes, want 2", len(votes))
			}
			for _, v := range votes {
				var from *models.User
				wantHidden := tc.wantOpenHidden
				switch v.AchievementID {
				case "pro-player":
					from = alice
				case "toxic":
					from, wantHidden = carol, tc.wantSecretHidden
				default:
					t.Fatalf("unexpected vote %+v", v)
				}
				if wantHidden && v.FromUser != models.AnonymousUser() {
					t.Fatalf("%s: voter visible: %+v", v.AchievementID, v.FromUser)
				}
				if !wantHidden && (v.FromUser.ID != from.ID || v.FromUser.SteamID != from.SteamID) {
					t.Fatalf("%s: voter = %+v, want %s", v.AchievementID, v.FromUser, from.Username)
				}
				if v.ToUser.ID != bob.ID {
					t.Fatalf("%s: target = %+v", v.AchievementID, v.ToUser)
				}
			}
		})
	}
}

func TestTimelineEmptyIsArray(t *testing.T) {
	e := newEnv(t)
	alice := e.user(aliceSteamID, "alice", 0)
	w := e.do(http.MethodGet, "/api/v1/votes", e.token(alice), nil)
	wantStatus(t, w, http.StatusOK)
	if got := w.Body.String(); got != `{"votes":[]}` {
		t.Fatalf("body = %s, want an empty array", got)
	}
}

func mustVote(t *testing.T, e *testEnv, from, to *models.User, achievement string, secret bool) *models.Vote {
	t.Helper()
	v := &models.Vote{FromUserID: from.ID, ToUserID: to.ID, AchievementID: achievement, Points: 1, IsSecret: secret}
	if err := e.votes.Create(v); err != nil {
		t.Fatalf("create vote: %v", err)
	}
	return v
}

type rankingMeResponse struct {
	Rank          *repository.PlayerRanking `json:"rank"`
	TotalVotes    int                       `json:"total_votes"`
	MinVotes      int                       `json:"min_votes_for_ranking"`
	RankingActive bool                      `json:"ranking_active"`
}

func TestRankingActivatesAtMinimumVotes(t *testing.T) {
	e := newEnv(t) // MinVotesForRanking = 3
	alice := e.user(aliceSteamID, "alice", 0)
	bob := e.user(bobSteamID, "bob", 0)
	carol := e.user(carolSteamID, "carol", 0)
	mustVote(t, e, alice, bob, "pro-player", false)
	mustVote(t, e, carol, bob, "teamplayer", false)

	w := e.do(http.MethodGet, "/api/v1/ranking/me", e.token(bob), nil)
	wantStatus(t, w, http.StatusOK)
	me := decode[rankingMeResponse](t, w)
	if me.RankingActive || me.Rank != nil || me.TotalVotes != 2 || me.MinVotes != 3 {
		t.Fatalf("below threshold: %+v", me)
	}
	all := decode[GlobalRankingResponse](t, e.do(http.MethodGet, "/api/v1/ranking", e.token(bob), nil))
	if all.RankingActive || all.TotalVotes != 2 || all.MinVotesForRanking != 3 {
		t.Fatalf("global below threshold: %+v", all)
	}

	mustVote(t, e, alice, carol, "toxic", true)

	me = decode[rankingMeResponse](t, e.do(http.MethodGet, "/api/v1/ranking/me", e.token(bob), nil))
	if !me.RankingActive || me.Rank == nil || me.TotalVotes != 3 {
		t.Fatalf("at threshold: %+v", me)
	}
	if me.Rank.Rank != 1 || me.Rank.User.ID != bob.ID || me.Rank.NetVotes != 2 {
		t.Fatalf("bob's rank = %+v, want rank 1 with 2 net votes", me.Rank)
	}

	all = decode[GlobalRankingResponse](t, e.do(http.MethodGet, "/api/v1/ranking", e.token(bob), nil))
	if !all.RankingActive || len(all.Rankings) != 3 || all.Rankings[0].User.ID != bob.ID {
		t.Fatalf("global at threshold: %+v", all)
	}
	if last := all.Rankings[2]; last.User.ID != carol.ID || last.NetVotes != -1 {
		t.Fatalf("last place = %+v, want carol with -1", last)
	}
}

func TestChampionsAndLeaderboard(t *testing.T) {
	e := newEnv(t)
	alice := e.user(aliceSteamID, "alice", 0)
	bob := e.user(bobSteamID, "bob", 0)
	carol := e.user(carolSteamID, "carol", 0)
	mustVote(t, e, alice, bob, "pro-player", false)
	mustVote(t, e, carol, bob, "pro-player", false)
	mustVote(t, e, bob, carol, "pro-player", false)

	champs := decode[struct {
		Champions repository.ChampionsResult `json:"champions"`
	}](t, e.do(http.MethodGet, "/api/v1/champions", e.token(alice), nil)).Champions
	if champs.King == nil || champs.King.User.ID != bob.ID || champs.Second == nil || champs.Second.User.ID != carol.ID {
		t.Fatalf("champions = king %+v, second %+v", champs.King, champs.Second)
	}

	board := decode[struct {
		Leaderboard []repository.AchievementLeaderboard `json:"leaderboard"`
	}](t, e.do(http.MethodGet, "/api/v1/leaderboard", e.token(alice), nil)).Leaderboard
	var found bool
	for _, a := range board {
		if a.Achievement.ID != "pro-player" {
			continue
		}
		found = true
		if len(a.Leaders) != 2 || a.Leaders[0].User.ID != bob.ID || a.Leaders[0].VoteCount != 2 {
			t.Fatalf("pro-player leaders = %+v", a.Leaders)
		}
	}
	if !found {
		t.Fatalf("pro-player missing from leaderboard %+v", board)
	}
}

func TestToggleVoteInvalidation(t *testing.T) {
	e := newEnv(t) // MinVotesForRanking = 3
	admin := e.user(adminSteamID, "admin", 0)
	alice := e.user(aliceSteamID, "alice", 0)
	bob := e.user(bobSteamID, "bob", 0)
	v := mustVote(t, e, alice, bob, "pro-player", false)
	adminTok := e.token(admin)
	ws := e.connectWS(bob)

	path := fmt.Sprintf("/api/v1/admin/votes/%d/invalidate", v.ID)
	type toggleResponse struct {
		VoteID        uint64 `json:"vote_id"`
		IsInvalidated bool   `json:"is_invalidated"`
	}

	w := e.do(http.MethodPut, path, adminTok, nil)
	wantStatus(t, w, http.StatusOK)
	if got := decode[toggleResponse](t, w); got.VoteID != v.ID || !got.IsInvalidated {
		t.Fatalf("first toggle = %+v", got)
	}
	var p struct {
		VoteID        uint64 `json:"vote_id"`
		IsInvalidated bool   `json:"is_invalidated"`
	}
	if err := json.Unmarshal(ws.next(string(websocket.MessageTypeVoteInvalidation)).Payload, &p); err != nil {
		t.Fatal(err)
	}
	if p.VoteID != v.ID || !p.IsInvalidated {
		t.Fatalf("broadcast = %+v", p)
	}
	// Invalidated votes no longer count.
	if n, err := e.votes.GetTotalVoteCount(); err != nil || n != 0 {
		t.Fatalf("valid vote count = %d, %v; want 0", n, err)
	}

	w = e.do(http.MethodPut, path, adminTok, nil)
	wantStatus(t, w, http.StatusOK)
	if got := decode[toggleResponse](t, w); got.IsInvalidated {
		t.Fatalf("second toggle = %+v, want restored", got)
	}

	wantStatus(t, e.do(http.MethodPut, "/api/v1/admin/votes/abc/invalidate", adminTok, nil), http.StatusBadRequest)
	wantStatus(t, e.do(http.MethodPut, "/api/v1/admin/votes/9999/invalidate", adminTok, nil), http.StatusNotFound)
	// Non-admins are stopped by the admin middleware.
	wantStatus(t, e.do(http.MethodPut, path, e.token(alice), nil), http.StatusForbidden)
}
