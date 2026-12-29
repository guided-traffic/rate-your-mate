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

// settingVotingWindow holds "<start>/<end>", both RFC3339 in UTC. One row for
// both values, so there is never a start without an end.
const settingVotingWindow = "voting_window"

// GetVotingWindow returns the stored voting window, or two zero times if none
// is set.
func (r *SettingsRepository) GetVotingWindow() (start, end time.Time, err error) {
	var value string
	err = database.DB.QueryRow(`SELECT value FROM app_settings WHERE name = ?`, settingVotingWindow).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("failed to get voting window: %w", err)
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
	query := `DELETE FROM app_settings WHERE name = ?`
	args := []any{settingVotingWindow}
	if !start.IsZero() && !end.IsZero() {
		query = `INSERT INTO app_settings (name, value) VALUES (?, ?)
			ON CONFLICT (name) DO UPDATE SET value = excluded.value, updated_at = CURRENT_TIMESTAMP`
		if database.IsMySQL() {
			query = `INSERT INTO app_settings (name, value) VALUES (?, ?)
				ON DUPLICATE KEY UPDATE value = VALUES(value), updated_at = CURRENT_TIMESTAMP`
		}
		args = append(args, start.UTC().Format(time.RFC3339)+"/"+end.UTC().Format(time.RFC3339))
	}
	err := database.WithRetry(func() error {
		_, err := database.DB.Exec(query, args...)
		return err
	})
	if err != nil {
		return fmt.Errorf("failed to store voting window: %w", err)
	}
	return nil
}
