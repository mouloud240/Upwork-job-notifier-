package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/mouloud/upwork-tracker/internal/config"
	"github.com/mouloud/upwork-tracker/internal/fetcher"
	"github.com/mouloud/upwork-tracker/internal/notifier"
	"github.com/mouloud/upwork-tracker/internal/poller"
	"github.com/mouloud/upwork-tracker/internal/store"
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

	dbPath := os.Getenv("DB_PATH")
	if dbPath == "" {
		dbPath = "data/upwork-tracker.db"
	}

	if err := os.MkdirAll(filepath.Dir(dbPath), 0700); err != nil {
		logger.Error("failed to create data directory", "error", err)
		os.Exit(1)
	}

	boltStore, err := store.NewBoltStore(dbPath)
	if err != nil {
		logger.Error("failed to open store", "error", err, "path", dbPath)
		os.Exit(1)
	}
	defer boltStore.Close()

	tokenMgr := fetcher.NewTokenManager(
		boltStore.DB(),
		cfg.Upwork.ClientID,
		cfg.Upwork.ClientSecret,
		cfg.Upwork.GraphQLURL,
		logger,
	)

	if cfg.Upwork.RefreshToken != "" {
		tokenMgr.SeedRefreshToken(cfg.Upwork.RefreshToken)
	}

	feedFetcher := fetcher.NewGraphQLFetcher(
		tokenMgr,
		cfg.Upwork.SearchQuery,
		cfg.Upwork.GraphQLURL,
		logger,
	)

	notifierMap := buildNotifiers(cfg, logger)

	p := poller.New(cfgManager, feedFetcher, boltStore, notifierMap, logger)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		for sig := range sigCh {
			switch sig {
			case syscall.SIGHUP:
				logger.Info("received SIGHUP, reloading config")
				cfgManager.Reload(configPath)
			case syscall.SIGINT, syscall.SIGTERM:
				logger.Info("received shutdown signal", "signal", sig.String())
				cancel()
				return
			}
		}
	}()

	logger.Info("upwork-tracker starting",
		"search_query", cfg.Upwork.SearchQuery,
		"graphql_url", cfg.Upwork.GraphQLURL,
		"interval", cfg.PollIntervalSeconds,
		"rules", len(cfg.Rules),
	)

	if err := p.Start(ctx); err != nil {
		if ctx.Err() != nil {
			logger.Debug("poller stopped by context", "error", err)
		} else {
			logger.Error("poller exited with error", "error", err)
		}
	}

	p.Stop()
	logger.Info("upwork-tracker stopped")
}

func buildNotifiers(cfg *config.Config, logger *slog.Logger) map[string]notifier.INotifier {
	nm := make(map[string]notifier.INotifier)

	if cfg.Notifiers.Email != nil {
		nm["email"] = notifier.NewEmailNotifier(cfg.Notifiers.Email, logger)
	}

	if cfg.Notifiers.Telegram != nil {
		nm["telegram"] = notifier.NewTelegramNotifier(cfg.Notifiers.Telegram, logger)
	}

	return nm
}
