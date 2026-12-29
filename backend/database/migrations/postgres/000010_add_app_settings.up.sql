-- Settings an admin changes at runtime and that have to survive a restart (PostgreSQL)

CREATE TABLE IF NOT EXISTS app_settings (
    name TEXT NOT NULL PRIMARY KEY,
    value TEXT NOT NULL,
    updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
);
