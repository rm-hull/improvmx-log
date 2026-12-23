package sync_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	dto "github.com/prometheus/client_model/go"
	rootinternal "github.com/rm-hull/improvmx-log/internal"
	"github.com/rm-hull/improvmx-log/internal/improvmx"
	"github.com/rm-hull/improvmx-log/internal/metrics"
	syncservice "github.com/rm-hull/improvmx-log/internal/sync"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fetcherFunc func(context.Context, string, *time.Time, func([]improvmx.Log) error) error

func (f fetcherFunc) FetchPages(ctx context.Context, domain string, after *time.Time, yield func([]improvmx.Log) error) error {
	return f(ctx, domain, after, yield)
}

func TestSyncFirstRunPersistsLogsAndStructuredSummary(t *testing.T) {
	ctx := context.Background()
	repo, err := rootinternal.NewRepository(ctx, t.TempDir()+"/sync.db")
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, repo.Close()) })

	started := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	createdAt := started.Add(-time.Hour)
	log := improvmx.Log{
		ID:        "log-1",
		CreatedAt: createdAt,
		Events: []improvmx.Event{{
			ID:        "event-1",
			CreatedAt: createdAt.Add(time.Second),
		}},
	}
	var gotAfter *time.Time
	fetcher := fetcherFunc(func(_ context.Context, _ string, after *time.Time, yield func([]improvmx.Log) error) error {
		gotAfter = after
		return yield([]improvmx.Log{log})
	})
	var output bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&output, nil))
	service := syncservice.New(fetcher, repo, 24*time.Hour, logger, func() time.Time { return started })

	require.NoError(t, service.Sync(ctx, []string{"example.com"}, false))
	assert.Nil(t, gotAfter)

	lastFetched, err := repo.LastFetched(ctx, "example.com")
	require.NoError(t, err)
	require.NotNil(t, lastFetched)
	assert.Equal(t, started, *lastFetched)

	var domain string
	var logCount, eventCount int
	require.NoError(t, repo.DB().QueryRowContext(ctx, `SELECT domain FROM logs WHERE id = ?`, log.ID).Scan(&domain))
	require.NoError(t, repo.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM logs WHERE id = ?`, log.ID).Scan(&logCount))
	require.NoError(t, repo.DB().QueryRowContext(ctx, `
		SELECT COUNT(*) FROM events e JOIN logs l ON l.pk = e.log_id WHERE l.id = ?`, log.ID).Scan(&eventCount))
	assert.Equal(t, "example.com", domain)
	assert.Equal(t, 1, logCount)
	assert.Equal(t, 1, eventCount)

	var summary map[string]any
	require.NoError(t, json.Unmarshal(bytes.TrimSpace(output.Bytes()), &summary))
	assert.Equal(t, "sync done", summary["msg"])
	assert.Equal(t, "example.com", summary["domain"])
	assert.Equal(t, float64(1), summary["pages"])
	assert.Equal(t, float64(1), summary["fetched"])
	assert.Equal(t, float64(1), summary["logs_inserted"])
	assert.Equal(t, float64(1), summary["events_inserted"])
	assert.Nil(t, summary["after"])
	assert.Contains(t, summary, "duration_ms")
}

func TestSyncUpdatesPrometheusMetrics(t *testing.T) {
	ctx := t.Context()
	repo, err := rootinternal.NewRepository(ctx, t.TempDir()+"/sync.db")
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, repo.Close()) })

	started := time.Date(2026, 12, 23, 1, 0, 0, 0, time.UTC)
	log := improvmx.Log{
		ID:        "metric-log",
		CreatedAt: started.Add(-time.Hour),
		Events: []improvmx.Event{{
			ID:        "metric-event",
			CreatedAt: started.Add(-time.Hour + time.Second),
		}},
	}
	fetcher := fetcherFunc(func(_ context.Context, _ string, _ *time.Time, yield func([]improvmx.Log) error) error {
		return yield([]improvmx.Log{log})
	})
	registry := prometheus.NewRegistry()
	serviceMetrics, err := metrics.New(registry)
	require.NoError(t, err)
	serviceMetrics.InitializeDomain("example.com", nil)
	service := syncservice.NewWithObserver(fetcher, repo, time.Hour, slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)), func() time.Time { return started }, serviceMetrics)

	require.NoError(t, service.Sync(ctx, []string{"example.com"}, false))
	response := httptest.NewRecorder()
	promhttp.HandlerFor(registry, promhttp.HandlerOpts{}).ServeHTTP(response, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/metrics", nil))
	body := response.Body.String()
	assert.Contains(t, body, `improvmx_sync_runs_total{result="success"} 1`)
	assert.Contains(t, body, `improvmx_sync_last_success_timestamp_seconds{domain="example.com"}`)
	assert.Contains(t, body, `improvmx_logs_inserted_total{domain="example.com"} 1`)
	assert.Contains(t, body, `improvmx_events_inserted_total{domain="example.com"} 1`)
	families, err := registry.Gather()
	require.NoError(t, err)
	assert.Equal(t, float64(started.Unix()), gaugeValue(t, families, "improvmx_sync_last_success_timestamp_seconds", "example.com"))
}

func gaugeValue(t *testing.T, families []*dto.MetricFamily, name, domain string) float64 {
	t.Helper()
	for _, family := range families {
		if family.GetName() != name {
			continue
		}
		for _, metric := range family.GetMetric() {
			for _, label := range metric.GetLabel() {
				if label.GetName() == "domain" && label.GetValue() == domain {
					return metric.GetGauge().GetValue()
				}
			}
		}
	}
	require.Fail(t, "metric label not found", "%s domain=%s", name, domain)
	return 0
}

func TestSyncUsesDomainLastFetchedMinusOverlap(t *testing.T) {
	ctx := context.Background()
	repo, err := rootinternal.NewRepository(ctx, t.TempDir()+"/sync.db")
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, repo.Close()) })

	lastFetched := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	started := lastFetched.Add(24 * time.Hour)
	const overlap = 90 * time.Minute
	require.NoError(t, repo.SetLastFetched(ctx, "example.com", lastFetched))
	var gotAfter *time.Time
	fetcher := fetcherFunc(func(_ context.Context, _ string, after *time.Time, _ func([]improvmx.Log) error) error {
		gotAfter = after
		return nil
	})
	service := syncservice.New(fetcher, repo, overlap, slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)), func() time.Time { return started })

	require.NoError(t, service.Sync(ctx, []string{"example.com"}, false))
	require.NotNil(t, gotAfter)
	assert.Equal(t, lastFetched.Add(-overlap), *gotAfter)
}

func TestSyncFullIgnoresLastFetched(t *testing.T) {
	ctx := context.Background()
	repo, err := rootinternal.NewRepository(ctx, t.TempDir()+"/sync.db")
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, repo.Close()) })

	lastFetched := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	started := lastFetched.Add(24 * time.Hour)
	require.NoError(t, repo.SetLastFetched(ctx, "example.com", lastFetched))
	var gotAfter *time.Time
	fetcher := fetcherFunc(func(_ context.Context, _ string, after *time.Time, _ func([]improvmx.Log) error) error {
		gotAfter = after
		return nil
	})
	service := syncservice.New(fetcher, repo, time.Hour, slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)), func() time.Time { return started })

	require.NoError(t, service.Sync(ctx, []string{"example.com"}, true))
	assert.Nil(t, gotAfter)
}

func TestSyncRerunDoesNotInsertDuplicateLogsOrEvents(t *testing.T) {
	ctx := context.Background()
	repo, err := rootinternal.NewRepository(ctx, t.TempDir()+"/sync.db")
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, repo.Close()) })

	firstStart := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	secondStart := firstStart.Add(time.Hour)
	createdAt := firstStart.Add(-time.Hour)
	log := improvmx.Log{
		ID:        "repeat-log",
		CreatedAt: createdAt,
		Events: []improvmx.Event{{
			ID:        "repeat-event",
			CreatedAt: createdAt.Add(time.Second),
		}},
	}
	fetcher := fetcherFunc(func(_ context.Context, _ string, _ *time.Time, yield func([]improvmx.Log) error) error {
		return yield([]improvmx.Log{log})
	})
	var output bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&output, nil))
	starts := []time.Time{firstStart, secondStart}
	startIndex := 0
	service := syncservice.New(fetcher, repo, time.Hour, logger, func() time.Time {
		start := starts[startIndex]
		startIndex++
		return start
	})

	require.NoError(t, service.Sync(ctx, []string{"example.com"}, false))
	require.NoError(t, service.Sync(ctx, []string{"example.com"}, false))

	var logCount, eventCount int
	require.NoError(t, repo.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM logs WHERE id = ?`, log.ID).Scan(&logCount))
	require.NoError(t, repo.DB().QueryRowContext(ctx, `
		SELECT COUNT(*) FROM events e JOIN logs l ON l.pk = e.log_id WHERE l.id = ?`, log.ID).Scan(&eventCount))
	assert.Equal(t, 1, logCount)
	assert.Equal(t, 1, eventCount)
	lastFetched, err := repo.LastFetched(ctx, "example.com")
	require.NoError(t, err)
	require.NotNil(t, lastFetched)
	assert.Equal(t, secondStart, *lastFetched)

	var summaries []map[string]any
	for _, line := range bytes.Split(bytes.TrimSpace(output.Bytes()), []byte("\n")) {
		var summary map[string]any
		require.NoError(t, json.Unmarshal(line, &summary))
		summaries = append(summaries, summary)
	}
	require.Len(t, summaries, 2)
	assert.Equal(t, float64(1), summaries[0]["logs_inserted"])
	assert.Equal(t, float64(1), summaries[0]["events_inserted"])
	assert.Equal(t, float64(0), summaries[1]["logs_inserted"])
	assert.Equal(t, float64(0), summaries[1]["events_inserted"])
}

func TestSyncContinuesAfterDomainFailureAndKeepsCommittedPages(t *testing.T) {
	ctx := context.Background()
	repo, err := rootinternal.NewRepository(ctx, t.TempDir()+"/sync.db")
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, repo.Close()) })

	previous := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	started := previous.Add(24 * time.Hour)
	require.NoError(t, repo.SetLastFetched(ctx, "broken.example", previous))
	brokenLog := improvmx.Log{ID: "partial-log", CreatedAt: previous}
	healthyLog := improvmx.Log{ID: "healthy-log", CreatedAt: started}
	var calls []string
	afterByDomain := make(map[string]*time.Time)
	fetcher := fetcherFunc(func(_ context.Context, domain string, after *time.Time, yield func([]improvmx.Log) error) error {
		calls = append(calls, domain)
		afterByDomain[domain] = after
		if domain == "broken.example" {
			if err := yield([]improvmx.Log{brokenLog}); err != nil {
				return err
			}
			return errors.New("temporary API failure")
		}
		return yield([]improvmx.Log{healthyLog})
	})
	var output bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&output, nil))
	service := syncservice.New(fetcher, repo, time.Hour, logger, func() time.Time { return started })

	err = service.Sync(ctx, []string{"broken.example", "healthy.example"}, false)
	require.ErrorContains(t, err, "temporary API failure")
	assert.Equal(t, []string{"broken.example", "healthy.example"}, calls)
	require.NotNil(t, afterByDomain["broken.example"])
	assert.Equal(t, previous.Add(-time.Hour), *afterByDomain["broken.example"])
	assert.Nil(t, afterByDomain["healthy.example"])

	brokenLast, err := repo.LastFetched(ctx, "broken.example")
	require.NoError(t, err)
	require.NotNil(t, brokenLast)
	assert.Equal(t, previous, *brokenLast)
	healthyLast, err := repo.LastFetched(ctx, "healthy.example")
	require.NoError(t, err)
	require.NotNil(t, healthyLast)
	assert.Equal(t, started, *healthyLast)

	var brokenDomain, healthyDomain string
	require.NoError(t, repo.DB().QueryRowContext(ctx, `SELECT domain FROM logs WHERE id = ?`, brokenLog.ID).Scan(&brokenDomain))
	require.NoError(t, repo.DB().QueryRowContext(ctx, `SELECT domain FROM logs WHERE id = ?`, healthyLog.ID).Scan(&healthyDomain))
	assert.Equal(t, "broken.example", brokenDomain)
	assert.Equal(t, "healthy.example", healthyDomain)

	var summaries []map[string]any
	for _, line := range bytes.Split(bytes.TrimSpace(output.Bytes()), []byte("\n")) {
		var summary map[string]any
		require.NoError(t, json.Unmarshal(line, &summary))
		summaries = append(summaries, summary)
	}
	require.Len(t, summaries, 2)
	assert.Equal(t, "sync done", summaries[0]["msg"])
	assert.Equal(t, "broken.example", summaries[0]["domain"])
	assert.Equal(t, "sync done", summaries[1]["msg"])
	assert.Equal(t, "healthy.example", summaries[1]["domain"])
}
