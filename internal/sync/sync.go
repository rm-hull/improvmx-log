package sync

import (
	"context"
	"log/slog"
	"time"

	"github.com/cockroachdb/errors"
	"github.com/rm-hull/improvmx-log/internal/improvmx"
)

type LogFetcher interface {
	FetchPages(context.Context, string, *time.Time, func([]improvmx.Log) error) error
}

type Store interface {
	LastFetched(context.Context, string) (*time.Time, error)
	InsertLogs(context.Context, string, []improvmx.Log) (logs, events int64, err error)
	SetLastFetched(context.Context, string, time.Time) error
}

const syncTimeout = 10 * time.Minute

type Service struct {
	fetcher LogFetcher
	store   Store
	overlap time.Duration
	logger  *slog.Logger
	now     func() time.Time
}

func New(fetcher LogFetcher, store Store, overlap time.Duration, logger *slog.Logger, now func() time.Time) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	if now == nil {
		now = time.Now
	}
	return &Service{
		fetcher: fetcher,
		store:   store,
		overlap: overlap,
		logger:  logger,
		now:     now,
	}
}

func (s *Service) Sync(ctx context.Context, domains []string, full bool) error {
	ctx, cancel := context.WithTimeout(ctx, syncTimeout)
	defer cancel()

	var syncErr error
	for _, domain := range domains {
		started := s.now().UTC()
		durationStarted := time.Now()
		var pages, fetched, logsInserted, eventsInserted int64
		var after *time.Time
		var domainErr error
		if !full {
			lastFetched, err := s.store.LastFetched(ctx, domain)
			if err != nil {
				domainErr = errors.Wrapf(err, "read last fetched for domain %s", domain)
			} else if lastFetched != nil {
				windowStart := lastFetched.Add(-s.overlap)
				after = &windowStart
			}
		}
		if domainErr == nil {
			err := s.fetcher.FetchPages(ctx, domain, after, func(page []improvmx.Log) error {
				pages++
				fetched += int64(len(page))
				logs, events, err := s.store.InsertLogs(ctx, domain, page)
				if err != nil {
					return errors.Wrap(err, "store fetched logs")
				}
				logsInserted += logs
				eventsInserted += events
				return nil
			})
			if err != nil {
				domainErr = errors.Wrapf(err, "sync domain %s", domain)
			}
		}
		if domainErr == nil {
			if err := s.store.SetLastFetched(ctx, domain, started); err != nil {
				domainErr = errors.Wrapf(err, "update last fetched for domain %s", domain)
			}
		}
		level := slog.LevelInfo
		if domainErr != nil {
			level = slog.LevelError
			syncErr = errors.CombineErrors(syncErr, domainErr)
		}
		s.logger.Log(ctx, level, "sync done",
			"domain", domain,
			"pages", pages,
			"fetched", fetched,
			"logs_inserted", logsInserted,
			"events_inserted", eventsInserted,
			"after", formatAfter(after),
			"duration_ms", time.Since(durationStarted).Milliseconds(),
		)
	}
	return syncErr
}

func formatAfter(after *time.Time) any {
	if after == nil {
		return nil
	}
	return after.UTC().Format(time.RFC3339)
}
