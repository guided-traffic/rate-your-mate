package repository

import (
	"fmt"

	"github.com/guided-traffic/rate-your-mate/backend/database"
)

// SettingsRepository stores the admin settings as name/value pairs. What the
// names and values mean is up to services.SettingsStore.
type SettingsRepository struct{}

// NewSettingsRepository creates a new settings repository
func NewSettingsRepository() *SettingsRepository {
	return &SettingsRepository{}
}

// GetAll returns all stored settings by name.
func (r *SettingsRepository) GetAll() (map[string]string, error) {
	rows, err := database.DB.Query(`SELECT name, value FROM app_settings`)
	if err != nil {
		return nil, fmt.Errorf("failed to get settings: %w", err)
	}
	defer rows.Close()

	settings := map[string]string{}
	for rows.Next() {
		var name, value string
		if err := rows.Scan(&name, &value); err != nil {
			return nil, fmt.Errorf("failed to scan setting: %w", err)
		}
		settings[name] = value
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to read settings: %w", err)
	}
	return settings, nil
}

// Save stores the given settings, all or none. An empty value removes the
// setting; settings that are not given stay as they are.
func (r *SettingsRepository) Save(settings map[string]string) error {
	upsert := `INSERT INTO app_settings (name, value) VALUES (?, ?)
		ON CONFLICT (name) DO UPDATE SET value = excluded.value, updated_at = CURRENT_TIMESTAMP`
	if database.IsMySQL() {
		upsert = `INSERT INTO app_settings (name, value) VALUES (?, ?)
			ON DUPLICATE KEY UPDATE value = VALUES(value), updated_at = CURRENT_TIMESTAMP`
	}
	return database.WithTransaction(func(tx *database.Tx) error {
		for name, value := range settings {
			var err error
			if value == "" {
				_, err = tx.Exec(`DELETE FROM app_settings WHERE name = ?`, name)
			} else {
				_, err = tx.Exec(upsert, name, value)
			}
			if err != nil {
				return fmt.Errorf("failed to store setting %s: %w", name, err)
			}
		}
		return nil
	})
}
