-- Games an admin currently highlights on the games page (PostgreSQL)

CREATE TABLE IF NOT EXISTS highlighted_games (
    app_id BIGINT NOT NULL PRIMARY KEY,
    created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
);
