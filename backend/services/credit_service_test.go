package services

import (
	"testing"
	"time"

	"github.com/guided-traffic/rate-your-mate/backend/config"
	"github.com/guided-traffic/rate-your-mate/backend/models"
	"github.com/guided-traffic/rate-your-mate/backend/repository"
)

const interval = 10 * time.Minute

func newCreditFixture(t *testing.T, cfgMod func(*config.Config)) (*CreditService, *repository.UserRepository) {
	t.Helper()
	initDB(t)
	cfg := &config.Config{CreditIntervalMinutes: 10, CreditMax: 10}
	if cfgMod != nil {
		cfgMod(cfg)
	}
	repo := repository.NewUserRepository()
	return NewCreditService(cfg, repo), repo
}

func creditUser(t *testing.T, repo *repository.UserRepository, credits int, lastCreditAt time.Time) *models.User {
	t.Helper()
	u := &models.User{SteamID: "76561198000000001", Username: "alice", Credits: credits, LastCreditAt: lastCreditAt}
	if err := repo.Create(u); err != nil {
		t.Fatal(err)
	}
	return u
}

func stored(t *testing.T, repo *repository.UserRepository, id uint64) *models.User {
	t.Helper()
	u, err := repo.GetByID(id)
	if err != nil || u == nil {
		t.Fatalf("GetByID: %v", err)
	}
	return u
}

func TestCalculateAndUpdateCredits(t *testing.T) {
	cases := []struct {
		name        string
		credits     int
		elapsed     time.Duration
		max         int
		wantCredits int
		// wantShift is how far last_credit_at moves; -1 means unchanged.
		wantShift time.Duration
	}{
		{"less than one interval", 2, 9 * time.Minute, 10, 2, -1},
		{"exactly one interval", 2, interval + time.Second, 10, 3, interval},
		{"partial interval is kept for the next credit", 1, 25 * time.Minute, 10, 3, 2 * interval},
		{"capped at the maximum", 8, 50 * time.Minute, 10, 10, 5 * interval},
		{"already at the maximum, clock still advances", 10, 35 * time.Minute, 10, 10, 3 * interval},
		{"from zero to a low maximum", 0, 10 * interval, 3, 3, 10 * interval},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, repo := newCreditFixture(t, func(c *config.Config) { c.CreditMax = tc.max })
			last := time.Now().Add(-tc.elapsed).Truncate(time.Second)
			u := creditUser(t, repo, tc.credits, last)

			got, err := svc.CalculateAndUpdateCredits(u)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.wantCredits || u.Credits != tc.wantCredits {
				t.Fatalf("credits = %d (user %d), want %d", got, u.Credits, tc.wantCredits)
			}

			wantLast := last
			if tc.wantShift >= 0 {
				wantLast = last.Add(tc.wantShift)
			}
			s := stored(t, repo, u.ID)
			if s.Credits != tc.wantCredits || !s.LastCreditAt.Equal(wantLast) || !u.LastCreditAt.Equal(wantLast) {
				t.Fatalf("stored credits %d, last_credit_at %v (user %v); want %d, %v",
					s.Credits, s.LastCreditAt, u.LastCreditAt, tc.wantCredits, wantLast)
			}
		})
	}
}

// Calling twice in a row must not hand out the same interval twice.
func TestCalculateAndUpdateCreditsIsIdempotent(t *testing.T) {
	svc, repo := newCreditFixture(t, nil)
	u := creditUser(t, repo, 0, time.Now().Add(-25*time.Minute))

	first, err := svc.CalculateAndUpdateCredits(u)
	if err != nil {
		t.Fatal(err)
	}
	second, err := svc.CalculateAndUpdateCredits(stored(t, repo, u.ID))
	if err != nil {
		t.Fatal(err)
	}
	if first != 2 || second != 2 {
		t.Fatalf("credits = %d then %d, want 2 both times", first, second)
	}
}

func TestCalculateAndUpdateCreditsPaused(t *testing.T) {
	svc, repo := newCreditFixture(t, func(c *config.Config) { c.VotingPaused = true })
	last := time.Now().Add(-time.Hour).Truncate(time.Second)
	u := creditUser(t, repo, 1, last)

	got, err := svc.CalculateAndUpdateCredits(u)
	if err != nil || got != 1 {
		t.Fatalf("got %d, %v; want 1 while paused", got, err)
	}
	if s := stored(t, repo, u.ID); s.Credits != 1 || !s.LastCreditAt.Equal(last) {
		t.Fatalf("stored = %d / %v, want untouched", s.Credits, s.LastCreditAt)
	}
}

func TestGetTimeUntilNextCredit(t *testing.T) {
	svc, _ := newCreditFixture(t, nil)

	if d := svc.GetTimeUntilNextCredit(&models.User{Credits: 10, LastCreditAt: time.Now()}); d != 0 {
		t.Fatalf("at maximum: %v, want 0", d)
	}
	if d := svc.GetTimeUntilNextCredit(&models.User{Credits: 3, LastCreditAt: time.Now().Add(-time.Hour)}); d != 0 {
		t.Fatalf("overdue: %v, want 0", d)
	}
	d := svc.GetTimeUntilNextCredit(&models.User{Credits: 3, LastCreditAt: time.Now().Add(-4 * time.Minute)})
	if d < 5*time.Minute+50*time.Second || d > 6*time.Minute {
		t.Fatalf("remaining = %v, want about 6m", d)
	}

	svc.cfg.VotingPaused = true
	if d := svc.GetTimeUntilNextCredit(&models.User{Credits: 3, LastCreditAt: time.Now()}); d != -1 {
		t.Fatalf("paused: %v, want -1", d)
	}
}

func TestVoteCostDeduction(t *testing.T) {
	svc, repo := newCreditFixture(t, nil)
	u := creditUser(t, repo, 3, time.Now())

	if svc.CanAffordCost(u, 4) || !svc.CanAffordCost(u, 3) || !svc.CanAffordVote(u) {
		t.Fatal("affordability check wrong for 3 credits")
	}
	if svc.CanAffordVote(&models.User{Credits: 0}) {
		t.Fatal("user without credits can afford a vote")
	}

	if err := svc.DeductCost(u.ID, 2); err != nil {
		t.Fatal(err)
	}
	if err := svc.DeductVoteCost(u.ID); err != nil {
		t.Fatal(err)
	}
	if got := stored(t, repo, u.ID).Credits; got != 0 {
		t.Fatalf("credits = %d, want 0", got)
	}

	// The deduction is guarded in SQL: it never goes below zero.
	if err := svc.DeductVoteCost(u.ID); err == nil {
		t.Fatal("deduction without credits succeeded")
	}
	if err := svc.DeductCost(u.ID, 3); err == nil {
		t.Fatal("deduction of 3 without credits succeeded")
	}
	if got := stored(t, repo, u.ID).Credits; got != 0 {
		t.Fatalf("credits = %d after failed deduction, want 0", got)
	}
}

func TestVoteCost(t *testing.T) {
	svc, _ := newCreditFixture(t, func(c *config.Config) { c.NegativeVoteCost = 3 })
	for _, tc := range []struct {
		positive     bool
		points, want int
	}{
		{true, 1, 1},
		{true, 3, 3},
		{false, 1, 3},
		{false, 2, 6},
	} {
		if got := svc.VoteCost(tc.positive, tc.points); got != tc.want {
			t.Errorf("VoteCost(%v, %d) = %d, want %d", tc.positive, tc.points, got, tc.want)
		}
	}
}

// Only time inside the voting window earns credits, whenever the balance is
// calculated.
func TestCreditsOnlyAccrueInVotingWindow(t *testing.T) {
	const h = time.Hour
	cases := []struct {
		name             string
		last, start, end time.Duration // relative to now
		wantCredits      int
		wantLast         time.Duration
		wantNext         time.Duration // -1: no further credits
	}{
		{"before the window", -5 * h, h, 2 * h, 0, -5 * h, h + interval},
		{"last credit before the window opened", -5 * h, -25 * time.Minute, h, 2, -5 * time.Minute, 5 * time.Minute},
		{"last credit inside the window", -15 * time.Minute, -h, h, 1, -5 * time.Minute, 5 * time.Minute},
		{"window over, last interval counts up to the end", -2*h - 25*time.Minute, -5 * h, -2 * h, 2, -2*h - 5*time.Minute, -1},
		{"last credit after the window", -h, -5 * h, -2 * h, 0, -h, -1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now().Truncate(time.Second)
			svc, repo := newCreditFixture(t, func(c *config.Config) {
				c.VotingStart, c.VotingEnd = now.Add(tc.start), now.Add(tc.end)
			})
			u := creditUser(t, repo, 0, now.Add(tc.last))

			// The second call must not hand out anything again.
			for i := 0; i < 2; i++ {
				got, err := svc.CalculateAndUpdateCredits(stored(t, repo, u.ID))
				if err != nil || got != tc.wantCredits {
					t.Fatalf("call %d: credits = %d, %v; want %d", i+1, got, err, tc.wantCredits)
				}
			}
			s := stored(t, repo, u.ID)
			if !s.LastCreditAt.Equal(now.Add(tc.wantLast)) {
				t.Fatalf("last_credit_at = %v, want %v", s.LastCreditAt, now.Add(tc.wantLast))
			}
			next := svc.GetTimeUntilNextCredit(s)
			if d := next - tc.wantNext; (tc.wantNext == -1 && next != -1) || d > 0 || d < -5*time.Second {
				t.Fatalf("next credit in %v, want %v", next, tc.wantNext)
			}
		})
	}
}
