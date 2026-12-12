CREATE TABLE IF NOT EXISTS piko_registry_migrations (
    version          INTEGER NOT NULL PRIMARY KEY,
    name             TEXT    NOT NULL,
    checksum         TEXT    NOT NULL,
    applied_at       TEXT    NOT NULL DEFAULT (datetime('now')),
    duration_ms      INTEGER NOT NULL,
    down_checksum    TEXT,
    last_statement   INTEGER,
    dirty            INTEGER NOT NULL DEFAULT 0,
    splitter_version INTEGER,
    statements_hash  VARCHAR(64),
    rolling_back     BOOLEAN
);
