# Upwork Job Tracker — Specification

## SECTION 1: SPEC

### One-line purpose

A self-hosted background service that polls Upwork for new job postings, matches them against user-defined keywords, and sends notifications via email or Telegram.

### Users and use cases

- As a freelancer, I want to be notified immediately when a job matching my skills is posted so that I can apply early.
- As a user, I want to define multiple keyword groups with different notification targets so that I can route "Go" jobs to Telegram and "Design" jobs to email.
- As a user, I want to exclude certain keywords so that I avoid irrelevant postings (e.g., "senior" if I'm junior-only).
- As a user, I want to filter out jobs posted too long ago so that I only compete for fresh listings with fewer proposals.
- As a user, I want to filter out jobs that already have too many proposals so that I don't waste time on oversaturated listings.
- As a user, I want the service to remember which jobs it already notified me about so that I don't get duplicate alerts.
- As a self-hoster, I want to configure everything in a single YAML file so that setup is repeatable across machines.
- As a self-hoster, I want to change configuration without restarting so that the service stays running while I tune filters.

### Requirements

1. The system SHALL poll an Upwork job feed at a user-configurable interval (default 5 minutes, allowed range 2–60 minutes). [ASSUMPTION: Upwork RSS feed is the data source, no OAuth required]
2. The system SHALL parse each feed response into a structured job record (ID, title, description, URL, posted time, proposal count).
3. The system SHALL persist seen job IDs locally so that jobs are only processed once. [ASSUMPTION: BoltDb is the embedded storage engine]
4. The system SHALL evaluate each new job against user-defined keyword rules AND optional time-window and proposal-count filters before notifying.
5. Each rule SHALL support an optional `max_age` field (duration string, e.g. "24h", "48h"). Jobs posted longer ago than this SHALL be skipped for that rule. [ASSUMPTION: default is no age limit — all jobs qualify regardless of posting time]
6. Each rule SHALL support an optional `max_proposals` field (integer). Jobs with a proposal count exceeding this value SHALL be skipped for that rule. [ASSUMPTION: Upwork RSS feed includes proposal count — if not, this filter logs a warning and is ignored]
7. Each rule SHALL support include keywords and exclude keywords. Matching SHALL be case-insensitive substring matching by default. [ASSUMPTION: regex support is not required in v1]
8. The system SHALL dispatch matching jobs to all notifiers listed in the matched rule.
9. Notification payload SHALL include: job title, job URL, description snippet, posted time, proposal count, and the list of matched keywords.
10. The system SHALL support email (SMTP) and Telegram Bot as notification channels in v1.
11. The system SHALL load configuration from a YAML file at startup and re-read it on SIGHUP without restarting.
12. The system SHALL support graceful shutdown on SIGTERM/SIGINT — in-flight fetch and notify operations SHALL complete or time out within a configurable grace period.
13. Notification channels SHALL be implemented behind a common interface so that adding a new channel requires no changes to the poller or matcher.
14. The service SHALL be deployable via Docker with a single command.

### Edge cases

| Situation | Expected behavior |
|---|---|
| Upwork feed is temporarily unreachable (network error, 5xx) | Log error, skip the cycle, retry on next interval. Do NOT crash. |
| Upwork feed returns 0 jobs for a cycle | Log at DEBUG level, continue normally. |
| Config file is invalid after SIGHUP reload | Log error, keep the previous valid config in place. Service continues uninterrupted. |
| A notifier is unreachable (SMTP server down, Telegram API timeout) | Log error for that notifier, do NOT block other notifiers in the same rule. Continue to next cycle. |
| BoltDb file is corrupted on startup | Log fatal error and exit. User must delete the DB file to recover. |
| Same job ID appears in two consecutive feed responses | Dedup check catches it — no duplicate notification. |
| Poll interval is set below 2 minutes or above 60 minutes | Clamp to the allowed range and log a warning. |
| Long-running notification blocks the next poll cycle | Each notification gets a context timeout; the dispatcher runs notifiers in goroutines with a shared deadline so the poll cycle completes on time. |
| Empty keyword list on a rule | Skip that rule, log a warning. |
| Job is older than `max_age` for all matching rules | Skip notification for that job. Log at DEBUG level with job ID and age. |
| Job has more proposals than `max_proposals` for all matching rules | Skip notification for that job. Log at DEBUG level with job ID and proposal count. |
| Proposal count is missing from the feed (RSS may not include it) | Log a warning on first occurrence, skip the `max_proposals` filter for that job (treat as passing). |
| `max_age` is set to an invalid duration string in config | Log error at startup, fail validation. |

### Acceptance criteria

```
Given a configured Upwork job tracker
When the service starts
Then it reads the config file, initializes the store, and begins polling

Given a new job in the feed matching at least one include keyword with no exclude keyword matched
When a poll cycle completes
Then a notification is sent to every notifier listed in the matched rule

Given a job ID that was already processed in a previous cycle
When the feed returns that job ID again
Then no notification is sent

Given a job that matches an exclude keyword
When a poll cycle evaluates that job
Then no notification is sent, even if include keywords also match

Given a job posted 48 hours ago and a rule with max_age: 24h
When a poll cycle evaluates that job against the rule
Then no notification is sent because the job exceeds the age limit

Given a job with 15 proposals and a rule with max_proposals: 10
When a poll cycle evaluates that job against the rule
Then no notification is sent because the proposal count exceeds the limit

Given a job with missing proposal count and a rule with max_proposals
When a poll cycle evaluates that job
Then the max_proposals filter is skipped for that job and the job passes through to keyword matching

Given a valid SIGHUP signal
When the service receives it
Then the config is reloaded and the new interval/rules take effect on the next cycle

Given a malformed config file on SIGHUP
When the service attempts to reload it
Then the previous valid config is preserved and an error is logged

Given a SIGTERM signal
When the service receives it
Then in-flight operations are given up to 10 seconds to complete, then the process exits

Given the SMTP server is unreachable during email notification
When the notifier attempts to send
Then the error is logged, and the error is NOT propagated to block other notifiers
```

---

## SECTION 2: PLAN

### Stack and architecture

**Language:** Go 1.22+
**Embedded DB:** `go.etcd.io/bbolt` (pure-Go BoltDB, no CGo)
**Config:** `gopkg.in/yaml.v3`
**Logging:** `log/slog` (stdlib)
**Feed parsing:** `encoding/xml` (stdlib) for RSS, `net/http` for fetching

The service runs a single main goroutine that owns the poll ticker. Each tick triggers a sequential pipeline: fetch → parse → dedup-check → keyword-match → dispatch. Dispatch fans out to all matched notifiers concurrently with a shared context timeout.

```
main goroutine
  │
  ├─ ticker (configurable interval)
  │    └─ fetchFeed() → parseFeed() → filterNew() → matchKeywords() → dispatch()
  │
  ├─ SIGHUP handler → re-read config, atomically swap config pointer
  │
  └─ SIGTERM/SIGINT handler → stop ticker, wait for in-flight, exit
```

### Data model changes

**BoltDb schema (single bucket: `jobs`):**

```
Bucket: "jobs"
  Key:   jobID (string)          — e.g. "~01abc123"
  Value: JSON-encoded job record
  ─────────────────────────────────
  TTL:   none (keep forever for dedup)
```

**In-memory Job struct:**
```go
type Job struct {
    ID             string
    Title          string
    Description    string
    URL            string
    PostedAt       time.Time
    ProposalCount  int          // -1 if unknown/missing from feed
    MatchedKeywords []string    // populated after matching, used in notification
}
```

**In-memory Config struct:**
```go
type Config struct {
    PollIntervalSeconds int         `yaml:"poll_interval_seconds"`
    FeedURL             string      `yaml:"feed_url"`
    Rules               []Rule      `yaml:"rules"`
    Notifiers           Notifiers   `yaml:"notifiers"`  // email, telegram sub-structs
}

type Rule struct {
    Name            string   `yaml:"name"`
    Keywords        []string `yaml:"keywords"`
    ExcludeKeywords []string `yaml:"exclude_keywords"`
    MaxAge          string   `yaml:"max_age"`       // e.g. "24h", "48h" — empty means no limit
    MaxProposals    *int     `yaml:"max_proposals"` // nil means no limit
    NotifierNames   []string `yaml:"notifiers"`
}
```

### API contracts

This is a CLI daemon — there is no HTTP API. Contracts are between internal packages.

**Store interface:**
```go
type Store interface {
    IsNew(ctx context.Context, jobID string) (bool, error)
    MarkProcessed(ctx context.Context, jobID string, job Job) error
    Close() error
}
```

**Fetcher interface:**
```go
type Fetcher interface {
    Fetch(ctx context.Context) ([]Job, error)
}
```

**Matcher:**
```go
func Match(job Job, rules []Rule, now time.Time) []Rule
```
- Takes a job and all rules, returns the subset of rules the job matches.
- Pipeline per rule: age check → proposal count check → keyword check.
- Age check: if rule has `max_age`, parse it as a duration. Skip rule if `now - job.PostedAt > max_age`.
- Proposal count check: if rule has `max_proposals` and job.ProposalCount >= 0, skip rule if `job.ProposalCount > max_proposals`. If job.ProposalCount is -1 (unknown), skip the proposal filter and continue.
- Keyword check: case-insensitive substring match on job title + description. A rule matches if at least one include keyword matches AND no exclude keyword matches.

**INotifier interface:**
```go
type INotifier interface {
    Notify(ctx context.Context, job Job) error
    Name() string
}
```

**Dispatcher:**
```go
func Dispatch(ctx context.Context, job Job, notifiers []INotifier)
```
- Calls `notify` on each notifier in a goroutine with a 30-second timeout.
- Logs errors per-notifier; never blocks the poll cycle.

### Patterns to follow

[ASSUMPTION: standard Go project layout with `cmd/` and `internal/`. No DI framework — constructors and explicit wiring in `main.go`.]

- All interfaces return errors — callers log and continue.
- Store is injected via interface, not a global.
- Config is read once at startup and swapped via `atomic.Pointer[Config]` on SIGHUP.
- Context carries cancellation from SIGTERM into all long-running operations.

### Testing strategy

| Layer | Type | Tooling | Coverage target |
|---|---|---|---|
| Matcher | Unit | stdlib `testing` | 100% of match logic |
| Store | Integration (with real BoltDB file in temp dir) | `testing.T.TempDir()` | 100% of IsNew/MarkProcessed |
| Notifier (email) | Unit (mock SMTP server) | `net/http/httptest`-like for SMTP, or interface mock | Core send logic |
| Notifier (telegram) | Unit (mock HTTP) | `httptest.NewServer` | Core send logic |
| Poller | Integration (mock fetcher + mock store) | `testing` | Orchestration + error paths |
| Config | Unit | `testing` | Parse valid/invalid YAML, SIGHUP atomic swap |

No external HTTP calls in tests. Use `httptest.NewServer` for Telegram mock and for Upwork feed mock.

### Security and performance constraints

[ASSUMPTION: no TLS/mTLS between components since everything runs in-process or loopback.]
- Telegram bot token stored in config file — config file permissions should be 600. A warning is logged if permissions are too open.
- SMTP password stored in config file — same permission warning.
- No rate limiting needed for a single-user self-hosted instance.
- Poll interval minimum enforced at 2 seconds to avoid hammering Upwork's feed.
- One poll cycle must not overlap with the next — if a cycle takes longer than the interval, the next tick is skipped (using `ticker.Reset` or a non-blocking select pattern).

---

## SECTION 3: TASKS

## Task 1: Project scaffolding and Config package

**What to build:** Initialize the Go module, create the directory layout, implement the Config package that reads a YAML file and validates it. No service logic yet.

**Files likely affected:**
- `go.mod` (create)
- `cmd/upwork-tracker/main.go` (create — minimal: read config, log it, exit)
- `internal/config/config.go` (create)
- `internal/config/config_test.go` (create)
- `config.sample.yaml` (create)

**Acceptance criteria:**
1. Running `go run ./cmd/upwork-tracker` with a valid `CONFIG_PATH` logs the parsed config and exits cleanly.
2. Running with a missing or invalid config file prints a clear error and exits with non-zero code.
3. Fields are validated: `poll_interval_seconds` defaults to 300, clamps to 2–3600 range; `feed_url` must not be empty; `rules` must have at least one keyword; `max_age` if set must be a valid Go duration string (e.g. "24h", "48h"); `max_proposals` if set must be a positive integer; email notifier requires `smtp_host`, `smtp_port`, `username`, `password`, `from`, `to`; telegram notifier requires `bot_token` and `chat_id`.
4. SIGHUP handling: sending SIGHUP causes a re-read; invalid config on reload logs error and keeps old config; the active config pointer is swapped atomically.

**Dependencies:** none

---

## Task 2: Store package (BoltDb dedup)

**What to build:** Implement the `Store` interface backed by BoltDB. Persists seen job IDs so duplicates are not notified. Table/bucket: `seen_jobs` with key `jobID` and value JSON (job record). Provide `IsNew` and `MarkProcessed`.

**Files likely affected:**
- `internal/store/store.go` (create)
- `internal/store/store_test.go` (create)

**Acceptance criteria:**
1. `IsNew(ctx, "id1")` returns `true` before any `MarkProcessed` call.
2. After `MarkProcessed(ctx, "id1", job)`, `IsNew(ctx, "id1")` returns `false`.
3. After closing the store, a new store instance on the same file path still has the same data.
4. Concurrent `IsNew`/`MarkProcessed` calls do not corrupt the database.
5. An invalid path returns a clear error at construction time.

**Dependencies:** Task 1 (Go module exists)

---

## Task 3: Fetcher package (Upwork feed client)

**What to build:** Fetch and parse Upwork's RSS feed. The Fetcher interface has a single `Fetch(ctx) ([]Job, error)` method. The production implementation fetches the RSS XML and parses it. Return a `Job` struct with ID, title, description, URL, posted time, and proposal count. [ASSUMPTION: Upwork RSS may not include proposal count — if the field is absent from the feed XML, set `ProposalCount` to -1 to signal "unknown".]

**Files likely affected:**
- `internal/fetcher/fetcher.go` (create)
- `internal/fetcher/fetcher_test.go` (create)
- `internal/fetcher/testdata/feed.xml` (create — fixture)

**Acceptance criteria:**
1. `Fetch` returns parsed jobs from a valid RSS feed.
2. `Fetch` returns error on network failure or non-200 status.
3. `Fetch` returns error on malformed XML.
4. Job fields are correctly populated (ID from `<guid>`, title from `<title>`, posted time from `<pubDate>`, URL from `<link>`).
5. If proposal count is present in the feed (e.g. `<upwork:proposals>`), it is parsed into `ProposalCount`. If absent, `ProposalCount` is set to -1.
6. A fixture XML file is used in tests — no real network calls.

**Dependencies:** Task 1 (Go module exists)

---

## Task 4: Matcher package (keyword matching)

**What to build:** Given a `Job` and a list of `Rule`s, return which rules the job matches. Matching is case-insensitive substring against job title + description concatenated. A rule matches if at least one include keyword is present AND no exclude keyword is present.

**Files likely affected:**
- `internal/matcher/matcher.go` (create)
- `internal/matcher/matcher_test.go` (create)

**Acceptance criteria:**
1. Job with title "Looking for Go Developer" matches rule with keywords `["go"]`.
2. Case-insensitive: "Go", "GO", "go" all match the same.
3. Exclude keyword wins: job "Senior Go Developer" with rule `keywords: ["go"], exclude_keywords: ["senior"]` returns no match.
4. Multiple include keywords: job with "Golang React" matches rule `["golang", "react"]` (logical OR per rule — any one keyword is enough).
5. Empty keyword list on a rule returns empty (rule is skipped).
6. Edge: description-only match (keyword not in title but present in description).
7. Job posted 48h ago with rule `max_age: "24h"` returns no match (age exceeds limit).
8. Job posted 12h ago with same rule returns a match (age within limit).
9. Job with 20 proposals and rule `max_proposals: 15` returns no match.
10. Job with 5 proposals and same rule returns a match.
11. Job with `ProposalCount: -1` (unknown) passes the max_proposals filter and proceeds to keyword matching.
12. `max_age: ""` (empty) means no age limit — all jobs pass this filter.

**Dependencies:** Task 1 (Job struct is defined)

---

## Task 5: Notifier package — Interface + Email implementation

**What to build:** Define the `INotifier` interface. Implement `EmailNotifier` that sends via SMTP. Implement retry logic (up to 3 attempts with backoff). Use `net/smtp` from stdlib.

**Files likely affected:**
- `internal/notifier/notifier.go` (create — interface definition)
- `internal/notifier/email.go` (create)
- `internal/notifier/email_test.go` (create)

**Acceptance criteria:**
1. `EmailNotifier.Notify(ctx, job)` connects to the configured SMTP server and sends an email with job details.
2. If SMTP is unreachable, retry up to 3 times with exponential backoff (100ms, 200ms, 400ms).
3. If all retries fail, return nil (error is already logged internally).
4. The email body includes title, URL, description snippet, posted time, and matched keywords.
5. Tests use a local SMTP server mock (e.g., `github.com/gomail` or a raw TCP listener) — no real SMTP.
6. `Name()` returns `"email"`.

**Dependencies:** Task 1, Task 4 (Job struct)

---

## Task 6: Notifier package — Telegram implementation

**What to build:** Implement `TelegramNotifier` that sends messages via the Telegram Bot API. Retry logic identical to email notifier.

**Files likely affected:**
- `internal/notifier/telegram.go` (create)
- `internal/notifier/telegram_test.go` (create)

**Acceptance criteria:**
1. `TelegramNotifier.Notify(ctx, job)` sends a message to the configured chat ID via `https://api.telegram.org/bot<token>/sendMessage`.
2. Message includes title, URL, description snippet, posted time, matched keywords.
3. Retry 3 times with backoff on network failure or 5xx response.
4. Non-retryable errors (4xx) are logged and NOT retried.
5. Tests use `httptest.NewServer` to mock Telegram API.
6. `Name()` returns `"telegram"`.

**Dependencies:** Task 1, Task 4 (Job struct)

---

## Task 7: Poller package — orchestration loop

**What to build:** The central loop. A `Poller` struct that receives a `Fetcher`, `Store`, `Matcher`, and a `[]INotifier`. On each tick: fetch → dedup → match → dispatch. Dispatch runs notifiers concurrently with a shared timeout. Handles graceful shutdown.

**Files likely affected:**
- `internal/poller/poller.go` (create)
- `internal/poller/poller_test.go` (create)

**Acceptance criteria:**
1. Given a mock fetcher returning 3 jobs (2 new, 1 seen), only the 2 new ones are evaluated and dispatched.
2. If a notifier returns an error, other notifiers for the same job still run.
3. If the fetch itself fails, the cycle is skipped after logging.
4. Poller reads the interval from config at the start of each cycle (to pick up hot-reloaded value).
5. `Stop()` cancels the current in-flight cycle and prevents the next tick from starting.
6. A single cycle that exceeds the poll interval does not overlap with itself (tick is skipped).
7. Poller passes the current time (`time.Now()`) to the Matcher so age-based filtering is correct.

**Dependencies:** Task 2 (Store), Task 3 (Fetcher), Task 4 (Matcher), Task 5/6 (Notifier)

---

## Task 8: Main entry point — wiring everything together

**What to build:** Wire up all packages in `main.go`. Parse config, create store, create fetcher, create notifiers from config, start poller, set up SIGHUP and SIGTERM handlers, block until shutdown.

**Files likely affected:**
- `cmd/upwork-tracker/main.go` (rewrite from Task 1 scaffolding)
- `config.sample.yaml` (finalize with all fields)
- `Dockerfile` (create)
- `.dockerignore` (create)
- `docker-compose.yml` (create)

**Acceptance criteria:**
1. `go run ./cmd/upwork-tracker` starts polling and logs each cycle.
2. SIGHUP reloads config without restart.
3. SIGTERM/SIGINT shuts down gracefully within 10 seconds.
4. Dockerfile produces a <20MB static binary in a scratch image.
5. `docker-compose up` starts the service with a sample config.
6. A sample `config.sample.yaml` is checked into the repo with all fields documented.

**Dependencies:** All previous tasks

---

### Review checkpoint

Before handing these tasks to a coding agent, review the Assumptions below (especially the BoltDB choice and the OR-within-rule matching) and verify the YAML config shape matches your preferences.

---

## Assumptions to review

1. **BoltDB is the embedded storage engine** — Impact: HIGH
   Correct this if: you prefer SQLite, which allows richer queries and a more familiar data model.

2. **Upwork RSS feed is the data source (no OAuth)** — Impact: HIGH
   Correct this if: you want to use Upwork's GraphQL API, which requires OAuth token management.

3. **Keyword matching is OR within a rule (any one keyword triggers a match)** — Impact: HIGH
   Correct this if: you want AND semantics (all keywords must match) or want to make it configurable per rule.

4. **Regex matching not required in v1** — Impact: MEDIUM
   Correct this if: substring matching is too noisy and you need pattern matching from day one.

5. **No HTTP API, no web UI** — Impact: MEDIUM
   Correct this if: you want a health-check endpoint or a web dashboard in the same release.

6. **SMTP password and Telegram token stored in config file with a permission warning** — Impact: MEDIUM
   Correct this if: you want environment variable substitution in the config, or a secrets file.

7. **One poll cycle must finish before the next starts (no overlap)** — Impact: LOW
   Correct this if: you want overlapping cycles for faster catch-up after downtime.

8. **Upwork RSS feed does not include proposal count** — Impact: MEDIUM
   Correct this if: you know a specific RSS namespace or API field that exposes proposal counts reliably.

9. **max_age uses Go duration strings (e.g. "24h", "48h")** — Impact: LOW
   Correct this if: you prefer a different format like ISO 8601 duration or plain hours integer.
