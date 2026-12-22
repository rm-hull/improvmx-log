package internal

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/cockroachdb/errors"
	"github.com/rm-hull/improvmx-log/internal/improvmx"
	"github.com/rm-hull/improvmx-log/internal/migrations"
	// Register the pure-Go SQLite database/sql driver.
	_ "modernc.org/sqlite"
)

type Repository struct {
	db *sql.DB
}

func NewRepository(ctx context.Context, path string) (*Repository, error) {
	absolutePath, err := filepath.Abs(path)
	if err != nil {
		return nil, errors.Wrap(err, "resolve database path")
	}
	if err := os.MkdirAll(filepath.Dir(absolutePath), 0o755); err != nil {
		return nil, errors.Wrap(err, "create database directory")
	}
	dsn := (&url.URL{
		Scheme: "file",
		Path:   absolutePath,
		RawQuery: "_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&" +
			"_pragma=synchronous(NORMAL)&_pragma=foreign_keys(1)&_txlock=immediate",
	}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, errors.Wrap(err, "open sqlite database")
	}
	db.SetMaxOpenConns(1)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, errors.Wrap(err, "ping sqlite database")
	}
	if err := migrations.Up(ctx, db); err != nil {
		_ = db.Close()
		return nil, errors.Wrap(err, "migrate sqlite database")
	}
	return &Repository{db: db}, nil
}

func (r *Repository) InsertLogs(ctx context.Context, domain string, batch []improvmx.Log) (logs, events int64, err error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, errors.Wrap(err, "begin log insert transaction")
	}
	defer func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) && err == nil {
			err = errors.Wrap(rollbackErr, "roll back log insert transaction")
		}
	}()

	logStatement, err := tx.PrepareContext(ctx, `
		INSERT INTO logs (
			id, domain, created_at, hostname, message_id, subject, transport,
			forward_email, forward_name, recipient_email, recipient_name, sender_email, sender_name
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT DO NOTHING`)
	if err != nil {
		return 0, 0, errors.Wrap(err, "prepare log insert")
	}
	defer logStatement.Close()
	eventStatement, err := tx.PrepareContext(ctx, `
		INSERT INTO events (log_id, id, code, created_at, local, message, server, status)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT DO NOTHING`)
	if err != nil {
		return 0, 0, errors.Wrap(err, "prepare event insert")
	}
	defer eventStatement.Close()

	for _, log := range batch {
		result, err := logStatement.ExecContext(ctx,
			log.ID,
			domain,
			formatTimestamp(log.CreatedAt),
			nullableString(log.Hostname),
			nullableString(log.MessageID),
			nullableString(log.Subject),
			nullableString(log.Transport),
			addressEmail(log.Forward),
			addressName(log.Forward),
			addressEmail(log.Recipient),
			addressName(log.Recipient),
			addressEmail(log.Sender),
			addressName(log.Sender),
		)
		if err != nil {
			return 0, 0, errors.Wrap(err, "insert log")
		}
		logs, err = addRowsAffected(logs, result)
		if err != nil {
			return 0, 0, errors.Wrap(err, "count inserted logs")
		}

		for _, event := range log.Events {
			result, err := eventStatement.ExecContext(ctx,
				log.ID,
				event.ID,
				nullableInt(event.Code),
				formatTimestamp(event.CreatedAt),
				nullableString(event.Local),
				nullableString(event.Message),
				nullableString(event.Server),
				nullableString(event.Status),
			)
			if err != nil {
				return 0, 0, errors.Wrap(err, "insert event")
			}
			events, err = addRowsAffected(events, result)
			if err != nil {
				return 0, 0, errors.Wrap(err, "count inserted events")
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, errors.Wrap(err, "commit log insert transaction")
	}
	return logs, events, nil
}

func (r *Repository) LastFetched(ctx context.Context, domain string) (*time.Time, error) {
	var stored string
	if err := r.db.QueryRowContext(ctx, `SELECT last_fetched FROM settings WHERE domain = ?`, domain).Scan(&stored); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, errors.Wrap(err, "query last fetched timestamp")
	}
	timestamp, err := time.Parse(time.RFC3339, stored)
	if err != nil {
		return nil, errors.Wrap(err, "parse last fetched timestamp")
	}
	return &timestamp, nil
}

func (r *Repository) SetLastFetched(ctx context.Context, domain string, t time.Time) error {
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO settings (domain, last_fetched) VALUES (?, ?)
		ON CONFLICT (domain) DO UPDATE SET last_fetched = excluded.last_fetched`,
		domain, formatTimestamp(t))
	if err != nil {
		return errors.Wrap(err, "set last fetched timestamp")
	}
	return nil
}

func (r *Repository) DB() *sql.DB {
	return r.db
}

func (r *Repository) Close() error {
	return r.db.Close()
}

func formatTimestamp(timestamp time.Time) string {
	return timestamp.UTC().Format("2006-01-02T15:04:05Z")
}

func nullableString(value *string) any {
	if value == nil {
		return nil
	}
	return *value
}

func nullableInt(value *int) any {
	if value == nil {
		return nil
	}
	return *value
}

func addressEmail(address *improvmx.Address) any {
	if address == nil {
		return nil
	}
	return address.Email
}

func addressName(address *improvmx.Address) any {
	if address == nil {
		return nil
	}
	return nullableString(address.Name)
}

func addRowsAffected(total int64, result sql.Result) (int64, error) {
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, errors.Wrap(err, "get affected row count")
	}
	return total + affected, nil
}
