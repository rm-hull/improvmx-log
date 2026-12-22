package config

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var configEnvironment = []string{
	"IMPROVMX_API_KEY",
	"IMPROVMX_DOMAINS",
	"IMPROVMX_BASE_URL",
	"IMPROVMX_REQUESTS_PER_MINUTE",
	"DB_PATH",
	"SYNC_SCHEDULE",
	"SYNC_OVERLAP",
	"LISTEN_ADDR",
	"LOG_LEVEL",
}

func clearConfigEnvironment(t *testing.T) {
	t.Helper()
	for _, name := range configEnvironment {
		value, exists := os.LookupEnv(name)
		require.NoError(t, os.Unsetenv(name))
		t.Cleanup(func() {
			if exists {
				_ = os.Setenv(name, value)
			} else {
				_ = os.Unsetenv(name)
			}
		})
	}
}

func TestLoadDefaults(t *testing.T) {
	clearConfigEnvironment(t)
	cfg, err := Load(false)
	require.NoError(t, err)
	assert.Equal(t, "https://api.improvmx.com/v4", cfg.BaseURL)
	assert.Equal(t, 25, cfg.RequestsPerMinute)
	assert.Equal(t, "./data/improvmx-log.db", cfg.DBPath)
	assert.Equal(t, "*/15 * * * *", cfg.SyncSchedule)
	assert.Equal(t, "120h0m0s", cfg.SyncOverlap.String())
	assert.Equal(t, ":8080", cfg.ListenAddr)
	assert.Equal(t, "info", cfg.LogLevel)
}

func TestLoadRequiresCredentialsAndNormalizesDomains(t *testing.T) {
	clearConfigEnvironment(t)
	_, err := Load(true)
	assert.Error(t, err)
	t.Setenv("IMPROVMX_API_KEY", "  secret  ")
	t.Setenv("IMPROVMX_DOMAINS", " Example.com,example.org,,EXAMPLE.COM ")
	cfg, err := Load(true)
	require.NoError(t, err)
	assert.Equal(t, "secret", cfg.APIKey)
	assert.Equal(t, "example.com,example.org", strings.Join(cfg.Domains, ","))
}

func TestLoadReportsAllValidationErrors(t *testing.T) {
	clearConfigEnvironment(t)
	t.Setenv("IMPROVMX_REQUESTS_PER_MINUTE", "0")
	t.Setenv("SYNC_OVERLAP", "-1h")
	t.Setenv("LOG_LEVEL", "verbose")
	_, err := Load(true)
	require.Error(t, err)
	for _, want := range []string{"IMPROVMX_API_KEY", "IMPROVMX_DOMAINS", "IMPROVMX_REQUESTS_PER_MINUTE", "SYNC_OVERLAP", "LOG_LEVEL"} {
		assert.ErrorContains(t, err, want)
	}
}
