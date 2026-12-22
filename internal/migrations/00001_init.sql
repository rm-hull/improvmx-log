-- +goose Up
CREATE TABLE logs (
    id              TEXT PRIMARY KEY,
    domain          TEXT NOT NULL,
    created_at      TEXT NOT NULL,
    hostname        TEXT,
    message_id      TEXT,
    subject         TEXT,
    transport       TEXT,
    forward_email   TEXT,
    forward_name    TEXT,
    recipient_email TEXT,
    recipient_name  TEXT,
    sender_email    TEXT,
    sender_name     TEXT
);
CREATE INDEX idx_logs_domain_created_at ON logs(domain, created_at);
CREATE INDEX idx_logs_created_at ON logs(created_at);

CREATE TABLE events (
    pk         INTEGER PRIMARY KEY AUTOINCREMENT,
    log_id     TEXT NOT NULL REFERENCES logs(id) ON DELETE CASCADE,
    id         TEXT NOT NULL,
    code       INTEGER,
    created_at TEXT NOT NULL,
    local      TEXT,
    message    TEXT,
    server     TEXT,
    status     TEXT,
    UNIQUE (log_id, id)
);

CREATE TABLE settings (
    domain       TEXT PRIMARY KEY,
    last_fetched TEXT NOT NULL
);

-- +goose Down
DROP TABLE settings;
DROP TABLE events;
DROP TABLE logs;