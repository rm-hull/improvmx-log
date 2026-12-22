package migrations

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"log/slog"

	"github.com/cockroachdb/errors"
	"github.com/pressly/goose/v3"
)

//go:embed *.sql
var files embed.FS

type slogLogger struct{}

func (slogLogger) Printf(format string, args ...any) {
	slog.Default().Info(fmt.Sprintf(format, args...))
}

func (slogLogger) Fatalf(format string, args ...any) {
	slog.Default().Error(fmt.Sprintf(format, args...))
}

func Up(ctx context.Context, db *sql.DB) error {
	if err := goose.SetDialect("sqlite3"); err != nil {
		return errors.Wrap(err, "set migration dialect")
	}
	goose.SetBaseFS(files)
	goose.SetLogger(slogLogger{})
	if err := goose.UpContext(ctx, db, "."); err != nil {
		return errors.Wrap(err, "apply migrations")
	}
	return nil
}
