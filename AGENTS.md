# AGENTS.md — Upwork Job Tracker

## Project Summary

Self-hosted Go service that polls Upwork for new job postings and dispatches matched jobs to configured notification channels. Everything lives in a single Docker container with no external dependencies.

## Tech Stack & Conventions
- **Language:** Go 1.22+
- **DB:** SQLite via `modernc.org/sqlite` (pure-Go, no CGo)
- **Config:** YAML with `gopkg.in/yaml.v3`, hot-reload via SIGHUP
- **Logging:** `log/slog` (stdlib structured logging)
- **Testing:** stdlib `testing` + `testfixtures` or manual test data
- **Lint:** `golangci-lint run`
- **CI target:** `go test ./... && go vet ./...`

## Module Layout
```
cmd/upwork-tracker/main.go       # Entry point
internal/
  poller/poller.go               # Polller orchestration
  fetcher/fetcher.go             # Upwork feed client
  matcher/matcher.go             # Keyword matching
  store/store.go                 # SQLite dedup store
  notifier/notifier.go           # INotifier interface
  notifier/email.go              # SMTP implementation
  notifier/telegram.go           # Telegram Bot implementation
  config/config.go               # Config parsing, validation, hot-reload
```

## Key Design Decisions

### INotifier Interface
```go
type INotifier interface {
    Notify(ctx context.Context, job Job) error
    Name() string
}
```
- `Notify` must be idempotent and accept a context for cancellation/timeout.
- Each notifier handles its own retry logic internally (max 3 retries with backoff).
- Return `nil` after all retries exhausted to avoid blocking other notifiers.

### Dedup Strategy
- Store seen job IDs in a local SQLite table.
- On each poll cycle: fetch feed → extract IDs → query store for new IDs → insert new IDs.
- Create index on `job_id + fetched_at`.

### Config Hot-Reload
- Watch for SIGHUP.
- Re-read config file, validate, atomically swap the active config pointer under a `sync.RWMutex`.
- Poller and notifiers read from the shared config on each cycle; no need to restart goroutines.

### Testing
- All interfaces designed for testability with mock implementations.
- Use `*testing.T.TempDir()` for SQLite test databases.
- Fetcher returns an interface so tests can inject fixture data.

## Commands
```bash
# Build
go build -o bin/upwork-tracker ./cmd/upwork-tracker

# Run locally
CONFIG_PATH=./config.yaml go run ./cmd/upwork-tracker

# Run tests
go test ./...

# Lint
golangci-lint run

# Docker build
docker build -t upwork-tracker .

# Docker-Compose
docker-compose up -d
```

## Editing Rules
- No CGo — use `modernc.org/sqlite` for SQLite.
- Config must always be validatable at startup; fail fast on bad config.
- All long-running operations must accept `context.Context`.
- Log at `DEBUG` level for feed fetch + match decisions, `INFO` for notifications sent, `ERROR` for failures.
- No external HTTP calls in tests — use `net/http/httptest` for fetcher mocks.
- If any docs are needed to be writtern it shal be on `docs/` folder with markdown files.
- If any agent specific file needs to be writtern it shall be on `agents/` folder with markdown files or .json.
