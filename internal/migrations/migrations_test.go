package migrations

import (
	"context"
	"database/sql"
	"testing"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

func TestSurrogateLogPrimaryKeyMigrationPreservesData(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { assert.NoError(t, db.Close()) })
	require.NoError(t, goose.SetDialect("sqlite3"))
	goose.SetBaseFS(files)
	require.NoError(t, db.PingContext(ctx))
	_, err = db.ExecContext(ctx, `PRAGMA foreign_keys = ON`)
	require.NoError(t, err)
	require.NoError(t, goose.UpToContext(ctx, db, ".", 1))

	_, err = db.ExecContext(ctx, `
		INSERT INTO logs (
			id, domain, created_at, hostname, message_id, subject, transport,
			forward_email, forward_name, recipient_email, recipient_name, sender_email, sender_name
		) VALUES
			('legacy-log-1', 'example.com', '2026-12-01T10:00:00Z', 'host-1', '<message-1>', 'subject-1', 'smtp', 'forward-1@example.org', 'Forward One', 'recipient-1@example.com', 'Recipient One', 'sender-1@example.net', 'Sender One'),
			('legacy-log-2', 'example.org', '2026-12-02T10:00:00Z', NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL);
		INSERT INTO events (pk, log_id, id, code, created_at, local, message, server, status) VALUES
			(41, 'legacy-log-1', 'shared-event', 250, '2026-12-01T10:01:00Z', 'local-1', 'message-1', 'server-1', 'QUEUED'),
			(42, 'legacy-log-2', 'shared-event', 550, '2026-12-02T10:01:00Z', 'local-2', 'message-2', 'server-2', 'FAILED');
		INSERT INTO settings (domain, last_fetched) VALUES ('example.com', '2026-12-03T10:00:00Z');`)
	require.NoError(t, err)

	require.NoError(t, goose.UpContext(ctx, db, "."))

	type logRow struct {
		id, domain, createdAt                                    string
		hostname, messageID, subject, transport                  sql.NullString
		forwardEmail, forwardName, recipientEmail, recipientName sql.NullString
		senderEmail, senderName                                  sql.NullString
	}
	rows, err := db.QueryContext(ctx, `
		SELECT id, domain, created_at, hostname, message_id, subject, transport,
		       forward_email, forward_name, recipient_email, recipient_name, sender_email, sender_name
		FROM logs ORDER BY id`)
	require.NoError(t, err)
	var logs []logRow
	for rows.Next() {
		var log logRow
		require.NoError(t, rows.Scan(
			&log.id, &log.domain, &log.createdAt, &log.hostname, &log.messageID, &log.subject, &log.transport,
			&log.forwardEmail, &log.forwardName, &log.recipientEmail, &log.recipientName, &log.senderEmail, &log.senderName,
		))
		logs = append(logs, log)
	}
	require.NoError(t, rows.Err())
	require.NoError(t, rows.Close())
	assert.Equal(t, []logRow{
		{
			id: "legacy-log-1", domain: "example.com", createdAt: "2026-12-01T10:00:00Z",
			hostname:       sql.NullString{String: "host-1", Valid: true},
			messageID:      sql.NullString{String: "<message-1>", Valid: true},
			subject:        sql.NullString{String: "subject-1", Valid: true},
			transport:      sql.NullString{String: "smtp", Valid: true},
			forwardEmail:   sql.NullString{String: "forward-1@example.org", Valid: true},
			forwardName:    sql.NullString{String: "Forward One", Valid: true},
			recipientEmail: sql.NullString{String: "recipient-1@example.com", Valid: true},
			recipientName:  sql.NullString{String: "Recipient One", Valid: true},
			senderEmail:    sql.NullString{String: "sender-1@example.net", Valid: true},
			senderName:     sql.NullString{String: "Sender One", Valid: true},
		},
		{
			id: "legacy-log-2", domain: "example.org", createdAt: "2026-12-02T10:00:00Z",
		},
	}, logs)

	var firstLogPK, secondLogPK int64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT pk FROM logs WHERE id = 'legacy-log-1'`).Scan(&firstLogPK))
	require.NoError(t, db.QueryRowContext(ctx, `SELECT pk FROM logs WHERE id = 'legacy-log-2'`).Scan(&secondLogPK))
	assert.Positive(t, firstLogPK)
	assert.Positive(t, secondLogPK)
	assert.NotEqual(t, firstLogPK, secondLogPK)

	type eventRow struct {
		pk, logPK                      int64
		logID, id                      string
		code                           int
		createdAt                      string
		local, message, server, status string
	}
	eventRows, err := db.QueryContext(ctx, `
		SELECT e.pk, e.log_id, l.id, e.id, e.code, e.created_at, e.local, e.message, e.server, e.status
		FROM events e JOIN logs l ON l.pk = e.log_id ORDER BY e.pk`)
	require.NoError(t, err)
	var events []eventRow
	for eventRows.Next() {
		var event eventRow
		require.NoError(t, eventRows.Scan(
			&event.pk, &event.logPK, &event.logID, &event.id, &event.code,
			&event.createdAt, &event.local, &event.message, &event.server, &event.status,
		))
		events = append(events, event)
	}
	require.NoError(t, eventRows.Err())
	require.NoError(t, eventRows.Close())
	assert.Equal(t, []eventRow{
		{pk: 41, logPK: firstLogPK, logID: "legacy-log-1", id: "shared-event", code: 250, createdAt: "2026-12-01T10:01:00Z", local: "local-1", message: "message-1", server: "server-1", status: "QUEUED"},
		{pk: 42, logPK: secondLogPK, logID: "legacy-log-2", id: "shared-event", code: 550, createdAt: "2026-12-02T10:01:00Z", local: "local-2", message: "message-2", server: "server-2", status: "FAILED"},
	}, events)

	var lastFetched string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT last_fetched FROM settings WHERE domain = 'example.com'`).Scan(&lastFetched))
	assert.Equal(t, "2026-12-03T10:00:00Z", lastFetched)

	var foreignTable, foreignFrom, foreignTo, onDelete string
	require.NoError(t, db.QueryRowContext(ctx, `PRAGMA foreign_key_list(events)`).Scan(
		new(int), new(int), &foreignTable, &foreignFrom, &foreignTo, new(string), &onDelete, new(string),
	))
	assert.Equal(t, "logs", foreignTable)
	assert.Equal(t, "log_id", foreignFrom)
	assert.Equal(t, "pk", foreignTo)
	assert.Equal(t, "CASCADE", onDelete)

	var indexCount int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type = 'index' AND name IN ('idx_logs_domain_created_at', 'idx_logs_created_at')`).Scan(&indexCount))
	assert.Equal(t, 2, indexCount)

	_, err = db.ExecContext(ctx, `INSERT INTO logs (id, domain, created_at) VALUES ('legacy-log-1', 'duplicate.example', '2026-12-04T10:00:00Z')`)
	assert.Error(t, err, "API log IDs remain unique")
	result, err := db.ExecContext(ctx, `INSERT INTO logs (id, domain, created_at) VALUES ('new-log', 'example.com', '2026-12-04T10:00:00Z')`)
	require.NoError(t, err)
	newLogPK, err := result.LastInsertId()
	require.NoError(t, err)
	assert.Positive(t, newLogPK)

	_, err = db.ExecContext(ctx, `DELETE FROM logs WHERE pk = ?`, firstLogPK)
	require.NoError(t, err)
	var remainingEvents int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM events WHERE log_id = ?`, firstLogPK).Scan(&remainingEvents))
	assert.Zero(t, remainingEvents, "deleting a log cascades to its events")
	var violations int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM pragma_foreign_key_check`).Scan(&violations))
	assert.Zero(t, violations)
}
