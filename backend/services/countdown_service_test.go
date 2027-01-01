package services

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/guided-traffic/rate-your-mate/backend/config"
	"github.com/guided-traffic/rate-your-mate/backend/models"
	"github.com/guided-traffic/rate-your-mate/backend/repository"
	"github.com/guided-traffic/rate-your-mate/backend/websocket"
)

func settingsPayload(t *testing.T, data []byte) websocket.SettingsPayload {
	t.Helper()
	var msg struct {
		Payload websocket.SettingsPayload `json:"payload"`
	}
	if err := json.Unmarshal(data, &msg); err != nil {
		t.Fatal(err)
	}
	return msg.Payload
}

func TestCountdownExpiryLiftsPauseAndShiftsCredits(t *testing.T) {
	initDB(t)
	repo := repository.NewUserRepository()
	start := time.Now().Add(-30 * time.Minute)
	u := &models.User{SteamID: "76561198000000001", Username: "alice", LastCreditAt: start}
	if err := repo.Create(u); err != nil {
		t.Fatal(err)
	}

	cfg := &config.Config{
		CreditIntervalMinutes: 10,
		CreditMax:             7,
		VoteVisibilityMode:    "all_secret",
		VotingPaused:          true,
		VotingPausedAt:        time.Now().Add(-10 * time.Minute),
		CountdownTarget:       time.Now().Add(-time.Second),
	}
	saveSettings(t, map[string]string{settingVotingPausedAt: cfg.VotingPausedAt.UTC().Format(time.RFC3339)})
	hub, ws := runningHub(t)
	NewCountdownService(cfg, hub, repo, settingsStore(t, cfg)).checkCountdown()

	if cfg.VotingPaused || !cfg.VotingPausedAt.IsZero() || !cfg.CountdownTarget.IsZero() {
		t.Fatalf("after expiry: paused=%v pausedAt=%v target=%v", cfg.VotingPaused, cfg.VotingPausedAt, cfg.CountdownTarget)
	}

	if stored := storedSettings(t); len(stored) != 0 {
		t.Fatalf("still stored: %v", stored)
	}

	p := settingsPayload(t, ws.next(string(websocket.MessageTypeSettingsUpdate)))
	if p.VotingPaused || p.CountdownTarget != nil || p.CreditMax != 7 || p.VoteVisibilityMode != "all_secret" {
		t.Fatalf("broadcast = %+v", p)
	}

	// The ten paused minutes are not credited.
	got, err := repo.GetByID(u.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := start.Add(10 * time.Minute)
	if d := got.LastCreditAt.Sub(want); d < -5*time.Second || d > 5*time.Second {
		t.Fatalf("last_credit_at = %v, want about %v", got.LastCreditAt, want)
	}
}

func TestCountdownNoOps(t *testing.T) {
	future := time.Now().Add(time.Hour)
	cases := []struct {
		name       string
		target     time.Time
		wantTarget bool
	}{
		{"no countdown", time.Time{}, false},
		{"countdown in the future", future, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			initDB(t)
			hub, ws := runningHub(t)
			cfg := &config.Config{VotingPaused: true, CountdownTarget: tc.target}
			NewCountdownService(cfg, hub, repository.NewUserRepository(), settingsStore(t, cfg)).checkCountdown()
			if r := cfg.Runtime(); !r.VotingPaused || r.CountdownTarget.IsZero() == tc.wantTarget {
				t.Fatalf("paused=%v target=%v", r.VotingPaused, r.CountdownTarget)
			}
			ws.expectSilence(200 * time.Millisecond)
		})
	}
}

// An expired countdown with voting not paused is cleared without a broadcast.
func TestCountdownExpiryWithoutPause(t *testing.T) {
	initDB(t)
	hub, ws := runningHub(t)
	cfg := &config.Config{CountdownTarget: time.Now().Add(-time.Minute)}
	NewCountdownService(cfg, hub, repository.NewUserRepository(), settingsStore(t, cfg)).checkCountdown()
	if !cfg.CountdownTarget.IsZero() || cfg.VotingPaused {
		t.Fatalf("target=%v paused=%v", cfg.CountdownTarget, cfg.VotingPaused)
	}
	ws.expectSilence(200 * time.Millisecond)
}

// The watcher started by Start lifts the pause on its own once the target
// passes; Stop ends it.
func TestCountdownWatcher(t *testing.T) {
	initDB(t)
	hub, ws := runningHub(t)
	cfg := &config.Config{VotingPaused: true, CountdownTarget: time.Now().Add(-time.Millisecond)}
	svc := NewCountdownService(cfg, hub, repository.NewUserRepository(), settingsStore(t, cfg))

	svc.Start()
	p := settingsPayload(t, ws.next(string(websocket.MessageTypeSettingsUpdate)))
	svc.Stop()

	if p.VotingPaused {
		t.Fatalf("broadcast = %+v", p)
	}
	// Stop synchronises with the watcher goroutine, so cfg is safe to read.
	if cfg.VotingPaused || !cfg.CountdownTarget.IsZero() {
		t.Fatalf("paused=%v target=%v", cfg.VotingPaused, cfg.CountdownTarget)
	}
}

// A COUNTDOWN_TARGET in the past expires again on every start. It must not
// lift a pause that was set after it, or no pause would survive a restart.
func TestExpiredCountdownKeepsLaterPause(t *testing.T) {
	initDB(t)
	pausedAt := time.Now().Add(-time.Hour).Truncate(time.Second)
	saveSettings(t, map[string]string{settingVotingPausedAt: pausedAt.UTC().Format(time.RFC3339)})
	cfg := &config.Config{CountdownTarget: time.Now().Add(-24 * time.Hour)}
	settings := settingsStore(t, cfg)

	hub, ws := runningHub(t)
	NewCountdownService(cfg, hub, repository.NewUserRepository(), settings).checkCountdown()

	if r := cfg.Runtime(); !r.VotingPaused || !r.VotingPausedAt.Equal(pausedAt) || !r.CountdownTarget.IsZero() {
		t.Fatalf("paused=%v at=%v target=%v", r.VotingPaused, r.VotingPausedAt, r.CountdownTarget)
	}
	if got := storedSettings(t)[settingVotingPausedAt]; got != pausedAt.UTC().Format(time.RFC3339) {
		t.Fatalf("stored pause = %q, want %v", got, pausedAt)
	}
	ws.expectSilence(200 * time.Millisecond)
}
