package internal

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rm-hull/improvmx-log/internal/improvmx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func openTestRepository(t *testing.T, path string) *Repository {
	t.Helper()
	repo, err := NewRepository(context.Background(), path)
	require.NoError(t, err)
	t.Cleanup(func() {
		assert.NoError(t, repo.Close())
	})
	return repo
}

func testLog(id string, eventIDs ...string) improvmx.Log {
	createdAt := time.Date(2026, time.December, 1, 12, 0, 0, 0, time.UTC)
	log := improvmx.Log{
		ID:        id,
		CreatedAt: createdAt,
		Hostname:  new("mail.example.net"),
		MessageID: new("<message@example.net>"),
		Subject:   new("Example subject"),
		Transport: new("mx"),
		Sender:    &improvmx.Address{Email: "sender@example.net", Name: new("Sender")},
		Recipient: &improvmx.Address{Email: "recipient@example.com"},
		Forward:   &improvmx.Address{Email: "forward@example.org", Name: new("Forward")},
	}
	for i, eventID := range eventIDs {
		log.Events = append(log.Events, improvmx.Event{
			ID:        eventID,
			Code:      new(250),
			CreatedAt: createdAt.Add(time.Duration(i+1) * time.Second),
			Local:     new("mx1.improvmx.com"),
			Message:   new("Queued"),
			Server:    new("mail.example.net"),
			Status:    new("QUEUED"),
		})
	}
	return log
}

func TestNewRepositoryCreatesDatabaseAndMigrationsPersist(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "nested", "improvmx-log.db")
	repo, err := NewRepository(ctx, path)
	require.NoError(t, err)
	closed := false
	t.Cleanup(func() {
		if !closed {
			_ = repo.Close()
		}
	})
	for _, table := range []string{"logs", "events", "settings"} {
		var found string
		err := repo.DB().QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&found)
		require.NoError(t, err)
		assert.Equal(t, table, found)
	}
	var journalMode string
	require.NoError(t, repo.DB().QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&journalMode))
	assert.Equal(t, "wal", journalMode)
	var busyTimeout, synchronous, foreignKeys int
	require.NoError(t, repo.DB().QueryRowContext(ctx, `PRAGMA busy_timeout`).Scan(&busyTimeout))
	require.NoError(t, repo.DB().QueryRowContext(ctx, `PRAGMA synchronous`).Scan(&synchronous))
	require.NoError(t, repo.DB().QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&foreignKeys))
	assert.Equal(t, 5000, busyTimeout)
	assert.Equal(t, 1, synchronous)
	assert.Equal(t, 1, foreignKeys)
	_, err = os.Stat(path)
	require.NoError(t, err)
	require.NoError(t, repo.SetLastFetched(ctx, "example.com", time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)))
	require.NoError(t, repo.Close())
	closed = true

	reopened, err := NewRepository(ctx, path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = reopened.Close() })
	last, err := reopened.LastFetched(ctx, "example.com")
	require.NoError(t, err)
	require.NotNil(t, last)
	assert.Equal(t, time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC), *last)
}

func TestLastFetchedRoundTripsAndIsPerDomain(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t, filepath.Join(t.TempDir(), "state.db"))
	last, err := repo.LastFetched(ctx, "unknown.example")
	require.NoError(t, err)
	assert.Nil(t, last)
	first := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	second := first.Add(time.Hour)
	require.NoError(t, repo.SetLastFetched(ctx, "example.com", first))
	otherDomain := first.Add(2 * time.Hour)
	require.NoError(t, repo.SetLastFetched(ctx, "example.org", otherDomain))
	require.NoError(t, repo.SetLastFetched(ctx, "example.com", second))
	last, err = repo.LastFetched(ctx, "example.com")
	require.NoError(t, err)
	require.NotNil(t, last)
	assert.Equal(t, second, *last)
	last, err = repo.LastFetched(ctx, "example.org")
	require.NoError(t, err)
	require.NotNil(t, last)
	assert.Equal(t, otherDomain, *last)
}

func TestInsertLogsMapsNestedFieldsAndStoresDomain(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t, filepath.Join(t.TempDir(), "logs.db"))
	log := testLog("log-1", "event-1")
	logs, events, err := repo.InsertLogs(ctx, "example.com", []improvmx.Log{log})
	require.NoError(t, err)
	assert.Equal(t, int64(1), logs)
	assert.Equal(t, int64(1), events)
	var logPK int64
	var domain, createdAt, hostname, messageID, subject, transport string
	var forwardEmail, forwardName, recipientEmail, senderEmail, senderName string
	err = repo.DB().QueryRowContext(ctx, `
		SELECT pk, domain, created_at, hostname, message_id, subject, transport,
		       forward_email, forward_name, recipient_email, sender_email, sender_name
		FROM logs WHERE id = ?`, log.ID).Scan(
		&logPK, &domain, &createdAt, &hostname, &messageID, &subject, &transport,
		&forwardEmail, &forwardName, &recipientEmail, &senderEmail, &senderName,
	)
	require.NoError(t, err)
	assert.Positive(t, logPK)
	assert.Equal(t, "example.com", domain)
	assert.Equal(t, "2026-12-01T12:00:00Z", createdAt)
	assert.Equal(t, "mail.example.net", hostname)
	assert.Equal(t, "<message@example.net>", messageID)
	assert.Equal(t, "Example subject", subject)
	assert.Equal(t, "mx", transport)
	assert.Equal(t, "forward@example.org", forwardEmail)
	assert.Equal(t, "Forward", forwardName)
	assert.Equal(t, "recipient@example.com", recipientEmail)
	assert.Equal(t, "sender@example.net", senderEmail)
	assert.Equal(t, "Sender", senderName)
	var eventCreatedAt, local, message, server, status string
	var code int
	err = repo.DB().QueryRowContext(ctx, `
		SELECT e.code, e.created_at, e.local, e.message, e.server, e.status
		FROM events e JOIN logs l ON l.pk = e.log_id
		WHERE l.id = ? AND e.id = ?`, log.ID, "event-1").Scan(
		&code, &eventCreatedAt, &local, &message, &server, &status,
	)
	require.NoError(t, err)
	assert.Equal(t, 250, code)
	assert.Equal(t, "2026-12-01T12:00:01Z", eventCreatedAt)
	assert.Equal(t, "mx1.improvmx.com", local)
	assert.Equal(t, "Queued", message)
	assert.Equal(t, "mail.example.net", server)
	assert.Equal(t, "QUEUED", status)
}

func TestInsertLogsStoresNullOptionalNestedFields(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t, filepath.Join(t.TempDir(), "logs.db"))
	log := testLog("log-null", "event-null")
	log.Hostname = nil
	log.Forward = nil
	log.Sender.Name = nil
	log.Recipient.Name = nil
	log.Events[0].Code = nil
	_, _, err := repo.InsertLogs(ctx, "example.com", []improvmx.Log{log})
	require.NoError(t, err)
	var hostname, forwardEmail, forwardName, senderName, recipientName sql.NullString
	var code sql.NullInt64
	err = repo.DB().QueryRowContext(ctx, `
		SELECT hostname, forward_email, forward_name, sender_name, recipient_name,
		       (SELECT code FROM events WHERE log_id = logs.pk)
		FROM logs WHERE id = ?`, log.ID).
		Scan(&hostname, &forwardEmail, &forwardName, &senderName, &recipientName, &code)
	require.NoError(t, err)
	assert.False(t, hostname.Valid)
	assert.False(t, code.Valid)
	assert.False(t, forwardEmail.Valid)
	assert.False(t, forwardName.Valid)
	assert.False(t, senderName.Valid)
	assert.False(t, recipientName.Valid)
}

func TestInsertLogsIsIdempotentAndCapturesLateEvents(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t, filepath.Join(t.TempDir(), "logs.db"))
	initial := testLog("log-1", "event-1")
	logs, events, err := repo.InsertLogs(ctx, "example.com", []improvmx.Log{initial})
	require.NoError(t, err)
	assert.Equal(t, int64(1), logs)
	assert.Equal(t, int64(1), events)
	var logPK int64
	require.NoError(t, repo.DB().QueryRowContext(ctx, `SELECT pk FROM logs WHERE id = ?`, initial.ID).Scan(&logPK))
	assert.Positive(t, logPK)

	withLateEvent := testLog("log-1", "event-1", "event-2")
	logs, events, err = repo.InsertLogs(ctx, "example.com", []improvmx.Log{withLateEvent})
	require.NoError(t, err)
	assert.Zero(t, logs)
	assert.Equal(t, int64(1), events)
	var currentLogPK int64
	require.NoError(t, repo.DB().QueryRowContext(ctx, `SELECT pk FROM logs WHERE id = ?`, initial.ID).Scan(&currentLogPK))
	assert.Equal(t, logPK, currentLogPK)
	var storedEvents int
	require.NoError(t, repo.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM events WHERE log_id = ?`, logPK).Scan(&storedEvents))
	assert.Equal(t, 2, storedEvents)

	logs, events, err = repo.InsertLogs(ctx, "example.com", []improvmx.Log{withLateEvent})
	require.NoError(t, err)
	assert.Zero(t, logs)
	assert.Zero(t, events)
}

func TestInsertLogsAllowsSameEventIDForDifferentLogs(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t, filepath.Join(t.TempDir(), "logs.db"))
	logs, events, err := repo.InsertLogs(ctx, "example.com", []improvmx.Log{
		testLog("log-1", "shared-event"),
		testLog("log-2", "shared-event"),
	})
	require.NoError(t, err)
	assert.Equal(t, int64(2), logs)
	assert.Equal(t, int64(2), events)
}

func TestInsertLogsRollsBackFailingBatch(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t, filepath.Join(t.TempDir(), "logs.db"))
	_, err := repo.DB().ExecContext(ctx, `
		CREATE TRIGGER reject_bad_log BEFORE INSERT ON logs
		WHEN NEW.id = 'bad' BEGIN SELECT RAISE(ABORT, 'rejected'); END`)
	require.NoError(t, err)
	_, _, err = repo.InsertLogs(ctx, "example.com", []improvmx.Log{
		testLog("good", "good-event"),
		testLog("bad", "bad-event"),
	})
	require.Error(t, err)
	for _, table := range []struct{ name, query string }{
		{name: "logs", query: "SELECT count(*) FROM logs"},
		{name: "events", query: "SELECT count(*) FROM events"},
	} {
		var count int
		err := repo.DB().QueryRowContext(ctx, table.query).Scan(&count)
		require.NoError(t, err)
		assert.Zero(t, count, "%s rows should roll back", table.name)
	}
}
