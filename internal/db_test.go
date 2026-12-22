package internal

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rm-hull/improvmx-log/internal/improvmx"
)

func openTestRepository(t *testing.T, path string) *Repository {
	t.Helper()
	repo, err := NewRepository(context.Background(), path)
	if err != nil {
		t.Fatalf("NewRepository() error = %v", err)
	}
	t.Cleanup(func() {
		if err := repo.Close(); err != nil {
			t.Errorf("Close() error = %v", err)
		}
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
	if err != nil {
		t.Fatalf("NewRepository() error = %v", err)
	}
	closed := false
	t.Cleanup(func() {
		if !closed {
			_ = repo.Close()
		}
	})
	for _, table := range []string{"logs", "events", "settings"} {
		var found string
		if err := repo.DB().QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&found); err != nil {
			t.Errorf("table %q was not created: %v", table, err)
		}
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("database file was not created: %v", err)
	}
	if err := repo.SetLastFetched(ctx, "example.com", time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("SetLastFetched() error = %v", err)
	}
	if err := repo.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	closed = true

	reopened, err := NewRepository(ctx, path)
	if err != nil {
		t.Fatalf("NewRepository() on reopen error = %v", err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	last, err := reopened.LastFetched(ctx, "example.com")
	if err != nil {
		t.Fatalf("LastFetched() after reopen error = %v", err)
	}
	if last == nil || !last.Equal(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)) {
		t.Errorf("LastFetched() after reopen = %v", last)
	}
}

func TestLastFetchedRoundTripsAndIsPerDomain(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t, filepath.Join(t.TempDir(), "state.db"))
	last, err := repo.LastFetched(ctx, "unknown.example")
	if err != nil || last != nil {
		t.Fatalf("LastFetched(unknown) = %v, %v; want nil, nil", last, err)
	}
	first := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	second := first.Add(time.Hour)
	if err := repo.SetLastFetched(ctx, "example.com", first); err != nil {
		t.Fatalf("SetLastFetched(first) error = %v", err)
	}
	otherDomain := first.Add(2 * time.Hour)
	if err := repo.SetLastFetched(ctx, "example.org", otherDomain); err != nil {
		t.Fatalf("SetLastFetched(other domain) error = %v", err)
	}
	if err := repo.SetLastFetched(ctx, "example.com", second); err != nil {
		t.Fatalf("SetLastFetched(update) error = %v", err)
	}
	last, err = repo.LastFetched(ctx, "example.com")
	if err != nil || last == nil || !last.Equal(second) {
		t.Errorf("LastFetched(example.com) = %v, %v; want %v", last, err, second)
	}
	last, err = repo.LastFetched(ctx, "example.org")
	if err != nil || last == nil || !last.Equal(otherDomain) {
		t.Errorf("LastFetched(example.org) = %v, %v; want %v", last, err, otherDomain)
	}
}

func TestInsertLogsMapsNestedFieldsAndStoresDomain(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t, filepath.Join(t.TempDir(), "logs.db"))
	log := testLog("log-1", "event-1")
	logs, events, err := repo.InsertLogs(ctx, "example.com", []improvmx.Log{log})
	if err != nil || logs != 1 || events != 1 {
		t.Fatalf("InsertLogs() = %d logs, %d events, %v", logs, events, err)
	}
	var domain, createdAt, hostname, messageID, subject, transport string
	var forwardEmail, forwardName, recipientEmail, senderEmail, senderName string
	err = repo.DB().QueryRowContext(ctx, `
		SELECT domain, created_at, hostname, message_id, subject, transport,
		       forward_email, forward_name, recipient_email, sender_email, sender_name
		FROM logs WHERE id = ?`, log.ID).Scan(
		&domain, &createdAt, &hostname, &messageID, &subject, &transport,
		&forwardEmail, &forwardName, &recipientEmail, &senderEmail, &senderName,
	)
	if err != nil {
		t.Fatalf("query inserted log: %v", err)
	}
	if domain != "example.com" || createdAt != "2026-12-01T12:00:00Z" || hostname != "mail.example.net" {
		t.Errorf("log identity fields = %q, %q, %q", domain, createdAt, hostname)
	}
	if messageID != "<message@example.net>" || subject != "Example subject" || transport != "mx" {
		t.Errorf("log message fields = %q, %q, %q", messageID, subject, transport)
	}
	if forwardEmail != "forward@example.org" || forwardName != "Forward" || recipientEmail != "recipient@example.com" {
		t.Errorf("forward/recipient fields = %q, %q, %q", forwardEmail, forwardName, recipientEmail)
	}
	if senderEmail != "sender@example.net" || senderName != "Sender" {
		t.Errorf("sender fields = %q, %q", senderEmail, senderName)
	}
	var eventCreatedAt, local, message, server, status string
	var code int
	if err := repo.DB().QueryRowContext(ctx, `
		SELECT code, created_at, local, message, server, status FROM events WHERE log_id = ? AND id = ?`,
		log.ID, "event-1").Scan(&code, &eventCreatedAt, &local, &message, &server, &status); err != nil {
		t.Fatalf("query inserted event: %v", err)
	}
	if code != 250 || eventCreatedAt != "2026-12-01T12:00:01Z" || local != "mx1.improvmx.com" || message != "Queued" || server != "mail.example.net" || status != "QUEUED" {
		t.Errorf("event fields = %d, %q, %q, %q, %q, %q", code, eventCreatedAt, local, message, server, status)
	}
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
	if _, _, err := repo.InsertLogs(ctx, "example.com", []improvmx.Log{log}); err != nil {
		t.Fatalf("InsertLogs() error = %v", err)
	}
	var hostname, forwardEmail, forwardName, senderName, recipientName sql.NullString
	var code sql.NullInt64
	err := repo.DB().QueryRowContext(ctx, `
		SELECT hostname, forward_email, forward_name, sender_name, recipient_name,
		       (SELECT code FROM events WHERE log_id = logs.id)
		FROM logs WHERE id = ?`, log.ID).
		Scan(&hostname, &forwardEmail, &forwardName, &senderName, &recipientName, &code)
	if err != nil {
		t.Fatalf("query nullable log fields: %v", err)
	}
	if hostname.Valid || code.Valid || forwardEmail.Valid || forwardName.Valid || senderName.Valid || recipientName.Valid {
		t.Errorf("nullable fields were not SQL NULL: %#v %#v %#v %#v %#v %#v", hostname, code, forwardEmail, forwardName, senderName, recipientName)
	}
}

func TestInsertLogsIsIdempotentAndCapturesLateEvents(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t, filepath.Join(t.TempDir(), "logs.db"))
	initial := testLog("log-1", "event-1")
	logs, events, err := repo.InsertLogs(ctx, "example.com", []improvmx.Log{initial})
	if err != nil || logs != 1 || events != 1 {
		t.Fatalf("first InsertLogs() = %d logs, %d events, %v", logs, events, err)
	}
	withLateEvent := testLog("log-1", "event-1", "event-2")
	logs, events, err = repo.InsertLogs(ctx, "example.com", []improvmx.Log{withLateEvent})
	if err != nil || logs != 0 || events != 1 {
		t.Fatalf("second InsertLogs() = %d logs, %d events, %v; want 0, 1, nil", logs, events, err)
	}
	logs, events, err = repo.InsertLogs(ctx, "example.com", []improvmx.Log{withLateEvent})
	if err != nil || logs != 0 || events != 0 {
		t.Fatalf("third InsertLogs() = %d logs, %d events, %v; want 0, 0, nil", logs, events, err)
	}
}

func TestInsertLogsAllowsSameEventIDForDifferentLogs(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t, filepath.Join(t.TempDir(), "logs.db"))
	logs, events, err := repo.InsertLogs(ctx, "example.com", []improvmx.Log{
		testLog("log-1", "shared-event"),
		testLog("log-2", "shared-event"),
	})
	if err != nil || logs != 2 || events != 2 {
		t.Fatalf("InsertLogs() = %d logs, %d events, %v; want 2, 2, nil", logs, events, err)
	}
}

func TestInsertLogsRollsBackFailingBatch(t *testing.T) {
	ctx := context.Background()
	repo := openTestRepository(t, filepath.Join(t.TempDir(), "logs.db"))
	_, err := repo.DB().ExecContext(ctx, `
		CREATE TRIGGER reject_bad_log BEFORE INSERT ON logs
		WHEN NEW.id = 'bad' BEGIN SELECT RAISE(ABORT, 'rejected'); END`)
	if err != nil {
		t.Fatalf("create test trigger: %v", err)
	}
	_, _, err = repo.InsertLogs(ctx, "example.com", []improvmx.Log{
		testLog("good", "good-event"),
		testLog("bad", "bad-event"),
	})
	if err == nil {
		t.Fatal("InsertLogs() error = nil, want batch failure")
	}
	for _, table := range []struct{ name, query string }{
		{name: "logs", query: "SELECT count(*) FROM logs"},
		{name: "events", query: "SELECT count(*) FROM events"},
	} {
		var count int
		if err := repo.DB().QueryRowContext(ctx, table.query).Scan(&count); err != nil {
			t.Fatalf("count %s: %v", table.name, err)
		}
		if count != 0 {
			t.Errorf("%s count = %d after failed batch, want 0", table.name, count)
		}
	}
}
