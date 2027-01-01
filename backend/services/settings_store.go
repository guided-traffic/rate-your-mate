package services

import (
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/guided-traffic/rate-your-mate/backend/config"
	"github.com/guided-traffic/rate-your-mate/backend/repository"
)

// Names of the stored settings
const (
	settingCreditInterval  = "credit_interval_minutes"
	settingCreditMax       = "credit_max"
	settingMinVotes        = "min_votes_for_ranking"
	settingNegativeOff     = "negative_voting_disabled"
	settingVisibility      = "vote_visibility_mode"
	settingVotingPausedAt  = "voting_paused_at" // only while voting is paused
	settingVotingWindow    = "voting_window"    // "<start>/<end>"
	settingCountdownTarget = "countdown_target" // or clearedPrefix + the target of the deployment
)

// clearedPrefix marks that an admin removed the countdown of the deployment.
// The removed target is part of the value, so that a new COUNTDOWN_TARGET
// applies again.
const clearedPrefix = "cleared/"

// SettingsStore changes the runtime settings and keeps them in the database,
// so that they survive a restart. Every change has to go through Update.
//
// A setting is stored only while it differs from the value of the deployment
// (the environment). So a new value in the deployment applies unless an admin
// chose another one, and entering the deployment's value in the admin panel
// hands the setting back to the deployment.
type SettingsStore struct {
	cfg      *config.Config
	repo     *repository.SettingsRepository
	deployed config.RuntimeSettings

	// mu keeps the stored and the runtime settings the same when several
	// changes come at once.
	mu sync.Mutex
}

// NewSettingsStore creates the store and applies the stored settings to cfg,
// whose runtime settings must still be those of the deployment.
func NewSettingsStore(cfg *config.Config, repo *repository.SettingsRepository) (*SettingsStore, error) {
	s := &SettingsStore{cfg: cfg, repo: repo, deployed: cfg.Runtime()}
	stored, err := repo.GetAll()
	if err != nil {
		return nil, err
	}
	settings := s.deployed
	if err := applyStored(&settings, stored); err != nil {
		return nil, err
	}
	cfg.UpdateRuntime(func(r *config.RuntimeSettings) { *r = settings })
	if len(stored) > 0 {
		log.Printf("Admin settings from the database, they take precedence over the environment: %v", stored)
	}
	return s, nil
}

// Update applies fn to the runtime settings and returns the result. The
// settings are stored first; if that fails, nothing changes.
func (s *SettingsStore) Update(fn func(*config.RuntimeSettings)) (config.RuntimeSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current := s.cfg.Runtime()
	next := current
	fn(&next)
	if next == current {
		return current, nil
	}
	if err := s.repo.Save(s.toStore(next)); err != nil {
		return current, err
	}
	return s.cfg.UpdateRuntime(func(r *config.RuntimeSettings) { *r = next }), nil
}

// toStore returns the value to store for every setting, empty for those that
// are the same in the deployment.
func (s *SettingsStore) toStore(r config.RuntimeSettings) map[string]string {
	values, deployed := encodeSettings(r), encodeSettings(s.deployed)
	for name, value := range values {
		if value == deployed[name] {
			values[name] = ""
		}
	}
	if r.CountdownTarget.IsZero() && s.deployed.CountdownTarget.After(time.Now()) {
		values[settingCountdownTarget] = clearedPrefix + deployed[settingCountdownTarget]
	}
	return values
}

func encodeSettings(r config.RuntimeSettings) map[string]string {
	values := map[string]string{
		settingCreditInterval:  strconv.Itoa(r.CreditIntervalMinutes),
		settingCreditMax:       strconv.Itoa(r.CreditMax),
		settingMinVotes:        strconv.Itoa(r.MinVotesForRanking),
		settingNegativeOff:     strconv.FormatBool(r.NegativeVotingDisabled),
		settingVisibility:      r.VoteVisibilityMode,
		settingVotingPausedAt:  "",
		settingVotingWindow:    "",
		settingCountdownTarget: encodeTime(r.CountdownTarget),
	}
	if r.VotingPaused {
		values[settingVotingPausedAt] = encodeTime(r.VotingPausedAt)
	}
	if r.HasVotingWindow() {
		values[settingVotingWindow] = encodeTime(r.VotingStart) + "/" + encodeTime(r.VotingEnd)
	}
	return values
}

// encodeTime returns t as RFC3339 in UTC, or "" for the zero time.
func encodeTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// applyStored overwrites the settings of the deployment in r with the stored
// ones.
func applyStored(r *config.RuntimeSettings, stored map[string]string) error {
	deployedCountdown := encodeTime(r.CountdownTarget)
	for name, value := range stored {
		var err error
		switch name {
		case settingCreditInterval:
			// The credit service divides by the interval
			if r.CreditIntervalMinutes, err = strconv.Atoi(value); err == nil && r.CreditIntervalMinutes < 1 {
				err = fmt.Errorf("must be at least 1")
			}
		case settingCreditMax:
			r.CreditMax, err = strconv.Atoi(value)
		case settingMinVotes:
			r.MinVotesForRanking, err = strconv.Atoi(value)
		case settingNegativeOff:
			r.NegativeVotingDisabled, err = strconv.ParseBool(value)
		case settingVisibility:
			r.VoteVisibilityMode = value
		case settingVotingPausedAt:
			r.VotingPaused = true
			r.VotingPausedAt, err = time.Parse(time.RFC3339, value)
		case settingVotingWindow:
			start, end, _ := strings.Cut(value, "/")
			if r.VotingStart, err = time.Parse(time.RFC3339, start); err == nil {
				r.VotingEnd, err = time.Parse(time.RFC3339, end)
			}
		case settingCountdownTarget:
			if cleared, ok := strings.CutPrefix(value, clearedPrefix); !ok {
				r.CountdownTarget, err = time.Parse(time.RFC3339, value)
			} else if cleared == deployedCountdown {
				r.CountdownTarget = time.Time{}
			}
		}
		if err != nil {
			return fmt.Errorf("invalid stored setting %s=%q: %w", name, value, err)
		}
	}
	return nil
}
