package improvmx

import (
	"bytes"
	"context"
	"encoding/json"
	stdErrors "errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	cockroacherrors "github.com/cockroachdb/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/time/rate"
)

const testAPIKey = "test-api-key"

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "api", name))
	assert.NoError(t, err, "read fixture %s", name)
	return data
}

func newTestClient(t *testing.T, baseURL string, attempts func(string)) *Client {
	t.Helper()
	client, err := NewClient(testAPIKey, baseURL, rate.NewLimiter(rate.Inf, 1), attempts)
	require.NoError(t, err)
	return client
}

func TestFetchPagesUsesPathBasicAuthAndQuery(t *testing.T) {
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		username, password, ok := r.BasicAuth()
		assert.True(t, ok)
		assert.Equal(t, "api", username)
		assert.Equal(t, testAPIKey, password)
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "/v4/domains/example.com/logs", r.URL.Path)
		assert.Equal(t, "200", r.URL.Query().Get("limit"))
		assert.Equal(t, "created_asc", r.URL.Query().Get("order"))
		assert.Equal(t, "2026-12-01T11:00:00Z", r.URL.Query().Get("after"))
		assert.Empty(t, r.URL.Query().Get("cursor"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(fixture(t, "logs-page-2.json"))
	}))
	defer server.Close()
	var attempts []string
	client := newTestClient(t, server.URL+"/v4", func(code string) { attempts = append(attempts, code) })
	after := time.Date(2026, 12, 1, 12, 0, 0, 0, time.FixedZone("test", 3600))
	var pages int
	err := client.FetchPages(context.Background(), "example.com", &after, func(logs []Log) error {
		pages++
		if assert.Len(t, logs, 1) {
			assert.Equal(t, "log-2", logs[0].ID)
		}
		return nil
	})
	require.NoError(t, err)
	assert.Equal(t, 1, pages)
	assert.Equal(t, int64(1), requests.Load())
	assert.Equal(t, []string{"200"}, attempts)
}

func TestFetchPagesOmitsAfterWhenNil(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.NotContains(t, r.URL.Query(), "after")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(fixture(t, "logs-page-2.json"))
	}))
	defer server.Close()
	client := newTestClient(t, server.URL, nil)
	require.NoError(t, client.FetchPages(context.Background(), "example.com", nil, func([]Log) error { return nil }))
}

func TestFetchPagesPaginatesAndKeepsQueryParameters(t *testing.T) {
	var cursors []string
	var afterValues []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		cursors = append(cursors, query.Get("cursor"))
		afterValues = append(afterValues, query.Get("after"))
		assert.Equal(t, "200", query.Get("limit"))
		assert.Equal(t, "created_asc", query.Get("order"))
		w.Header().Set("Content-Type", "application/json")
		name := "logs-page-1.json"
		if query.Get("cursor") != "" {
			name = "logs-page-2.json"
		}
		_, _ = w.Write(fixture(t, name))
	}))
	defer server.Close()
	client := newTestClient(t, server.URL, nil)
	after := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	var ids []string
	err := client.FetchPages(context.Background(), "example.com", &after, func(logs []Log) error {
		if len(logs) > 0 {
			ids = append(ids, logs[0].ID)
		}
		return nil
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"", "cursor-2"}, cursors)
	assert.Equal(t, []string{"2026-12-01T12:00:00Z", "2026-12-01T12:00:00Z"}, afterValues)
	assert.Equal(t, "log-1,log-2", strings.Join(ids, ","))
}

func TestFetchPagesRejectsRepeatedCursor(t *testing.T) {
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = io.WriteString(w, `{"logs":[],"next_cursor":"same"}`)
	}))
	defer server.Close()
	client := newTestClient(t, server.URL, nil)
	err := client.FetchPages(context.Background(), "example.com", nil, func([]Log) error { return nil })
	require.Error(t, err)
	assert.ErrorContains(t, err, "cursor")
	assert.Equal(t, int64(2), requests.Load())
}

func TestFetchPagesRetriesTooManyRequestsAndCountsAttempts(t *testing.T) {
	var requests atomic.Int64
	var attempts []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if requests.Add(1) == 1 {
			w.Header().Set("Retry-After", "1")
			http.Error(w, `{"message":"rate limited"}`, http.StatusTooManyRequests)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(fixture(t, "logs-page-2.json"))
	}))
	defer server.Close()
	client := newTestClient(t, server.URL, func(code string) { attempts = append(attempts, code) })
	started := time.Now()
	require.NoError(t, client.FetchPages(context.Background(), "example.com", nil, func([]Log) error { return nil }))
	assert.GreaterOrEqual(t, time.Since(started), time.Second)
	assert.Equal(t, int64(2), requests.Load())
	assert.Equal(t, "429,200", strings.Join(attempts, ","))
}

func TestFetchPagesRetriesServerErrorsAtMostFiveTimes(t *testing.T) {
	var requests atomic.Int64
	var attempts []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		http.Error(w, `{"message":"server unavailable"}`, http.StatusServiceUnavailable)
	}))
	defer server.Close()
	client := newTestClient(t, server.URL, func(code string) { attempts = append(attempts, code) })

	err := client.FetchPages(context.Background(), "example.com", nil, func([]Log) error { return nil })
	require.Error(t, err)
	assert.ErrorContains(t, err, "503")
	assert.ErrorContains(t, err, "server unavailable")
	assert.Equal(t, int64(6), requests.Load())
	assert.Equal(t, []string{"503", "503", "503", "503", "503", "503"}, attempts)
}

func TestFetchPagesDoesNotRetryUnauthorized(t *testing.T) {
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		http.Error(w, `{"message":"unauthorized"}`, http.StatusUnauthorized)
	}))
	defer server.Close()
	client := newTestClient(t, server.URL, nil)
	err := client.FetchPages(context.Background(), "example.com", nil, func([]Log) error { return nil })
	require.Error(t, err)
	assert.ErrorContains(t, err, "401")
	assert.ErrorContains(t, err, "unauthorized")
	assert.Equal(t, int64(1), requests.Load())
}

func TestFetchPagesRedactsAPIKeyFromErrorsAndLogs(t *testing.T) {
	var output bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: slog.LevelDebug}))
	previous := slog.Default()
	slog.SetDefault(logger)
	t.Cleanup(func() { slog.SetDefault(previous) })
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if requests.Add(1) == 1 {
			http.Error(w, `{"message":"temporary failure"}`, http.StatusInternalServerError)
			return
		}
		http.Error(w, `{"message":"bad key test-api-key"}`, http.StatusForbidden)
	}))
	defer server.Close()
	client := newTestClient(t, server.URL, nil)
	err := client.FetchPages(context.Background(), "example.com", nil, func([]Log) error { return nil })
	require.Error(t, err)
	assert.ErrorContains(t, err, "403")
	assert.ErrorContains(t, err, "bad key")
	assert.NotContains(t, err.Error(), testAPIKey)
	assert.Contains(t, output.String(), `"msg":"performing request"`)
	assert.NotContains(t, output.String(), testAPIKey)
}

func TestFetchPagesHonorsContextCancellation(t *testing.T) {
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}))
	defer server.Close()
	client := newTestClient(t, server.URL, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- client.FetchPages(ctx, "example.com", nil, func([]Log) error { return nil })
	}()
	<-started
	cancel()
	select {
	case err := <-done:
		assert.ErrorIs(t, err, context.Canceled)
	case <-time.After(time.Second):
		require.Fail(t, "FetchPages() did not return after context cancellation")
	}
}

func TestFetchPagesHonorsContextCancellationWhileWaitingForRateLimit(t *testing.T) {
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write(fixture(t, "logs-page-2.json"))
	}))
	defer server.Close()
	limiter := rate.NewLimiter(rate.Limit(1), 1)
	require.NoError(t, limiter.Wait(context.Background()))
	client, err := NewClient(testAPIKey, server.URL, limiter, nil)
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	timer := time.AfterFunc(20*time.Millisecond, cancel)
	defer timer.Stop()
	defer cancel()
	err = client.FetchPages(ctx, "example.com", nil, func([]Log) error { return nil })
	assert.ErrorIs(t, err, context.Canceled)
	assert.Zero(t, requests.Load())
}

func TestFetchPagesPreservesCockroachErrorDetails(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"logs":[]}`)
	}))
	defer server.Close()
	client := newTestClient(t, server.URL, nil)
	wantErr := stdErrors.New("page processing failed")

	err := client.FetchPages(context.Background(), "example.com", nil, func([]Log) error {
		return wantErr
	})
	require.ErrorIs(t, err, wantErr)
	var safeDetails []string
	for _, detail := range cockroacherrors.GetAllSafeDetails(err) {
		safeDetails = append(safeDetails, detail.SafeDetails...)
	}
	assert.Contains(t, strings.Join(safeDetails, "\n"), "client.go")
}

func TestFetchPagesDecodesNullFieldsAndIgnoresUnknownFields(t *testing.T) {
	var result []Log
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"unknown":"ignored","logs":[{"id":"log-null","created_at":"2026-12-01T12:00:00Z","forward":null,"sender":{"email":"sender@example.com","name":null},"recipient":{"email":"recipient@example.com","name":null},"events":[]}],"next_cursor":null}`)
	}))
	defer server.Close()
	client := newTestClient(t, server.URL, nil)
	err := client.FetchPages(context.Background(), "example.com", nil, func(logs []Log) error {
		result = append(result, logs...)
		return nil
	})
	require.NoError(t, err)
	if assert.Len(t, result, 1) {
		assert.Nil(t, result[0].Forward)
		assert.Nil(t, result[0].Sender.Name)
		assert.Nil(t, result[0].Recipient.Name)
	}
}

func TestFetchPagesUsesPerRequestTimeout(t *testing.T) {
	client := newTestClient(t, "http://example.test", nil)
	assert.Equal(t, 30*time.Second, client.httpClient.Timeout)
}

func TestQueryEscapesDomainPath(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/domains/example.com%2Fignored/logs", r.URL.EscapedPath())
		_, _ = w.Write(fixture(t, "logs-page-2.json"))
	}))
	defer server.Close()
	client := newTestClient(t, server.URL, nil)
	require.NoError(t, client.FetchPages(context.Background(), "example.com/ignored", nil, func([]Log) error { return nil }))
}

func TestPageFixtureIsValidJSON(t *testing.T) {
	for _, name := range []string{"logs-page-1.json", "logs-page-2.json"} {
		var response struct {
			Logs []Log `json:"logs"`
		}
		require.NoError(t, json.Unmarshal(fixture(t, name), &response), "unmarshal fixture %s", name)
	}
}

func TestQueryUsesExpectedParameters(t *testing.T) {
	query := url.Values{"limit": {"200"}, "order": {"created_asc"}}
	assert.Equal(t, "limit=200&order=created_asc", query.Encode())
}
