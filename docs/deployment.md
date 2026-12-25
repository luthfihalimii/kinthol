# Deployment

This document describes how to deploy the application with Docker (recommended) or as a standalone binary.

## Deployment with Docker Compose (Recommended)

Docker Compose provides container isolation, automatic restarts, and persistent storage.

### Prerequisites
- Docker Engine installed.
- Docker Compose plugin installed.

### Setup Steps

1. Clone the project repository to your host:
   ```bash
   git clone <repository-url>
   cd ethold
   ```

2. Create your `.env` configuration file:
   ```bash
   cp .env.example .env
   ```

3. Edit `.env` with your actual PENS credentials and optional Telegram tokens.

4. Start the container in detached mode:
   ```bash
   docker compose up -d
   ```

5. Check the application logs:
   ```bash
   docker compose logs -f
   ```

### Docker Compose Architecture

The `docker-compose.yml` file defines:
- **Build Context:** Builds from the local `Dockerfile`.
- **Environment:** Reads from optional `.env` file or directly defined `environment:` variables.
- **Volumes:** Creates a named volume `state` mounted at `/app/data/`.
- **Command:** Passes `--state /app/data/attended_keys.json` to store records on persistent storage.
- **Restart Policy:** `unless-stopped` restarts the service after server reboot.

### Health Checks

Set `ETHOL_HEALTH_ADDR=127.0.0.1:8080` for local health endpoints:

- `/metrics` serves Prometheus text metrics.
- `/healthz`: process is serving HTTP.
- `/readyz`: authentication completed. Active scanning also requires a successful scan in the last 30 minutes. Paused and academic-only modes omit this scan check.

The JSON from `/readyz` includes scan and submission counters. `partial_scans` is a subset of `failed_scans`. `failed_notifications` counts failed proactive Telegram sends. These counters reset on restart. `pending_submissions` and `pending_reads` show the current queues. `last_notification_poll` is UTC and remains at the zero timestamp until a baseline or poll succeeds. Polling requires Telegram. A stale timestamp alone does not change readiness.

Do not expose this port publicly. Bind to loopback or protect it with network policy.

### Backup and recovery

Stop the daemon before copying its state directory. Keep the main JSON file and its `.notifications.json`, `.reminders.json`, `.reminders.json.sent` and `.telegram-offset` companions together. Protect backups as private data. The `.session` file contains login cookies and can be omitted if a fresh login is possible.

If startup reports invalid state, preserve the damaged file for inspection and restore the last complete backup with the original owner and restrictive permissions. Check the pending queue and compare recent submissions with ETHOL before resuming automatic scans. A stale backup can replay commands and notifications. If the lock is busy, check for a second running instance before restarting.

For a rollback, stop the service and keep a separate copy of the current state. Restore the previous binary or image and its matching backup together. Verify the account and active semester with automatic attendance disabled. Check the Telegram offset before reconnecting the bot. Reconcile the pending queue with ETHOL before enabling scans. Avoid using `--once` as a read-only probe because it can submit attendance.

After a forced shutdown, the OS releases the process lock. Keep the last complete JSON snapshot. An interrupted write can leave a partial `.session-*` temporary file in the same directory. Never restore that file over the snapshot.

If health succeeds while readiness fails, check authentication and the latest scan outcome. If pending reads grow after successful sends, check the ETHOL notification endpoint. For repeated send failures, verify the bot's chat and topic permissions. Keep tokens out of diagnostic reports.

### Resource-Constrained Environments

Use `GOMEMLIMIT=48MiB` as a starting point when testing a 64 MiB container. It is a soft Go runtime target. Measure peak RSS with your actual state size before choosing a hard limit. Large JSON snapshots and HTTP bursts can exceed that target. See [local measurements](performance.md).

---

## Standalone Binary Deployment

You can run the application directly on a Linux server without Docker.

### Build the Binary

Compile a stripped binary with disabled CGO:
```bash
CGO_ENABLED=0 go build -ldflags="-s -w" -o ethold ./cmd/ethold
```

### Running the Binary

Run directly with flags or environment variables:
```bash
./ethold --config .env --state attended_keys.json
```

### Monitoring

For Prometheus on the same host, add this job under `scrape_configs`. The health listener is disabled until you set `ETHOL_HEALTH_ADDR`. Loopback inside a container is local to its network namespace.

```yaml
scrape_configs:
  - job_name: ethold
    static_configs:
      - targets: ["127.0.0.1:8080"]
```

In Grafana, select Prometheus and graph `ethold_heap_alloc_bytes`, `ethold_goroutines`, `ethold_pending_reads` and `ethold_pending_submissions`. Compare `rate(ethold_cache_hits_total[5m])` with `rate(ethold_cache_misses_total[5m])`. The HTTP counters include retries on the ETHOL client. Failures include transport errors and HTTP status 400 or higher. Mean time to response headers in seconds is

```promql
rate(ethold_http_duration_seconds_sum[5m]) / rate(ethold_http_requests_total[5m])
```

With the daemon ready, run `HEALTH_PORT=8080 make load` using k6. Five virtual users check all three local endpoints for ten seconds. Every check must pass and p95 must stay below 250 ms. This measures the monitoring listener only.

### Verify and upgrade a binary release

Download the archive, `checksums.txt` and `checksums.txt.sigstore.json` from the same signed release. Set `TAG` to its exact tag and `ARCHIVE` to the downloaded filename. Run these commands in the download directory with Cosign and GNU coreutils.

```sh
set -eu
cosign verify-blob --bundle checksums.txt.sigstore.json \
  --certificate-identity "https://github.com/luthfihalimii/kinthol/.github/workflows/release.yml@refs/tags/$TAG" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt
awk -v file="$ARCHIVE" '$2 == file {print}' checksums.txt | sha256sum -c -
```

Stop on verification failure. Stop the daemon, back up its state as described above and keep the old binary. Replace the binary, restart with automatic attendance disabled and check `/readyz` and `/diagnose`. Confirm the active semester and pending queue before restoring the previous scan setting. For a downgrade follow the rollback procedure above.

### Offline state backup and restore

Stop the daemon first, including academic-only instances. These commands run before configuration loading and login. Choose a new backup filename and a state directory that does not exist yet.

```sh
./ethold -state data/attended_keys.json -backup semester.backup
./ethold -state recovered/attended_keys.json -restore semester.backup
```

The backup contains attendance, queued submissions, notification history, reminder settings and history, academic change tracking and the Telegram offset when present. Login cookies and credentials are excluded. Keep backups private. The SHA-256 checksum detects corruption but provides neither encryption nor authentication. Restore only your own trusted backup. On any error discard the incomplete output and retry with a new destination. Inspect the restored data before switching the daemon to the recovered path.
