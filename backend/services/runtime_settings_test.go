package services

import (
	"sync"
	"testing"
	"time"

	"github.com/guided-traffic/rate-your-mate/backend/config"
	"github.com/guided-traffic/rate-your-mate/backend/models"
	"github.com/guided-traffic/rate-your-mate/backend/repository"
)

// The countdown goroutine writes the runtime settings while request
// goroutines read them. Run with -race.
func TestRuntimeSettingsCountdownRace(t *testing.T) {
	initDB(t)
	repo := repository.NewUserRepository()
	hub, _ := runningHub(t)
	for i := 0; i < 20; i++ {
		cfg := &config.Config{CreditIntervalMinutes: 10, CreditMax: 10}
		cfg.UpdateRuntime(func(r *config.RuntimeSettings) {
			r.VotingPaused = true
			r.VotingPausedAt = time.Now().Add(-time.Minute)
			r.CountdownTarget = time.Now().Add(-time.Second)
		})
		credits := NewCreditService(cfg, repo)
		countdown := NewCountdownService(cfg, hub, repo, repository.NewSettingsRepository())

		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			countdown.checkCountdown()
		}()
		go func() {
			defer wg.Done()
			credits.GetTimeUntilNextCredit(&models.User{Credits: 1, LastCreditAt: time.Now()})
		}()
		wg.Wait()
		if r := cfg.Runtime(); r.VotingPaused || !r.CountdownTarget.IsZero() {
			t.Fatalf("countdown did not lift the pause: %+v", r)
		}
	}
}

// Without stored settings the values from the environment stay.
func TestRestoreSettingsKeepsDefaults(t *testing.T) {
	initDB(t)
	cfg := &config.Config{VoteVisibilityMode: "all_secret", CreditMax: 5}
	before := cfg.Runtime()
	if err := RestoreSettings(cfg, repository.NewSettingsRepository()); err != nil {
		t.Fatal(err)
	}
	if after := cfg.Runtime(); after != before {
		t.Fatalf("settings changed: %+v -> %+v", before, after)
	}
}
