package cmd

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rm-hull/improvmx-log/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSyncJobSkipsOverlappingRun(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := make(chan struct{})
	release := make(chan struct{})
	var startedOnce sync.Once
	var executions atomic.Int32
	job := newSyncJob(ctx, slog.New(slog.NewJSONHandler(io.Discard, nil)), func(context.Context) error {
		executions.Add(1)
		startedOnce.Do(func() { close(started) })
		<-release
		return nil
	})
	done := make(chan struct{})
	go func() {
		job.Run()
		close(done)
	}()
	<-started
	secondDone := make(chan struct{})
	go func() {
		job.Run()
		close(secondDone)
	}()
	secondReturned := false
	select {
	case <-secondDone:
		secondReturned = true
	case <-time.After(100 * time.Millisecond):
	}
	assert.Equal(t, int32(1), executions.Load())
	close(release)
	select {
	case <-done:
	case <-time.After(time.Second):
		require.Fail(t, "sync job did not finish")
	}
	select {
	case <-secondDone:
	case <-time.After(time.Second):
		require.Fail(t, "overlapping trigger did not finish")
	}
	assert.True(t, secondReturned, "overlapping trigger should be skipped without waiting")
}

func TestRunDaemonCancellationShutsDownHTTPServer(t *testing.T) {
	requestStarted := make(chan struct{})
	var once sync.Once
	apiServer := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
		once.Do(func() { close(requestStarted) })
		<-request.Context().Done()
	}))
	defer apiServer.Close()
	listenAddr := availableListenAddress(t)
	cfg := config.Config{
		APIKey:            "test-key",
		Domains:           []string{"example.com"},
		BaseURL:           apiServer.URL + "/v4",
		RequestsPerMinute: 25,
		DBPath:            filepath.Join(t.TempDir(), "daemon.db"),
		SyncSchedule:      "0 0 1 1 *",
		SyncOverlap:       time.Hour,
		ListenAddr:        listenAddr,
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		result <- runDaemon(ctx, cfg, slog.New(slog.NewJSONHandler(io.Discard, nil)), "test-version")
	}()

	select {
	case <-requestStarted:
	case <-time.After(5 * time.Second):
		cancel()
		require.Fail(t, "startup sync did not reach the API")
	}
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+listenAddr+"/healthz", nil)
	require.NoError(t, err)
	response, err := http.DefaultClient.Do(request)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, response.StatusCode)
	require.NoError(t, response.Body.Close())
	cancel()

	select {
	case err := <-result:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		require.Fail(t, "daemon did not stop after context cancellation")
	}
	request, err = http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+listenAddr+"/healthz", nil)
	require.NoError(t, err)
	response, err = http.DefaultClient.Do(request)
	assert.Error(t, err, "HTTP server must be shut down")
	if response != nil {
		assert.NoError(t, response.Body.Close())
	}
}

func availableListenAddress(t *testing.T) string {
	t.Helper()
	listenConfig := net.ListenConfig{}
	listener, err := listenConfig.Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	address := listener.Addr().String()
	require.NoError(t, listener.Close())
	return address
}
