-- Settings an admin changes at runtime and that have to survive a restart (SQLite)

CREATE TABLE IF NOT EXISTS app_settings (
    name TEXT NOT NULL PRIMARY KEY,
    value TEXT NOT NULL,
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
);
