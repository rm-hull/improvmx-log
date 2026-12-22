package config

import (
	"os"
	"strings"
	"testing"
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
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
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
	if err != nil {
		t.Fatalf("Load(false) error = %v", err)
	}
	if cfg.BaseURL != "https://api.improvmx.com/v4" {
		t.Errorf("BaseURL = %q", cfg.BaseURL)
	}
	if cfg.RequestsPerMinute != 25 {
		t.Errorf("RequestsPerMinute = %d, want 25", cfg.RequestsPerMinute)
	}
	if cfg.DBPath != "./data/improvmx-log.db" {
		t.Errorf("DBPath = %q", cfg.DBPath)
	}
	if cfg.SyncSchedule != "*/15 * * * *" {
		t.Errorf("SyncSchedule = %q", cfg.SyncSchedule)
	}
	if cfg.SyncOverlap.String() != "120h0m0s" {
		t.Errorf("SyncOverlap = %s", cfg.SyncOverlap)
	}
	if cfg.ListenAddr != ":8080" || cfg.LogLevel != "info" {
		t.Errorf("ListenAddr, LogLevel = %q, %q", cfg.ListenAddr, cfg.LogLevel)
	}
}

func TestLoadRequiresCredentialsAndNormalizesDomains(t *testing.T) {
	clearConfigEnvironment(t)
	if _, err := Load(true); err == nil {
		t.Fatal("Load(true) error = nil, want required-value errors")
	}
	t.Setenv("IMPROVMX_API_KEY", "  secret  ")
	t.Setenv("IMPROVMX_DOMAINS", " Example.com,example.org,,EXAMPLE.COM ")
	cfg, err := Load(true)
	if err != nil {
		t.Fatalf("Load(true) error = %v", err)
	}
	if cfg.APIKey != "secret" {
		t.Errorf("APIKey = %q, want trimmed key", cfg.APIKey)
	}
	if got, want := strings.Join(cfg.Domains, ","), "example.com,example.org"; got != want {
		t.Errorf("Domains = %q, want %q", got, want)
	}
}

func TestLoadReportsAllValidationErrors(t *testing.T) {
	clearConfigEnvironment(t)
	t.Setenv("IMPROVMX_REQUESTS_PER_MINUTE", "0")
	t.Setenv("SYNC_OVERLAP", "-1h")
	t.Setenv("LOG_LEVEL", "verbose")
	_, err := Load(true)
	if err == nil {
		t.Fatal("Load(true) error = nil, want validation errors")
	}
	for _, want := range []string{"IMPROVMX_API_KEY", "IMPROVMX_DOMAINS", "IMPROVMX_REQUESTS_PER_MINUTE", "SYNC_OVERLAP", "LOG_LEVEL"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not contain %q", err, want)
		}
	}
}
