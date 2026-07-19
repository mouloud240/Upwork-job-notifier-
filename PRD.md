# PRD: Upwork Job Tracker

## Overview

A self-hosted Go application that polls Upwork's RSS/API for new job postings on a configurable interval, matches them against user-defined keywords, and dispatches notifications via configurable channels (email, Telegram, etc.).

## Core Requirements

### 1. Polling Engine
- Poll Upwork's job feed at a configurable interval (default: 5 minutes, range: 2–60 minutes).
- Maintain local state using BoltDb of seen job IDs to avoid duplicate notifications.
- Deduplication key: Upwork job ID.

### 2. Keyword Matching
- Case-insensitive substring and/or regex matching against job title + description.
- Per-channel keyword lists so each notification target can have separate filters.
- Negative keywords (exclude if present).

### 3. Notification System
- **INotifier interface** with `Notify(ctx context.Context, job Job) error`.
- Implementations:
  - `EmailNotifier` — SMTP-based via config.
  - `TelegramNotifier` — bot API via config.
- Multiple notifiers can run simultaneously per keyword/rule set.
- Notification payload includes: job title, link, description snippet, posted time, matched keywords.

### 4. Configuration
- Via a single YAML/TOML config file (path set by `CONFIG_PATH` env var).
- Hot-reload on SIGHUP.
- Configurable fields:
  - `poll_interval_seconds`
  - `upwork_feed_url` (RSS or API endpoint)
  - `rules[]` — each rule contains:
    - `keywords[]` (include)
    - `exclude_keywords[]`
    - `notifiers[]` referencing named notifier configs
  - `notifiers` — named block per channel (email SMTP settings, Telegram bot token + chat ID, etc.)

### 5. Deployment
- Single statically linked Go binary.
- Dockerfile provided — multi-stage build, scratch/alpine final image.
- docker-compose.yml for easy local setup.
- No external DB required (embedded BoltDb).

## Architecture (High Level)

```
Upwork Feed → Poller (interval timer) → Fetcher → Matcher (keywords + dedup via store) → Dispatcher (runs INotifier list)
```

### Packages (Go module layout)
```
cmd/upwork-tracker/     # main entrypoint
internal/
  poller/               # interval timer, orchestration loop
  fetcher/              # Upwork RSS/HTTP fetch
  matcher/              # keyword matching + dedup
  store/                # job ID dedup store (BoltDb)
  notifier/
    notifier.go         # INotifier interface
    email.go            # EmailNotifier
    telegram.go         # TelegramNotifier
  config/               # YAML loading, SIGHUP reload
```

## Non-Functional Requirements
- Logging: structured (zerolog or slog).
- Graceful shutdown (SIGTERM/SIGINT).
- Idempotent: crashing mid-fetch should not double-notify.
- Test coverage target: ≥80% for core logic (matcher, store, notifier).

## Out of Scope (v1)
- Upwork API OAuth (use RSS or public feed only).
- Web UI / dashboard.
- SaaS/multi-tenant mode.
