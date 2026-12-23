# PLAN.md: improvmx-log

A small Go service that copies ImprovMX email logs into SQLite on a schedule. ImprovMX keeps logs for only a short period (7 days on this account); this service accumulates them for long-term storage and querying. A web UI and JSON API (gin + Tailwind) will come later.

| | |
|---|---|
| Repo / Go module | `github.com/rm-hull/improvmx-log` |
| Binary / image | `improvmx-log` / `ghcr.io/rm-hull/improvmx-log` |
| Go | `1.27` |
| Layout reference | `github.com/rm-hull/cf-tunnel-sync` (root `main.go`, `cmd/`, `internal/`) |
| DB reference | `github.com/map-services/street-manager-relay/blob/main/internal/db.go` |

---

## 0. How the implementing agent must work

1. **One step (§10) = one pull request**, branch `step/Sn-<slug>`, Conventional Commits. Do not start step N+1 until step N's gate passes.
2. **Test-first.** Write the step's tests with minimal compiling stubs, run them, and paste the failing output into the PR (**RED**: assertion failures, not compile errors or panics). Then implement (**GREEN**). Never weaken or skip a test to get green.
3. **Gates.** `AUTO`: run it and show it passing. `HUMAN`: needs the owner's credentials or host. List the exact commands, then stop and wait. Never fake one.
4. **Library APIs.** Add with `go get <module>@latest`, then check the real API with `go doc`. If it differs from this plan, adapt and add one line to `docs/DECISIONS.md`.
5. **No scope creep.** Ideas go in `docs/FUTURE.md`.
6. **No secrets or personal data** in the repo, tests or fixtures (use `example.com`).

---

## 1. Goals / non-goals

**Goals:** scheduled incremental fetch; idempotent storage; `/healthz` and `/metrics`; structured JSON logs; Docker image with the database on a volume.

**Non-goals (for now):** search UI, query endpoints, authentication, retention or deletion, ImprovMX webhooks, any ImprovMX write operation.

---

## 2. Stack (decided)

| Concern | Choice |
|---|---|
| CLI | `github.com/spf13/cobra` |
| Config | env vars via `github.com/caarlos0/env/v11`; `github.com/joho/godotenv` for local `.env` |
| HTTP | `github.com/gin-gonic/gin`, `gin.New()` in release mode, `gin.Recovery()` |
| Request logs | `github.com/samber/slog-gin` |
| Health | `github.com/tavsec/gin-healthcheck` with its SQL check |
| Metrics | `github.com/prometheus/client_golang` + `github.com/Depado/ginprom` |
| Scheduler | `github.com/robfig/cron/v3` |
| HTTP client | `github.com/hashicorp/go-retryablehttp` |
| Rate limiting | `golang.org/x/time/rate` |
| SQLite | `modernc.org/sqlite` (pure Go: release builds use `CGO_ENABLED=0`, with easy multi-arch) |
| Migrations | `github.com/pressly/goose/v3`, SQL files embedded |
| Errors | `github.com/cockroachdb/errors` |
| Logging | stdlib `log/slog` JSON handler |
| Diagnostics | `github.com/rm-hull/godx` (`godx.Diagnostics(logger)`) |
| Styling | Tailwind CSS v4, set up as in cf-tunnel-sync (pinned `npx @tailwindcss/cli`, compiled CSS committed and embedded) |
| Tests | stdlib `testing`, `testify`, `net/http/httptest` |
| Lint | `golangci-lint` v2, copy cf-tunnel-sync's `.golangci.yml` |

---

## 3. Configuration (environment only)

| Env | Default | Notes |
|---|---|---|
| `IMPROVMX_API_KEY` | required | never logged |
| `IMPROVMX_DOMAINS` | required | CSV list, e.g. `example.com,example.org`; each is synced on every run |
| `IMPROVMX_BASE_URL` | `https://api.improvmx.com/v4` | overridden in tests |
| `IMPROVMX_REQUESTS_PER_MINUTE` | `25` | free accounts allow 30 |
| `DB_PATH` | `./data/improvmx-log.db` | image sets `/data/improvmx-log.db` |
| `SYNC_SCHEDULE` | `*/15 * * * *` | 5-field cron |
| `SYNC_OVERLAP` | `120h` | subtracted from `last_fetched`; re-fetches 5 days to pick up late events |
| `LISTEN_ADDR` | `:8080` | |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |

Validate at startup and report all errors together. Trim, lowercase and de-duplicate domains, and drop empty entries. Reject a non-positive rate or negative overlap. Only `run` and `sync` require the API key and domains; `healthcheck` and `version` must work without them.

---

## 4. ImprovMX API contract (v4)

Docs: https://improvmx.com/api/#list-email-logs

- `GET {base}/domains/{domain}/logs`
- HTTP basic auth: username `api`, password = API key.
- Query: `limit=200`, `order=created_asc`, `after=<RFC3339 UTC>` (omit on first run), `cursor=<next_cursor>` (pages 2+). Keep `limit`, `order` and `after` on every page.
- Stop when `next_cursor` is `null` or empty. Fail if it repeats the previous cursor (loop guard).
- `429` carries `Retry-After`. Retry `429` and `5xx` (max 5 retries); never retry `400`, `401`, `403`. Any non-200 after retries is an error that includes the status and the body's `message`.
- Per-request timeout 30s. Honour context cancellation, including while waiting on the rate limiter.
- `forward` can be `null`; any `name` can be `null`. Ignore unknown JSON fields.

See Appendix A for the response shape.

---

## 5. Architecture

```
main.go                    # version/commit ldflags, cobra root, AddCommand(...)
cmd/
  run.go                   # daemon: scheduler + HTTP server
  sync.go                  # one-shot sync
  healthcheck.go
  version.go
internal/
  config/                  # env parsing and validation
  logx/                    # slog JSON setup
  improvmx/                # API client and response types
  db.go                    # package internal: Repository
  migrations/00001_init.sql
  migrations/00002_logs_surrogate_pk.sql
  sync/                    # fetch-and-store service
  metrics/                 # collectors on an injected *prometheus.Registry
  web/                     # server.go, templates/, static/, assets/tailwind.css
testdata/api/              # JSON fixtures
tools/tailwind.version
docs/PLAN.md, DECISIONS.md, FUTURE.md
```

Also: `Makefile`, `Dockerfile`, `Dockerfile.goreleaser`, `.goreleaser.yaml`, `docker-compose.yaml`, `.dockerignore`, `.editorconfig`, `.gitignore`, `package.json`, `AGENTS.md`, `.github/{dependabot.yml,workflows/{build,release}.yml}`. Model each on cf-tunnel-sync.

`sync` depends on two small interfaces it defines itself (`LogFetcher`, `Store`), and takes an injected `now func() time.Time`.

---

## 6. Data model

`internal/migrations/00001_init.sql` has already been applied and must not be edited. Add `internal/migrations/00002_logs_surrogate_pk.sql` to migrate existing databases to the schema below. The migration must preserve all existing log, event, and settings data and retain each event's parent association. This is the final schema after the new migration:

```sql
CREATE TABLE logs (
    pk              INTEGER PRIMARY KEY AUTOINCREMENT,
    id              TEXT NOT NULL UNIQUE, -- the API's log id
    domain          TEXT NOT NULL,  -- from IMPROVMX_DOMAINS, not the API response
    created_at      TEXT NOT NULL,
    hostname        TEXT,
    message_id      TEXT,
    subject         TEXT,
    transport       TEXT,
    forward_email   TEXT,
    forward_name    TEXT,
    recipient_email TEXT,
    recipient_name  TEXT,
    sender_email    TEXT,
    sender_name     TEXT
);
CREATE INDEX idx_logs_domain_created_at ON logs(domain, created_at);
CREATE INDEX idx_logs_created_at ON logs(created_at);

CREATE TABLE events (
    pk         INTEGER PRIMARY KEY AUTOINCREMENT,
    log_id     INTEGER NOT NULL REFERENCES logs(pk) ON DELETE CASCADE,
    id         TEXT NOT NULL,   -- the API's event id; unique only within a log
    code       INTEGER,
    created_at TEXT NOT NULL,
    local      TEXT,
    message    TEXT,
    server     TEXT,
    status     TEXT,
    UNIQUE (log_id, id)
);

CREATE TABLE settings (
    domain       TEXT PRIMARY KEY,
    last_fetched TEXT NOT NULL
);
```

- `logs.pk` is the internal auto-incrementing primary key; `logs.id` is the ImprovMX log id and remains unique.
- `events.log_id` references `logs.pk`, not the API id. The repository must resolve the parent `pk` for both newly inserted logs and logs that already exist.
- `domain` is the domain whose endpoint returned the log. It is stored on each row (no separate `domains` table) and is the only column not taken from the response. Do not derive it from email addresses.
- Timestamps are stored as UTC RFC3339 (`2006-01-02T15:04:05Z`) so they sort as text.
- `UNIQUE (log_id, id)` is essential: the overlap window re-fetches logs, and without it events would be duplicated.
- `settings` has one row per domain, created on that domain's first successful sync. No row means never fetched. Rows for domains removed from the config are left alone.
- Never edit an applied migration; add a new one. The new migration must also preserve the existing indexes and cascade-delete behavior.

**Repository** (`internal/db.go`):

```go
NewRepository(ctx, path) (*Repository, error) // mkdir parent, open, pragmas, migrate
InsertLogs(ctx, domain string, batch []improvmx.Log) (logs, events int64, err error) // one transaction
LastFetched(ctx, domain string) (*time.Time, error)       // nil if never
SetLastFetched(ctx, domain string, t time.Time) error     // upsert
DB() *sql.DB                                  // for the health check
Close() error
```

- Driver name `sqlite` (goose dialect `sqlite3`). DSN options: `?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(1)&_txlock=immediate`. The DB reference uses `mattn` DSN syntax; do not copy it.
- `InsertLogs`: prepared statements inside one transaction, `INSERT ... ON CONFLICT DO NOTHING` for both tables (not `INSERT OR IGNORE`, which hides other constraint errors). Use `INSERT ... RETURNING pk` to get the key for a new log; when a duplicate API `id` returns no row, select the existing `pk`. Use the key for event inserts; count new logs from returned rows and events from `RowsAffected`. Roll back on any error.
- **Insert events even when the parent log already exists**, so newly arrived events on a known log are captured. Existing rows are never updated.

---

## 7. Sync behaviour

```
1  for each domain in IMPROVMX_DOMAINS, one after another:
2      started := now().UTC()
3      last := repo.LastFetched(domain)
4      after := nil if last == nil or --full, else last - SYNC_OVERLAP
5      for each page (follow next_cursor):
6          repo.InsertLogs(domain, page)      // one transaction per page
7      if all pages succeeded: repo.SetLastFetched(domain, started)
8      record metrics; log one summary line for the domain
```

- `last_fetched` is the **start** time of that domain's fetch, so mail arriving during it is not skipped.
- All domains share one rate limiter.
- A failing domain is logged with its name and does not stop the others. Only its own `last_fetched` stays unchanged. The run as a whole returns an error. Committed pages stay; re-fetching them is harmless.
- A newly added domain has no row, so it is backfilled automatically.
- Each run has a context timeout of 10 minutes.
- Under `run`: one sync immediately at startup, then per `SYNC_SCHEDULE`. Runs never overlap: wrap one job with `cron.Recover` and `cron.SkipIfStillRunning`, and use that same wrapped job for the startup run.
- A sync failure never stops the process.
- Shutdown on `SIGINT`/`SIGTERM`: cancel the sync context, wait for jobs (including the startup run), shut down HTTP (10s), close the database.

---

## 8. CLI

```
improvmx-log run                 # scheduler + HTTP server (image default)
improvmx-log sync [--full]       # one run then exit; --full ignores last_fetched
improvmx-log healthcheck         # GET /healthz on LISTEN_ADDR; exit 0/1
improvmx-log version
```

Commands use `RunE` and return errors; set `SilenceUsage: true`; `main` exits 1 on error. Load `.env` if present (it never overrides real env vars).

---

## 9. HTTP, metrics, logging

| Route | Behaviour |
|---|---|
| `GET /healthz` | 200 if the database pings, else 503. API failures do **not** affect it |
| `GET /metrics` | Prometheus |
| `GET /` | placeholder page: name and version, styled with Tailwind, no data |
| `GET /static/app.css` | embedded compiled CSS |

Register an empty `/api/v1` route group for later. The placeholder page must not show log data, since there is no authentication.

**Metrics** (plus Go, process and ginprom HTTP metrics, all on one injected registry):

- `improvmx_sync_runs_total{result="success|error"}`
- `improvmx_sync_duration_seconds` (histogram)
- `improvmx_sync_last_success_timestamp_seconds{domain}` (gauge; initialise at startup from `last_fetched` for each configured domain)
- `improvmx_logs_inserted_total{domain}`, `improvmx_events_inserted_total{domain}`
- `improvmx_domain_sync_errors_total{domain}`
- `improvmx_api_requests_total{code}` (counts every attempt, including retries)

**Logging:** `slog.NewJSONHandler(os.Stdout)`, set as default; also route gin, cron, goose and retryablehttp logs through it, so that no plain-text lines appear. Skip `/healthz` and `/metrics` in request logs. Summary line: `msg="sync done"` once per domain, with `domain`, `pages`, `fetched`, `logs_inserted`, `events_inserted`, `after`, `duration_ms`. Never log the API key, the `Authorization` header, email addresses or subjects.

---

## 10. Implementation steps

Every step ends with `make ci` green (`gofumpt`, `go vet`, `golangci-lint run`, `go test -race ./...`, and `css-check` from S6). The race detector needs CGO, so do not set `CGO_ENABLED=0` for tests.

The GitHub Actions `build.yml` follows the CI structure used by `cf-tunnel-sync`, adapted to this repository: set up the Go and Node toolchains, install locked npm dependencies with `npm ci`, check module downloads and tidy state, install Go tools, run formatting, vet, lint, race-enabled tests with coverage and JUnit reporting, upload test artifacts and best-effort coverage, and verify generated CSS. Keep the workflow's formatter and CSS commands consistent with `make fmt` and `make css-check`; pin workflow actions in `.github/workflows/actions.lock`.

The GitHub Actions `release.yml` follows `cf-tunnel-sync`'s release process: manual dispatch, serialized runs, a `svu`-selected next version tag pushed by the workflow, and GoReleaser only when a release is needed. Match its GitHub release/prerelease and changelog behavior, GHCR version and `latest` tags, and Docker metadata, adapting project-specific names and descriptions; pin all actions in `.github/workflows/actions.lock`.

### S1: Scaffold
- **Tests:** `version` prints version and commit; unknown command errors; config defaults, required values, domain trimming, all errors reported together; logger emits JSON and respects `LOG_LEVEL`.
- **Build:** `go.mod`, layout, `Makefile` (`build test lint fmt vet ci tools clean`), lint config, `build.yml`, `AGENTS.md`, `main.go`, `cmd/version.go`, `internal/config`, `internal/logx`.
- **Gate (AUTO):** `make ci`.

### S2: Repository
- **Tests** (temp-dir database): creates file, parent directory and tables; reopening keeps data; `LastFetched` is nil for an unknown domain, then round-trips; setting it again updates the row; domains do not affect each other; nested fields map to flat columns; `domain` is stored on each log; null `forward` and names become SQL NULL; inserting a batch twice adds nothing; a new event on an existing log is added; the same event id under two logs is kept twice; a failing batch rolls back entirely; foreign keys are enforced.
- **Build:** migration, `internal/db.go`, `internal/improvmx` types.
- **Gate (AUTO):** `make ci`.

### S3: API client
- **Tests** (`httptest` + fixtures): path, auth and query parameters; `after` omitted when nil; pagination follows `next_cursor` and keeps the other parameters; repeated cursor errors; `429` with `Retry-After` is retried; `401` is not; error message surfaced; context cancel aborts; attempts are counted; the key never appears in errors or logs.
- **Build:** `internal/improvmx` client; expose pages via a callback or `iter.Seq2` so storage happens per page.
- **Gate (AUTO):** `make ci`.

### S4: Sync service and `sync` command
- **Tests** (fake fetcher, real temp database, fixed clock): a domain's first run sends no `after`; next run sends that domain's `last_fetched - overlap`; a newly added domain sends no `after` while others stay incremental; `--full` sends none; success stores the domain's start time; a mid-pagination failure leaves only that domain's `last_fetched` unchanged and keeps committed pages; every configured domain is fetched and its logs are stored under that domain; other domains still run after one fails; rerunning is idempotent.
- **Build:** `internal/sync`, `cmd/sync.go`.
- **Gate (AUTO):** `make ci`.
- **Gate (HUMAN):** with a real key, `go run . sync` inserts rows; `settings` has a row per domain; a second run inserts no duplicates; compare the row count with the ImprovMX dashboard.

### S5: Surrogate log primary key migration
- **Tests** (temporary database initialized with the existing `00001` schema and representative logs, events, and settings): migration preserves all values and event-to-log associations; new `logs.pk` values are generated; `logs.id` remains unique; `events.log_id` references `logs.pk`; foreign keys and cascade deletes work; repeated sync inserts no duplicates and new events for existing logs are stored.
- **Build:** add `internal/migrations/00002_logs_surrogate_pk.sql`; update `internal/db.go` and repository tests to use `logs.pk` for event references, obtaining new keys with `RETURNING pk` and looking up only on duplicate log IDs.
- **Gate (AUTO):** `make ci`.
- **Gate (HUMAN):** stop the service, back up the existing database, run the migration via `go run . sync`, and verify integrity, foreign keys, schema, and preserved records. Commands (run from the project directory; the missing-row checks must return zero):
  ```sh
  db="${DB_PATH:-./data/improvmx-log.db}"
  backup="${db}.pre-surrogate-pk.$(date +%Y%m%d%H%M%S)"
  sqlite3 "$db" ".backup '$backup'"
  go run . sync
  sqlite3 "$db" "ATTACH DATABASE '$backup' AS snapshot_db;
  PRAGMA integrity_check; PRAGMA foreign_key_check;
  PRAGMA table_info(logs); PRAGMA foreign_key_list(events);
  SELECT count(*) AS missing_logs FROM snapshot_db.logs original LEFT JOIN main.logs migrated ON migrated.id = original.id WHERE migrated.pk IS NULL;
  SELECT count(*) AS missing_events FROM snapshot_db.events original JOIN snapshot_db.logs original_log ON original.log_id = original_log.id LEFT JOIN main.logs migrated_log ON migrated_log.id = original_log.id LEFT JOIN main.events migrated_event ON migrated_event.log_id = migrated_log.pk AND migrated_event.id = original.id WHERE migrated_event.pk IS NULL;
  SELECT count(*) AS missing_settings FROM snapshot_db.settings original LEFT JOIN main.settings migrated ON migrated.domain = original.domain AND migrated.last_fetched = original.last_fetched WHERE migrated.domain IS NULL;"
  ```

### S6: Daemon, health and metrics
- **Tests:** `/healthz` 200, and 503 with the database closed; `/metrics` exposes every metric in §9; a sync updates them; overlapping triggers are skipped; cancelling the context shuts down cleanly; `healthcheck` exit codes.
- **Build:** `internal/metrics`, `internal/web/server.go`, `cmd/run.go`, `cmd/healthcheck.go`.
- **Gate (AUTO):** `make ci`.

### S7: Gin UI foundation and Tailwind
- **Tests:** `/` returns 200 HTML and contains no log data; the CSS is served.
- **Build:** template, `assets/tailwind.css`, committed `static/app.css`, `package.json`, `tools/tailwind.version`, `make css css-check`.
- **Gate (AUTO):** `make ci`.

### S8: Packaging and release
- **Build:**
  - `Dockerfile`: multi-stage, `golang:1.27` to `gcr.io/distroless/static:nonroot`, `CGO_ENABLED=0`, version ldflags, `WORKDIR /app`, `ENV DB_PATH=/data/improvmx-log.db GIN_MODE=release`, `VOLUME /data`, `EXPOSE 8080`, `ENTRYPOINT ["./improvmx-log"]`, `CMD ["run"]`, `HEALTHCHECK CMD ["./improvmx-log","healthcheck"]`.
  - `/data` must be owned by UID `65532` in **both** Dockerfiles (create it in a helper stage and `COPY --chown`; distroless has no shell).
  - `.goreleaser.yaml`, `release.yml`, `docker-compose.yaml` (Appendix B), `README.md`.
- **README must cover:** env vars; the `65532` ownership requirement for bind mounts; backups (copy the `.db`, `-wal` and `-shm` files with the service stopped); that the database holds personal data; when to use `sync --full`; the limitation in §11.
- **Gate (AUTO):** `docker build` succeeds; `docker run --rm <image> version` works; with a fresh named volume and a dummy key the container becomes healthy and logs a sync error without exiting.
- **Gate (HUMAN):** run on the owner's host for 24h; `last_success` advances for every domain and no duplicates appear.

---

## 11. Known limitations

- `after` filters on when the **email** was received. With the default `SYNC_OVERLAP` of `120h`, events added more than about 5 days after that are not captured. Each run re-fetches the whole window, so API requests grow with mail volume (one request per 200 logs, per domain).
- Logs that expire at ImprovMX while the service is down cannot be recovered.

---

## Appendix A: response shape (use for fixtures)

```json
{
  "logs": [{
    "id": "20261201120000.0123456789abcdef",
    "created_at": "2026-12-01T12:00:00Z",
    "hostname": "mail.example.net",
    "message_id": "<abc@example.net>",
    "subject": "Hello",
    "transport": "mx",
    "sender":    { "email": "alice@example.net", "name": "Alice" },
    "recipient": { "email": "me@example.com",    "name": null },
    "forward":   { "email": "me@example.org",    "name": null },
    "events": [{
      "id": "<abc@example.net>-0",
      "created_at": "2026-12-01T12:00:01Z",
      "code": 250,
      "status": "QUEUED",
      "message": "Queued",
      "local": "mx1.improvmx.com",
      "server": "mail.example.net"
    }]
  }],
  "limit": 200,
  "cursor": "20261201120000.0123456789abcdef",
  "next_cursor": null
}
```

`transport` is `mx`, `smtp` or `api`. `status` is `QUEUED`, `DELIVERED`, `SOFT-BOUNCE`, `HARD-BOUNCE`, `BOUNCED` or `REFUSED`. Store both as plain text without validating them.

## Appendix B: compose

```yaml
services:
  improvmx-log:
    image: ghcr.io/rm-hull/improvmx-log:latest
    restart: unless-stopped
    environment:
      TZ: Europe/London
      IMPROVMX_API_KEY: ${IMPROVMX_API_KEY}
      IMPROVMX_DOMAINS: ${IMPROVMX_DOMAINS}
    ports:
      - "8080:8080"
    volumes:
      - improvmx-data:/data

volumes:
  improvmx-data:
```
