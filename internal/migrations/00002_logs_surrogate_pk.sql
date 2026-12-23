-- +goose Up
CREATE TABLE logs_new (
    pk              INTEGER PRIMARY KEY AUTOINCREMENT,
    id              TEXT NOT NULL UNIQUE,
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
INSERT INTO logs_new (
    id, domain, created_at, hostname, message_id, subject, transport,
    forward_email, forward_name, recipient_email, recipient_name, sender_email, sender_name
)
SELECT
    id, domain, created_at, hostname, message_id, subject, transport,
    forward_email, forward_name, recipient_email, recipient_name, sender_email, sender_name
FROM logs;

CREATE TABLE events_new (
    pk         INTEGER PRIMARY KEY AUTOINCREMENT,
    log_id     INTEGER NOT NULL REFERENCES logs_new(pk) ON DELETE CASCADE,
    id         TEXT NOT NULL,
    code       INTEGER,
    created_at TEXT NOT NULL,
    local      TEXT,
    message    TEXT,
    server     TEXT,
    status     TEXT,
    UNIQUE (log_id, id)
);
INSERT INTO events_new (pk, log_id, id, code, created_at, local, message, server, status)
SELECT e.pk, l.pk, e.id, e.code, e.created_at, e.local, e.message, e.server, e.status
FROM events AS e
JOIN logs_new AS l ON l.id = e.log_id;

DROP TABLE events;
DROP TABLE logs;
ALTER TABLE logs_new RENAME TO logs;
ALTER TABLE events_new RENAME TO events;
CREATE INDEX idx_logs_domain_created_at ON logs(domain, created_at);
CREATE INDEX idx_logs_created_at ON logs(created_at);

-- +goose Down
CREATE TABLE logs_old (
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
INSERT INTO logs_old (
    id, domain, created_at, hostname, message_id, subject, transport,
    forward_email, forward_name, recipient_email, recipient_name, sender_email, sender_name
)
SELECT
    id, domain, created_at, hostname, message_id, subject, transport,
    forward_email, forward_name, recipient_email, recipient_name, sender_email, sender_name
FROM logs;

CREATE TABLE events_old (
    pk         INTEGER PRIMARY KEY AUTOINCREMENT,
    log_id     TEXT NOT NULL REFERENCES logs_old(id) ON DELETE CASCADE,
    id         TEXT NOT NULL,
    code       INTEGER,
    created_at TEXT NOT NULL,
    local      TEXT,
    message    TEXT,
    server     TEXT,
    status     TEXT,
    UNIQUE (log_id, id)
);
INSERT INTO events_old (pk, log_id, id, code, created_at, local, message, server, status)
SELECT e.pk, l.id, e.id, e.code, e.created_at, e.local, e.message, e.server, e.status
FROM events AS e
JOIN logs AS l ON l.pk = e.log_id;

DROP TABLE events;
DROP TABLE logs;
ALTER TABLE logs_old RENAME TO logs;
ALTER TABLE events_old RENAME TO events;
CREATE INDEX idx_logs_domain_created_at ON logs(domain, created_at);
CREATE INDEX idx_logs_created_at ON logs(created_at);