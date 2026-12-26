-- Games an admin currently highlights on the games page (MySQL)

CREATE TABLE IF NOT EXISTS highlighted_games (
    app_id BIGINT UNSIGNED NOT NULL PRIMARY KEY,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
