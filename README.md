<p align="center">
  <img src="./public/logo.png" alt="Gopher holding upwork logo" width="200">
<br></br>
</p>

<p align="center">
  <a href="https://github.com/mouloud240/Upwork-job-notifier/releases"><img src="https://img.shields.io/github/v/release/mouloud240/Upwork-job-notifier?style=flat-square" alt="GitHub release"></a>
  <a href="https://github.com/mouloud240/Upwork-job-notifier/blob/main/LICENSE"><img src="https://img.shields.io/github/license/mouloud240/Upwork-job-notifier?style=flat-square" alt="License: MIT"></a>
  <a href="https://github.com/mouloud240/Upwork-job-notifier"><img src="https://img.shields.io/github/go-mod/go-version/mouloud240/Upwork-job-notifier?style=flat-square" alt="Go version"></a>
  <a href="https://goreportcard.com/report/github.com/mouloud240/Upwork-job-notifier"><img src="https://goreportcard.com/badge/github.com/mouloud240/Upwork-job-notifier?style=flat-square" alt="Go Report Card"></a>
</p>

# Upwork Job Tracker

A self-hosted Go service that polls the Upwork GraphQL API for new job postings, matches them against your keyword rules, and dispatches notifications to email and/or Telegram — built for freelancers who want to be first to apply.

## Features

- **GraphQL API polling** — uses Upwork's official GraphQL API with OAuth 2.0 PKCE (freelancer account)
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
- An Upwork developer application (client ID + secret) registered in the [Upwork Developer Center](https://www.upwork.com/developer)
- Permission scope: **Read marketplace Job Postings**

### 1. Clone and build

```bash
git clone https://github.com/mouloud240/Upwork-job-notifier.git
cd upwork-tracker
go build -o bin/upwork-tracker ./cmd/upwork-tracker
```

### 2. Configure

```bash
cp config.sample.yaml config.yaml
```

Edit `config.yaml` and set your `client_id`, `client_secret`, and `search_query`.

### 3. Authenticate with Upwork

Uses PKCE OAuth — works with any freelancer account:

```bash
./bin/upwork-tracker auth config.yaml
```

This opens a browser for authorization. After granting access, your tokens are stored locally and the refresh token is printed. Copy it into `config.yaml`:

```yaml
upwork:
  refresh_token: "the-printed-token"
```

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
| `search_query` | Yes | Upwork search query (e.g. `golang OR typescript -senior`) |
| `graphql_url` | No | Defaults to `https://api.upwork.com/graphql` |

### `rules[]`

Each rule defines what to match and where to send it. Rules use OR logic for keywords — matching **any** keyword triggers the rule (unless an exclude keyword matches).

| Field | Required | Description |
|-------|----------|-------------|
| `name` | Yes | Human-readable rule name |
| `keywords` | Yes | Case-insensitive substring matches |
| `exclude_keywords` | No | If any match, the entire rule is skipped |
| `max_age` | No | Skip jobs older than this Go duration (e.g. `"24h"`) |
| `max_proposals` | No | Skip jobs with more than this many proposals |
| `notifiers` | Yes | List of notifier names (`email`, `telegram`, or both) |

**Example:** Send Go jobs to Telegram, React jobs to email:

```yaml
rules:
  - name: "go"
    keywords: ["go", "golang"]
    exclude_keywords: ["senior", "staff"]
    max_age: "24h"
    max_proposals: 15
    notifiers: ["telegram"]

  - name: "react"
    keywords: ["react", "nextjs", "typescript"]
    exclude_keywords: ["senior"]
    notifiers: ["email", "telegram"]
```

### `notifiers`

| Channel | Required fields |
|---------|----------------|
| `email` | `smtp_host`, `smtp_port`, `username`, `password`, `from`, `to` |
| `telegram` | `bot_token`, `chat_id` |

## Architecture

```
Upwork GraphQL API  →  GraphQLFetcher  →  Poller (interval timer)
                                              │
                           ┌──────────────────┼──────────────────┐
                           ▼                  ▼                  ▼
                       searchIDs         fetchContents       fetchActivity
                           │                  │                  │
                           ▼                  ▼                  ▼
                       job IDs[]          titles+descs      proposal counts
                           │                  │                  │
                           └──────────────────┴──────────────────┘
                                              │
                                              ▼
                                         model.Job
                                              │
                           ┌──────────────────┼──────────────────┐
                           ▼                  ▼                  ▼
                       Dedup Store      Keyword Matcher    Notifier Dispatch
                      (BoltDB jobs)    (age+proposals     (email, telegram)
                                        +keywords)
```

### Package layout

```
cmd/upwork-tracker/     # Entry point, signal handlers, auth CLI
internal/
  config/                # YAML parsing, validation, atomic hot-reload
  model/                 # Shared Job struct
  store/                 # BoltDB: job dedup + OAuth token persistence
  fetcher/               # GraphQL API client + OAuth token manager
  matcher/               # Keyword + age + proposal-count rule matching
  notifier/              # INotifier interface, EmailNotifier, TelegramNotifier
  poller/                # Orchestration: fetch → dedup → match → dispatch
```

## Development

```bash
make dev          # Hot-reload via air
make test         # Run all tests (61 tests)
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
