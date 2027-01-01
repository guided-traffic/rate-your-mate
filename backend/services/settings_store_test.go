package services

import (
	"maps"
	"testing"
	"time"

	"github.com/guided-traffic/rate-your-mate/backend/config"
	"github.com/guided-traffic/rate-your-mate/backend/database"
	"github.com/guided-traffic/rate-your-mate/backend/repository"
)

// settingsStore starts a store on the current database, as a start of the
// backend with the environment in cfg does.
func settingsStore(t *testing.T, cfg *config.Config) *SettingsStore {
	t.Helper()
	s, err := NewSettingsStore(cfg, repository.NewSettingsRepository())
	if err != nil {
		t.Fatalf("NewSettingsStore: %v", err)
	}
	return s
}

func saveSettings(t *testing.T, settings map[string]string) {
	t.Helper()
	if err := repository.NewSettingsRepository().Save(settings); err != nil {
		t.Fatal(err)
	}
}

func storedSettings(t *testing.T) map[string]string {
	t.Helper()
	settings, err := repository.NewSettingsRepository().GetAll()
	if err != nil {
		t.Fatal(err)
	}
	return settings
}

func update(t *testing.T, s *SettingsStore, fn func(*config.RuntimeSettings)) {
	t.Helper()
	if _, err := s.Update(fn); err != nil {
		t.Fatalf("Update: %v", err)
	}
}

// Only what differs from the deployment is stored, so a later change of the
// deployment reaches every setting an admin left alone.
func TestSettingsStorePrecedence(t *testing.T) {
	initDB(t)
	deployment := func(creditMax, interval int) *config.Config {
		return &config.Config{CreditMax: creditMax, CreditIntervalMinutes: interval, VoteVisibilityMode: "user_choice"}
	}

	cfg := deployment(5, 10)
	s := settingsStore(t, cfg)
	if r := cfg.Runtime(); r.CreditMax != 5 || r.CreditIntervalMinutes != 10 || r.VoteVisibilityMode != "user_choice" {
		t.Fatalf("without stored settings: %+v", r)
	}

	// The form of the admin panel always sends both values.
	update(t, s, func(r *config.RuntimeSettings) { r.CreditMax, r.CreditIntervalMinutes = 7, 10 })
	if got := storedSettings(t); !maps.Equal(got, map[string]string{settingCreditMax: "7"}) {
		t.Fatalf("stored = %v, want only credit_max", got)
	}

	// The deployment changes both: the admin's value stays, the other follows.
	cfg = deployment(8, 15)
	s = settingsStore(t, cfg)
	if r := cfg.Runtime(); r.CreditMax != 7 || r.CreditIntervalMinutes != 15 {
		t.Fatalf("after a new deployment: %+v", r)
	}

	// Entering the value of the deployment hands the setting back to it.
	update(t, s, func(r *config.RuntimeSettings) { r.CreditMax = 8 })
	cfg = deployment(9, 15)
	settingsStore(t, cfg)
	if got := cfg.Runtime().CreditMax; got != 9 {
		t.Fatalf("credit_max = %d, want 9 from the deployment", got)
	}
}

func TestSettingsStoreCountdown(t *testing.T) {
	base := time.Now().Truncate(time.Second)
	envTarget, newTarget, adminTarget := base.Add(time.Hour), base.Add(3*time.Hour), base.Add(2*time.Hour)
	restart := func(env time.Time) (*config.Config, *SettingsStore) {
		cfg := &config.Config{CountdownTarget: env}
		return cfg, settingsStore(t, cfg)
	}
	want := func(step string, cfg *config.Config, target time.Time) {
		t.Helper()
		if got := cfg.Runtime().CountdownTarget; !got.Equal(target) {
			t.Fatalf("%s: countdown = %v, want %v", step, got, target)
		}
	}

	initDB(t)
	_, s := restart(envTarget)
	update(t, s, func(r *config.RuntimeSettings) { r.CountdownTarget = adminTarget })
	cfg, s := restart(envTarget)
	want("set by an admin", cfg, adminTarget)

	// Without a marker the countdown of the deployment would come back.
	update(t, s, func(r *config.RuntimeSettings) { r.CountdownTarget = time.Time{} })
	cfg, _ = restart(envTarget)
	want("removed by an admin", cfg, time.Time{})
	cfg, _ = restart(newTarget)
	want("new target in the deployment", cfg, newTarget)

	// An expired countdown leaves nothing behind that hides the next one.
	saveSettings(t, map[string]string{settingCountdownTarget: base.Add(-time.Hour).UTC().Format(time.RFC3339)})
	cfg, s = restart(time.Time{})
	hub, _ := runningHub(t)
	NewCountdownService(cfg, hub, repository.NewUserRepository(), s).checkCountdown()
	if got := storedSettings(t); len(got) != 0 {
		t.Fatalf("stored after expiry: %v", got)
	}
	cfg, _ = restart(newTarget)
	want("next target in the deployment", cfg, newTarget)
}

// A countdown that cannot be stored as expired stays and is tried again.
func TestCountdownRetriesAfterStorageFailure(t *testing.T) {
	initDB(t)
	cfg := &config.Config{VotingPaused: true, CountdownTarget: time.Now().Add(-time.Minute)}
	hub, ws := runningHub(t)
	svc := NewCountdownService(cfg, hub, repository.NewUserRepository(), settingsStore(t, cfg))

	rename := func(from, to string) {
		t.Helper()
		if _, err := database.DB.Exec("ALTER TABLE " + from + " RENAME TO " + to); err != nil {
			t.Fatal(err)
		}
	}
	rename("app_settings", "gone")
	svc.checkCountdown()
	if r := cfg.Runtime(); !r.VotingPaused || r.CountdownTarget.IsZero() {
		t.Fatalf("applied although not stored: %+v", r)
	}
	ws.expectSilence(200 * time.Millisecond)

	rename("gone", "app_settings")
	svc.checkCountdown()
	if r := cfg.Runtime(); r.VotingPaused || !r.CountdownTarget.IsZero() {
		t.Fatalf("not applied on the second try: %+v", r)
	}
}

func TestSettingsStoreRejectsInvalidValues(t *testing.T) {
	for name, value := range map[string]string{
		settingCreditInterval:  "0",
		settingCreditMax:       "many",
		settingMinVotes:        "",
		settingNegativeOff:     "maybe",
		settingVotingPausedAt:  "yesterday",
		settingVotingWindow:    "2026-12-28T08:00:00Z",
		settingCountdownTarget: "soon",
	} {
		t.Run(name, func(t *testing.T) {
			r := config.RuntimeSettings{}
			if err := applyStored(&r, map[string]string{name: value}); err == nil {
				t.Fatalf("%q accepted", value)
			}
		})
	}
}
