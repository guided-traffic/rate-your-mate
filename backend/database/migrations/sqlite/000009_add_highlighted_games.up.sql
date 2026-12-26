-- Games an admin currently highlights on the games page (SQLite)

CREATE TABLE IF NOT EXISTS highlighted_games (
    app_id INTEGER NOT NULL PRIMARY KEY,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);
