package cmd

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/cockroachdb/errors"
	"github.com/prometheus/client_golang/prometheus"
	rootinternal "github.com/rm-hull/improvmx-log/internal"
	"github.com/rm-hull/improvmx-log/internal/config"
	"github.com/rm-hull/improvmx-log/internal/improvmx"
	"github.com/rm-hull/improvmx-log/internal/metrics"
	syncservice "github.com/rm-hull/improvmx-log/internal/sync"
	"github.com/rm-hull/improvmx-log/internal/web"
	"github.com/robfig/cron/v3"
	"github.com/spf13/cobra"
	"golang.org/x/time/rate"
)

func newRunCommand(version string) *cobra.Command {
	return &cobra.Command{
		Use:   "run",
		Short: "Run the scheduled sync service",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			cfg, err := config.Load(true)
			if err != nil {
				return errors.Wrap(err, "load config")
			}
			ctx, stop := signal.NotifyContext(command.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return runDaemon(ctx, cfg, slog.Default(), version)
		},
	}
}

func runDaemon(ctx context.Context, cfg config.Config, logger *slog.Logger, version string) (runErr error) {
	if logger == nil {
		logger = slog.Default()
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	repository, err := rootinternal.NewRepository(ctx, cfg.DBPath)
	if err != nil {
		return errors.Wrap(err, "open repository")
	}
	defer func() {
		if err := repository.Close(); err != nil {
			runErr = errors.CombineErrors(runErr, errors.Wrap(err, "close repository"))
		}
	}()

	registry := prometheus.NewRegistry()
	serviceMetrics, err := metrics.New(registry)
	if err != nil {
		return errors.Wrap(err, "create metrics")
	}
	for _, domain := range cfg.Domains {
		lastFetched, err := repository.LastFetched(ctx, domain)
		if err != nil {
			return errors.Wrapf(err, "initialize metrics for domain %s", domain)
		}
		serviceMetrics.InitializeDomain(domain, lastFetched)
	}

	limiter := rate.NewLimiter(rate.Limit(float64(cfg.RequestsPerMinute)/60), 1)
	client, err := improvmx.NewClient(cfg.APIKey, cfg.BaseURL, limiter, serviceMetrics.APIRequest)
	if err != nil {
		return errors.Wrap(err, "create ImprovMX client")
	}
	service := syncservice.NewWithObserver(client, repository, cfg.SyncOverlap, logger, time.Now, serviceMetrics)
	handler, err := web.NewServer(repository.DB(), registry, logger, version)
	if err != nil {
		return errors.Wrap(err, "create HTTP server")
	}

	cronLogger := cronSlogLogger{logger: logger}
	scheduler := cron.New(cron.WithLogger(cronLogger))
	job := newSyncJob(ctx, logger, func(ctx context.Context) error {
		return service.Sync(ctx, cfg.Domains, false)
	})
	if _, err := scheduler.AddJob(cfg.SyncSchedule, job); err != nil {
		return errors.Wrap(err, "schedule sync job")
	}
	listenConfig := net.ListenConfig{}
	listener, err := listenConfig.Listen(ctx, "tcp", cfg.ListenAddr)
	if err != nil {
		return errors.Wrap(err, "listen for HTTP requests")
	}
	httpServer := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	serverErrors := make(chan error, 1)
	go func() {
		if err := httpServer.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErrors <- errors.Wrap(err, "serve HTTP requests")
		}
	}()

	scheduler.Start()
	startupDone := make(chan struct{})
	go func() {
		defer close(startupDone)
		job.Run()
	}()

	select {
	case <-ctx.Done():
	case runErr = <-serverErrors:
		cancel()
	}
	stopContext := scheduler.Stop()
	<-startupDone
	<-stopContext.Done()

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		runErr = errors.CombineErrors(runErr, errors.Wrap(err, "shut down HTTP server"))
	}
	return runErr
}

func newSyncJob(ctx context.Context, logger *slog.Logger, syncFn func(context.Context) error) cron.Job {
	if logger == nil {
		logger = slog.Default()
	}
	cronLogger := cronSlogLogger{logger: logger}
	job := cron.FuncJob(func() {
		if err := syncFn(ctx); err != nil && ctx.Err() == nil {
			logger.ErrorContext(ctx, "scheduled sync failed", "error", err)
		}
	})
	return cron.NewChain(
		cron.Recover(cronLogger),
		cron.SkipIfStillRunning(cronLogger),
	).Then(job)
}

type cronSlogLogger struct {
	logger *slog.Logger
}

func (l cronSlogLogger) Info(message string, keysAndValues ...any) {
	l.logger.Info(message, keysAndValues...)
}

func (l cronSlogLogger) Error(err error, message string, keysAndValues ...any) {
	args := make([]any, 0, len(keysAndValues)+2)
	args = append(args, "error", err)
	args = append(args, keysAndValues...)
	l.logger.Error(message, args...)
}
