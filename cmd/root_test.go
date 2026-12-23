package cmd

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	rootinternal "github.com/rm-hull/improvmx-log/internal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVersionPrintsVersionAndCommit(t *testing.T) {
	root := NewRootCmd("1.2.3", "abc123")
	var output bytes.Buffer
	root.SetOut(&output)
	root.SetArgs([]string{"version"})

	require.NoError(t, root.Execute())
	for _, want := range []string{"version: 1.2.3", "commit: abc123"} {
		assert.Contains(t, output.String(), want)
	}
}

func TestUnknownCommandReturnsError(t *testing.T) {
	root := NewRootCmd("dev", "none")
	root.SetArgs([]string{"unknown"})

	assert.Error(t, root.Execute())
}

func TestSyncCommandFetchesAndStoresState(t *testing.T) {
	type requestInfo struct {
		path     string
		limit    string
		order    string
		user     string
		password string
		after    string
		hasAuth  bool
	}
	requests := make(chan requestInfo, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, hasAuth := r.BasicAuth()
		requests <- requestInfo{
			path:     r.URL.Path,
			limit:    r.URL.Query().Get("limit"),
			order:    r.URL.Query().Get("order"),
			user:     user,
			password: password,
			after:    r.URL.Query().Get("after"),
			hasAuth:  hasAuth,
		}
		_, _ = io.WriteString(w, `{"logs":[],"next_cursor":null}`)
	}))
	defer server.Close()

	dbPath := filepath.Join(t.TempDir(), "sync.db")
	ctx := context.Background()
	seedRepo, err := rootinternal.NewRepository(ctx, dbPath)
	require.NoError(t, err)
	previous := time.Now().UTC().Add(-time.Hour)
	require.NoError(t, seedRepo.SetLastFetched(ctx, "example.com", previous))
	require.NoError(t, seedRepo.Close())
	t.Setenv("IMPROVMX_API_KEY", "example-key")
	t.Setenv("IMPROVMX_DOMAINS", "example.com")
	t.Setenv("IMPROVMX_BASE_URL", server.URL+"/v4")
	t.Setenv("DB_PATH", dbPath)
	previousLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(io.Discard, nil)))
	t.Cleanup(func() { slog.SetDefault(previousLogger) })

	root := NewRootCmd("dev", "test")
	root.SetArgs([]string{"sync", "--full"})
	var output bytes.Buffer
	root.SetOut(&output)
	root.SetErr(&output)
	require.NoError(t, root.Execute())

	request := <-requests
	assert.Equal(t, "/v4/domains/example.com/logs", request.path)
	assert.Equal(t, "200", request.limit)
	assert.Equal(t, "created_asc", request.order)
	assert.True(t, request.hasAuth)
	assert.Equal(t, "api", request.user)
	assert.Equal(t, "example-key", request.password)
	assert.Empty(t, request.after)

	repo, err := rootinternal.NewRepository(ctx, dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, repo.Close()) })
	lastFetched, err := repo.LastFetched(ctx, "example.com")
	require.NoError(t, err)
	require.NotNil(t, lastFetched)
	assert.True(t, lastFetched.After(previous))
}
