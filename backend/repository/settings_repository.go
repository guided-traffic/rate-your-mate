package repository

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/guided-traffic/rate-your-mate/backend/database"
)

// SettingsRepository stores the admin settings that have to survive a restart.
// All other admin settings are runtime state and start from the environment.
type SettingsRepository struct{}

// NewSettingsRepository creates a new settings repository
func NewSettingsRepository() *SettingsRepository {
	return &SettingsRepository{}
}

const (
	// settingVotingWindow holds "<start>/<end>", both RFC3339 in UTC. One row
	// for both values, so there is never a start without an end.
	settingVotingWindow = "voting_window"
	// settingVotingPausedAt holds when voting was paused, RFC3339 in UTC. The
	// row exists only while voting is paused.
	settingVotingPausedAt = "voting_paused_at"
	// settingVoteVisibilityMode holds the mode an admin chose last. Without the
	// row VOTE_VISIBILITY_MODE applies.
	settingVoteVisibilityMode = "vote_visibility_mode"
)

// get returns the value of a setting, or "" if it is not stored.
func (r *SettingsRepository) get(name string) (string, error) {
	var value string
	err := database.DB.QueryRow(`SELECT value FROM app_settings WHERE name = ?`, name).Scan(&value)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("failed to get setting %s: %w", name, err)
	}
	return value, nil
}

// set stores the value of a setting; "" removes it.
func (r *SettingsRepository) set(name, value string) error {
	query := `DELETE FROM app_settings WHERE name = ?`
	args := []any{name}
	if value != "" {
		query = `INSERT INTO app_settings (name, value) VALUES (?, ?)
			ON CONFLICT (name) DO UPDATE SET value = excluded.value, updated_at = CURRENT_TIMESTAMP`
		if database.IsMySQL() {
			query = `INSERT INTO app_settings (name, value) VALUES (?, ?)
				ON DUPLICATE KEY UPDATE value = VALUES(value), updated_at = CURRENT_TIMESTAMP`
		}
		args = append(args, value)
	}
	err := database.WithRetry(func() error {
		_, err := database.DB.Exec(query, args...)
		return err
	})
	if err != nil {
		return fmt.Errorf("failed to store setting %s: %w", name, err)
	}
	return nil
}

// GetVotingWindow returns the stored voting window, or two zero times if none
// is set.
func (r *SettingsRepository) GetVotingWindow() (start, end time.Time, err error) {
	value, err := r.get(settingVotingWindow)
	if err != nil || value == "" {
		return time.Time{}, time.Time{}, err
	}
	startText, endText, _ := strings.Cut(value, "/")
	if start, err = time.Parse(time.RFC3339, startText); err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("invalid stored voting window %q: %w", value, err)
	}
	if end, err = time.Parse(time.RFC3339, endText); err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("invalid stored voting window %q: %w", value, err)
	}
	return start, end, nil
}

// SetVotingWindow stores the voting window; two zero times remove it.
func (r *SettingsRepository) SetVotingWindow(start, end time.Time) error {
	if start.IsZero() || end.IsZero() {
		return r.set(settingVotingWindow, "")
	}
	return r.set(settingVotingWindow, start.UTC().Format(time.RFC3339)+"/"+end.UTC().Format(time.RFC3339))
}

// GetVotingPausedAt returns when voting was paused, or the zero time if it is
// not paused.
func (r *SettingsRepository) GetVotingPausedAt() (time.Time, error) {
	value, err := r.get(settingVotingPausedAt)
	if err != nil || value == "" {
		return time.Time{}, err
	}
	pausedAt, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid stored voting pause %q: %w", value, err)
	}
	return pausedAt, nil
}

// SetVotingPausedAt stores when voting was paused; the zero time stands for
// "not paused".
func (r *SettingsRepository) SetVotingPausedAt(pausedAt time.Time) error {
	if pausedAt.IsZero() {
		return r.set(settingVotingPausedAt, "")
	}
	return r.set(settingVotingPausedAt, pausedAt.UTC().Format(time.RFC3339))
}

// GetVoteVisibilityMode returns the stored visibility mode, or "" if no admin
// has chosen one yet.
func (r *SettingsRepository) GetVoteVisibilityMode() (string, error) {
	return r.get(settingVoteVisibilityMode)
}

// SetVoteVisibilityMode stores the visibility mode.
func (r *SettingsRepository) SetVoteVisibilityMode(mode string) error {
	return r.set(settingVoteVisibilityMode, mode)
}
