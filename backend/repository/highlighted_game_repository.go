package repository

import (
	"fmt"

	"github.com/guided-traffic/rate-your-mate/backend/database"
)

// HighlightedGameRepository stores which games are currently highlighted on
// the games page. It is a table and not runtime state because every change of
// the deployment, such as a new pinned game, restarts the backend.
type HighlightedGameRepository struct{}

// NewHighlightedGameRepository creates a new highlighted game repository
func NewHighlightedGameRepository() *HighlightedGameRepository {
	return &HighlightedGameRepository{}
}

// GetAll returns the app IDs of all highlighted games in ascending order. The
// result is never nil.
func (r *HighlightedGameRepository) GetAll() ([]int, error) {
	rows, err := database.DB.Query(`SELECT app_id FROM highlighted_games ORDER BY app_id`)
	if err != nil {
		return nil, fmt.Errorf("failed to get highlighted games: %w", err)
	}
	defer rows.Close()

	appIDs := []int{}
	for rows.Next() {
		var appID int
		if err := rows.Scan(&appID); err != nil {
			return nil, fmt.Errorf("failed to scan highlighted game: %w", err)
		}
		appIDs = append(appIDs, appID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to read highlighted games: %w", err)
	}
	return appIDs, nil
}

// Set highlights a game or removes its highlight. Setting the current state
// again is not an error.
func (r *HighlightedGameRepository) Set(appID int, highlighted bool) error {
	query := `DELETE FROM highlighted_games WHERE app_id = ?`
	if highlighted {
		query = `INSERT INTO highlighted_games (app_id) VALUES (?) ON CONFLICT (app_id) DO NOTHING`
		if database.IsMySQL() {
			query = `INSERT INTO highlighted_games (app_id) VALUES (?) ON DUPLICATE KEY UPDATE app_id = app_id`
		}
	}
	if _, err := database.DB.Exec(query, appID); err != nil {
		return fmt.Errorf("failed to set highlight of game %d: %w", appID, err)
	}
	return nil
}
