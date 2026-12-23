package main

import (
	"errors"
	"fmt"
	"log/slog"
	"os"

	"github.com/joho/godotenv"
	"github.com/rm-hull/godx"
	"github.com/rm-hull/improvmx-log/cmd"
	"github.com/rm-hull/improvmx-log/internal/logx"
)

var (
	version = "dev"
	commit  = "none"
)

func main() {
	if err := godotenv.Load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		fmt.Fprintf(os.Stderr, "load .env: %v\n", err)
		os.Exit(1)
	}

	level := os.Getenv("LOG_LEVEL")
	if level == "" {
		level = "info"
	}
	logger, err := logx.New(level, os.Stdout)
	if err != nil {
		fmt.Fprintf(os.Stderr, "configure logger: %v\n", err)
		os.Exit(1)
	}
	slog.SetDefault(logger)
	godx.Diagnostics(logger)

	if err := cmd.NewRootCmd(version, commit).Execute(); err != nil {
		slog.Error("command failed", "error", err)
		os.Exit(1)
	}
}
