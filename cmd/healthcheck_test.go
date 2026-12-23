package cmd

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHealthcheckCommandReturnsSuccessForHealthyService(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	setHealthcheckEnvironment(t, server.URL)

	root := NewRootCmd("dev", "test")
	root.SetArgs([]string{"healthcheck"})

	require.NoError(t, root.Execute())
}

func TestHealthcheckCommandReturnsFailureForUnhealthyService(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	setHealthcheckEnvironment(t, server.URL)

	root := NewRootCmd("dev", "test")
	root.SetArgs([]string{"healthcheck"})

	assert.Error(t, root.Execute())
}

func setHealthcheckEnvironment(t *testing.T, serverURL string) {
	t.Helper()
	t.Setenv("LISTEN_ADDR", strings.TrimPrefix(serverURL, "http://"))
	t.Setenv("IMPROVMX_REQUESTS_PER_MINUTE", "25")
	t.Setenv("SYNC_OVERLAP", "120h")
	t.Setenv("LOG_LEVEL", "info")
}
