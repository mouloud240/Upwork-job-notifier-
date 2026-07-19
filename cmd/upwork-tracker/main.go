package main

import (
	"log/slog"
	"os"

	"github.com/mouloud/upwork-tracker/internal/config"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{
		Level: slog.LevelDebug,
	}))

	configPath := os.Getenv("CONFIG_PATH")
	if configPath == "" {
		configPath = "config.yaml"
	}

	cfgManager := config.NewManager(logger)
	if err := cfgManager.Load(configPath); err != nil {
		logger.Error("failed to load config", "error", err)
		os.Exit(1)
	}

	cfg := cfgManager.Get()
	logger.Info("upwork-tracker config loaded successfully",
		"feed_url", cfg.FeedURL,
		"poll_interval_seconds", cfg.PollIntervalSeconds,
		"rules", len(cfg.Rules),
	)

	// TODO: wire up store, fetcher, matcher, notifiers, poller, signal handlers
	logger.Info("upwork-tracker exited")
}
