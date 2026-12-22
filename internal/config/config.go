package config

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/caarlos0/env/v11"
)

type Config struct {
	APIKey            string
	Domains           []string
	BaseURL           string
	RequestsPerMinute int
	DBPath            string
	SyncSchedule      string
	SyncOverlap       time.Duration
	ListenAddr        string
	LogLevel          string
}

type environment struct {
	APIKey            string        `env:"IMPROVMX_API_KEY"`
	Domains           string        `env:"IMPROVMX_DOMAINS"`
	BaseURL           string        `env:"IMPROVMX_BASE_URL" envDefault:"https://api.improvmx.com/v4"`
	RequestsPerMinute int           `env:"IMPROVMX_REQUESTS_PER_MINUTE" envDefault:"25"`
	DBPath            string        `env:"DB_PATH" envDefault:"./data/improvmx-log.db"`
	SyncSchedule      string        `env:"SYNC_SCHEDULE" envDefault:"*/15 * * * *"`
	SyncOverlap       time.Duration `env:"SYNC_OVERLAP" envDefault:"120h"`
	ListenAddr        string        `env:"LISTEN_ADDR" envDefault:":8080"`
	LogLevel          string        `env:"LOG_LEVEL" envDefault:"info"`
}

func Load(requireCredentials bool) (Config, error) {
	var values environment
	if err := env.Parse(&values); err != nil {
		return Config{}, fmt.Errorf("parse environment: %w", err)
	}

	cfg := Config{
		APIKey:            strings.TrimSpace(values.APIKey),
		Domains:           normalizeDomains(values.Domains),
		BaseURL:           strings.TrimSpace(values.BaseURL),
		RequestsPerMinute: values.RequestsPerMinute,
		DBPath:            strings.TrimSpace(values.DBPath),
		SyncSchedule:      strings.TrimSpace(values.SyncSchedule),
		SyncOverlap:       values.SyncOverlap,
		ListenAddr:        strings.TrimSpace(values.ListenAddr),
		LogLevel:          strings.ToLower(strings.TrimSpace(values.LogLevel)),
	}

	var validationErrors []string
	if requireCredentials {
		if cfg.APIKey == "" {
			validationErrors = append(validationErrors, "IMPROVMX_API_KEY is required")
		}
		if len(cfg.Domains) == 0 {
			validationErrors = append(validationErrors, "IMPROVMX_DOMAINS must contain at least one domain")
		}
	}
	if cfg.RequestsPerMinute <= 0 {
		validationErrors = append(validationErrors, "IMPROVMX_REQUESTS_PER_MINUTE must be positive")
	}
	if cfg.SyncOverlap < 0 {
		validationErrors = append(validationErrors, "SYNC_OVERLAP must not be negative")
	}
	switch cfg.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		validationErrors = append(validationErrors, "LOG_LEVEL must be one of debug, info, warn, error")
	}
	if len(validationErrors) > 0 {
		return Config{}, errors.New(strings.Join(validationErrors, "; "))
	}
	return cfg, nil
}

func normalizeDomains(raw string) []string {
	seen := make(map[string]struct{})
	domains := make([]string, 0)
	for _, domain := range strings.Split(raw, ",") {
		domain = strings.ToLower(strings.TrimSpace(domain))
		if domain == "" {
			continue
		}
		if _, ok := seen[domain]; ok {
			continue
		}
		seen[domain] = struct{}{}
		domains = append(domains, domain)
	}
	return domains
}
