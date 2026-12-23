package cmd

import (
	"context"
	"log/slog"
	"time"

	"github.com/cockroachdb/errors"
	rootinternal "github.com/rm-hull/improvmx-log/internal"
	"github.com/rm-hull/improvmx-log/internal/config"
	"github.com/rm-hull/improvmx-log/internal/improvmx"
	syncservice "github.com/rm-hull/improvmx-log/internal/sync"
	"github.com/spf13/cobra"
	"golang.org/x/time/rate"
)

func newSyncCommand() *cobra.Command {
	var full bool
	command := &cobra.Command{
		Use:   "sync",
		Short: "Fetch and store ImprovMX logs once",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			return runSync(command.Context(), full)
		},
	}
	command.Flags().BoolVar(&full, "full", false, "Ignore last fetched timestamps and fetch all available logs")
	return command
}

func runSync(ctx context.Context, full bool) (runErr error) {
	cfg, err := config.Load(true)
	if err != nil {
		return errors.Wrap(err, "load config")
	}

	limiter := rate.NewLimiter(rate.Limit(float64(cfg.RequestsPerMinute)/60), 1)
	client, err := improvmx.NewClient(cfg.APIKey, cfg.BaseURL, limiter, nil)
	if err != nil {
		return errors.Wrap(err, "create ImprovMX client")
	}
	repository, err := rootinternal.NewRepository(ctx, cfg.DBPath)
	if err != nil {
		return errors.Wrap(err, "open repository")
	}
	defer func() {
		if err := repository.Close(); err != nil {
			runErr = errors.CombineErrors(runErr, errors.Wrap(err, "close repository"))
		}
	}()

	service := syncservice.New(client, repository, cfg.SyncOverlap, slog.Default(), time.Now)
	if err := service.Sync(ctx, cfg.Domains, full); err != nil {
		return errors.Wrap(err, "sync logs")
	}
	return nil
}
