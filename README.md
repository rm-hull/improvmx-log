# improvmx-log

`improvmx-log` periodically copies email delivery logs from ImprovMX into a local SQLite database. It exposes a placeholder web page, health endpoint, and Prometheus metrics; the web page does not display stored mail data.

The database contains personal data, including email addresses, subjects, and delivery details. Protect it like any other sensitive data and do not publish it in issues, logs, or backups shared with others.

## Run with Docker Compose

Docker Compose is the recommended deployment. Copy the example environment file, set your ImprovMX API key and domains, then start the service:

```sh
cp .env.example .env
# Edit .env and replace the required example values.
docker compose up -d
docker compose logs -f improvmx-log
```

Compose reads `.env` for variable substitution; `.env` is ignored by Git. The database is stored in the persistent `improvmx-data` named volume. `docker compose down` keeps the volume; `docker compose down --volumes` deletes it and its database.

The container runs as UID/GID `65532`. If you replace the named volume with a host bind mount, create the host directory and make it writable by that user before starting the service, for example:

```sh
mkdir -p ./data
sudo chown 65532:65532 ./data
```

The default container database path is `/data/improvmx-log.db`. The service listens on port `8080`; `/healthz` reports database health and `/metrics` serves Prometheus metrics.

## Configuration

| Environment variable | Required | Default | Description |
|---|---|---|---|
| `IMPROVMX_API_KEY` | For `run` and `sync` | — | ImprovMX API key; never logged. |
| `IMPROVMX_DOMAINS` | For `run` and `sync` | — | Comma-separated domains to synchronize. |
| `IMPROVMX_BASE_URL` | No | `https://api.improvmx.com/v4` | API base URL. |
| `IMPROVMX_REQUESTS_PER_MINUTE` | No | `25` | API request rate limit. |
| `DB_PATH` | No | `./data/improvmx-log.db` locally; `/data/improvmx-log.db` in the container | SQLite database file. |
| `SYNC_SCHEDULE` | No | `*/15 * * * *` | Five-field cron schedule. |
| `SYNC_OVERLAP` | No | `120h` | Re-fetch window used to catch late events. |
| `LISTEN_ADDR` | No | `:8080` | HTTP listen address. |
| `LOG_LEVEL` | No | `info` | One of `debug`, `info`, `warn`, or `error`. |

The included `.env.example` lists the defaults and safe example values. Do not commit your populated `.env` file.

## Database backups

Stop the service before copying the SQLite database. Copy `improvmx-log.db` together with its `improvmx-log.db-wal` and `improvmx-log.db-shm` sidecar files when present, then restart the service. Backups also contain personal data and should be encrypted and access-controlled.

## Synchronization

The `run` command performs a sync at startup and then follows `SYNC_SCHEDULE`. Use `sync --full` when you need to re-scan all logs still available from ImprovMX, such as after restoring or recreating a local database. A full sync cannot recover logs that have already expired from ImprovMX.

Incremental sync filters on when the email was received. With the default `SYNC_OVERLAP=120h`, events added more than about five days after receipt may not be captured. Each run re-fetches the whole overlap window, so API requests grow with mail volume. Logs that expire from ImprovMX while this service is down cannot be recovered.

## Local development

```sh
go run . version
go run . sync
go run . run
```

Build and run the local Docker image with:

```sh
docker build -t improvmx-log:local .
docker run --rm improvmx-log:local version
```

## Releases

Run the `Release` workflow manually from GitHub Actions. It uses `svu` to choose and push the next semantic version tag from the commit history, skips GoReleaser when there is no version bump, and publishes platform-specific archives plus multi-platform `linux/amd64` and `linux/arm64` images to `ghcr.io/<owner>/improvmx-log`. Published images receive both the version tag and `latest`; GoReleaser classifies prereleases automatically and groups changelog entries by feature, bug fix, and other commits.