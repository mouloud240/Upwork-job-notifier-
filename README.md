
<p align="center">
  <img src="./public/logo.png" alt="Logo Preview" width="800">
</p>



# Upwork Job Tracker


A self-hosted Go service that polls the Upwork GraphQL API for new job postings, matches them against user-defined keyword rules, and dispatches notifications to email and/or Telegram.

## Features

- **GraphQL API polling** — uses Upwork's official GraphQL API with OAuth 2.0 PKCE flow
- **Keyword matching** — case-insensitive substring matching per rule, with exclude keywords
- **Age filtering** — skip jobs older than a configurable duration (e.g. `24h`, `48h`)
- **Proposal count filtering** — skip jobs with too many existing proposals
- **Deduplication** — BoltDB-backed store ensures each job is only notified once
- **Multi-channel notifications** — email (SMTP) and Telegram Bot, configurable per rule
- **Hot-reload** — modify config and send SIGHUP; no restart needed
- **Single binary** — pure Go, no external dependencies, scratch Docker image

## Quick Start

### Prerequisites

- Go 1.22+
- An Upwork developer application (client ID + secret) with the **Read marketplace Job Postings** permission

### 1. Clone and build

```bash
git clone https://github.com/mouloud/upwork-tracker.git
cd upwork-tracker
go build -o bin/upwork-tracker ./cmd/upwork-tracker
```

### 2. Configure

Copy the sample config and fill in your credentials:

```bash
cp config.sample.yaml config.yaml
```

### 3. Authenticate with Upwork

```bash
./bin/upwork-tracker auth config.yaml
```

This opens a browser for PKCE OAuth. After authorizing, your refresh token is stored in the local database. Copy the printed `refresh_token` value into `config.yaml`.

### 4. Run

```bash
CONFIG_PATH=./config.yaml ./bin/upwork-tracker
```

### Docker

```bash
docker-compose up -d
```

The container mounts `./config.yaml:ro` and persists the database in a Docker volume.

## Configuration

See [`config.sample.yaml`](config.sample.yaml) for a fully documented example.

### `upwork` block

| Field | Required | Description |
|-------|----------|-------------|
| `client_id` | Yes | OAuth application client ID |
| `client_secret` | Yes | OAuth application client secret |
| `refresh_token` | No | Populated by `upwork-tracker auth` command |
| `search_query` | Yes | Upwork search query (e.g. `golang OR typescript`) |
| `graphql_url` | No | Defaults to `https://api.upwork.com/graphql` |

### `rules[]`

| Field | Required | Description |
|-------|----------|-------------|
| `name` | Yes | Human-readable rule name |
| `keywords` | Yes | Case-insensitive substring matches (OR logic) |
| `exclude_keywords` | No | If any match, the job is skipped |
| `max_age` | No | Skip jobs older than this Go duration (e.g. `"24h"`) |
| `max_proposals` | No | Skip jobs with more than this many proposals |
| `notifiers` | Yes | List of notifier names to dispatch to |

### `notifiers`

Each notifier is configured by name (currently `email` and `telegram`).

## Architecture

```
Upwork GraphQL API → GraphQLFetcher → Poller (interval timer)
                                        │
                          ┌─────────────┼─────────────┐
                          ▼             ▼             ▼
                       Fetcher       Matcher      Dispatcher
                          │             │             │
                          ▼             ▼             ▼
                      model.Job    []config.Rule   []notifier.INotifier
                          │             │             │
                          └─────┬───────┘      ┌──────┴──────┐
                                │              ▼             ▼
                                │        EmailNotifier  TelegramNotifier
                                ▼
                           BoltStore
                        (dedup + tokens)
```

### Package layout

```
cmd/upwork-tracker/     # Entry point, signal handlers, auth CLI
internal/
  config/                # YAML parsing, validation, atomic hot-reload
  model/                 # Shared Job struct
  store/                 # BoltDB-backed dedup + auth token persistence
  fetcher/               # GraphQL API client, OAuth token manager
  matcher/               # Keyword + age + proposal-count rule matching
  notifier/              # INotifier interface, EmailNotifier, TelegramNotifier
  poller/                # Orchestration: fetch → dedup → match → dispatch
```

## Development

```bash
make dev          # Hot-reload via air
make test         # Run all tests
make lint         # golangci-lint
make build        # Build binary
make docker-build # Build Docker image
```

## Commands

| Command | Description |
|---------|-------------|
| `upwork-tracker` | Start the polling daemon |
| `upwork-tracker auth <config.yaml>` | Run PKCE OAuth flow to obtain tokens |

## Signal Handling

| Signal | Action |
|--------|--------|
| `SIGHUP` | Reload config file without restart |
| `SIGINT` / `SIGTERM` | Graceful shutdown (in-flight ops complete within timeout) |

## License

MIT
