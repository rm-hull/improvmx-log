package web_test

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/rm-hull/improvmx-log/internal/metrics"
	"github.com/rm-hull/improvmx-log/internal/web"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

func TestHealthzReturnsOKWhenDatabaseIsOpen(t *testing.T) {
	registry := prometheus.NewRegistry()
	_, err := metrics.New(registry)
	require.NoError(t, err)
	db := openTestDB(t)
	handler := newHandler(t, db, registry)

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/healthz", nil))

	assert.Equal(t, http.StatusOK, response.Code)
}

func TestHealthzReturnsServiceUnavailableWhenDatabaseIsClosed(t *testing.T) {
	registry := prometheus.NewRegistry()
	_, err := metrics.New(registry)
	require.NoError(t, err)
	db := openTestDB(t)
	handler := newHandler(t, db, registry)
	require.NoError(t, db.Close())

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/healthz", nil))

	assert.Equal(t, http.StatusServiceUnavailable, response.Code)
}

func TestMetricsEndpointExposesApplicationAndHTTPMetrics(t *testing.T) {
	registry := prometheus.NewRegistry()
	serviceMetrics, err := metrics.New(registry)
	require.NoError(t, err)
	serviceMetrics.InitializeDomain("example.com", nil)
	serviceMetrics.APIRequest("200")
	serviceMetrics.SyncRun(time.Second, nil)
	serviceMetrics.DomainSync("example.com", time.Now(), 1, 1, nil)
	handler := newHandler(t, openTestDB(t), registry)

	healthResponse := httptest.NewRecorder()
	handler.ServeHTTP(healthResponse, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/healthz", nil))
	assert.Equal(t, http.StatusOK, healthResponse.Code)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/metrics", nil))

	assert.Equal(t, http.StatusOK, response.Code)
	for _, metric := range []string{
		"improvmx_sync_runs_total",
		"improvmx_sync_duration_seconds",
		"improvmx_sync_last_success_timestamp_seconds",
		"improvmx_logs_inserted_total",
		"improvmx_events_inserted_total",
		"improvmx_domain_sync_errors_total",
		"improvmx_api_requests_total",
		"go_goroutines",
		"process_cpu_seconds_total",
		"improvmx_gonic_http_requests_total",
		"improvmx_gonic_http_request_duration_seconds",
		"improvmx_gonic_http_request_size_bytes",
		"improvmx_gonic_http_response_size_bytes",
	} {
		assert.Contains(t, response.Body.String(), metric)
	}
}

func TestMetricsFamiliesAreExposedBeforeFirstSync(t *testing.T) {
	registry := prometheus.NewRegistry()
	_, err := metrics.New(registry)
	require.NoError(t, err)
	openDB := openTestDB(t)
	handler := newHandler(t, openDB, registry)

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/metrics", nil))

	assert.Equal(t, http.StatusOK, response.Code)
	assert.Contains(t, response.Body.String(), "improvmx_sync_runs_total")
	assert.Contains(t, response.Body.String(), "improvmx_api_requests_total")
}

func TestHealthAndMetricsRequestsAreExcludedFromStructuredLogs(t *testing.T) {
	var output bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&output, nil))
	registry := prometheus.NewRegistry()
	_, err := metrics.New(registry)
	require.NoError(t, err)
	handler, err := web.NewServer(openTestDB(t), registry, logger)
	require.NoError(t, err)

	for _, path := range []string{"/healthz", "/metrics"} {
		response := httptest.NewRecorder()
		request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
		request.Header.Set("X-Request-ID", "test-request-id")
		handler.ServeHTTP(response, request)
		assert.Empty(t, output.String(), "request logs for %s are suppressed", path)
	}
	response := httptest.NewRecorder()
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/unmatched", nil)
	request.Header.Set("X-Request-ID", "test-request-id")
	handler.ServeHTTP(response, request)
	assert.True(t, json.Valid(bytes.TrimSpace(output.Bytes())))
	assert.NotEmpty(t, output.String())
	assert.NotContains(t, output.String(), "test-request-id")
	assert.NotContains(t, output.String(), "client_ip")
}

func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	require.NoError(t, db.PingContext(t.Context()))
	t.Cleanup(func() { assert.NoError(t, db.Close()) })
	return db
}

func newHandler(t *testing.T, db *sql.DB, registry *prometheus.Registry) http.Handler {
	t.Helper()
	handler, err := web.NewServer(db, registry, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	require.NoError(t, err)
	return handler
}
