# Configuration

This document explains the configuration options for the application.

Configuration values are resolved with the following precedence:

1. **Command line flags** (highest)
2. **System environment variables** (`os.Getenv`)
3. **Configuration file** (`.env`) (lowest)

If the `.env` file does not exist, the application will run directly using system environment variables or CLI flags without error.

## Configuration File

The application can read configuration from an environment file.
The default file path is `.env` in the current working directory.
You can specify a different path with the `--config` flag.

The file parser supports these features:

- Standard `KEY=VALUE` pairs.
- Lines with an `export ` prefix.
- Single quotes and double quotes around values.
- Comments that start with a `#` character.
- Blank lines and whitespace trimming.

## Environment Variables

The table below lists all supported environment variables:

| Variable              | Required | Default | Description                                                                                     |
| --------------------- | -------- | ------- | ----------------------------------------------------------------------------------------------- |
| `ETHOL_EMAIL`         | Yes      | None    | The PENS CAS username or NRP.                                                                   |
| `ETHOL_PASSWORD`             | Yes      | None    | The PENS CAS account password.                                                                  |
| `TELEGRAM_TOKEN`             | No       | None    | The API token from BotFather for Telegram updates.                                              |
| `TELEGRAM_CHAT_ID`           | No       | None    | The Telegram chat ID that receives messages and issues commands.                                |
| `TELEGRAM_COMMAND_THREAD_ID` | No       | `0`     | Forum topic thread ID where bot commands are accepted and replied to.                           |
| `TELEGRAM_NOTIF_THREAD_ID`   | No       | `0`     | Forum topic thread ID where notifications and alerts are posted.                                |
| `TELEGRAM_ALLOWED_USER_IDS`  | No       | `""`    | Comma-separated Telegram user IDs allowed to run commands; required for group chats.             |
| `ETHOL_HEALTH_ADDR`          | No       | `""`    | Local health and Prometheus `/metrics` address, e.g. `127.0.0.1:8080`.                                  |
| `ETHOL_BASE_URL`             | No       | `""`    | ETHOL base URL override for staging/testing; defaults to `https://ethol.pens.ac.id`.            |
| `ETHOL_AUTO_PRESENCE`        | No       | `false` | Enables automated attendance scanning and submission (`true`, `1`, `yes`). Disabled by default. |

> **Note:** Both `ETHOL_EMAIL` and `ETHOL_PASSWORD` are required (via flag, system env, or file).
> If Telegram variables are empty, the application disables the Telegram integration.
> If `ETHOL_AUTO_PRESENCE` is disabled or unset, the daemon runs in academic-only mode without scanning or submitting attendance.
> `ETHOL_AUTO_PRESENCE` has **no corresponding CLI flag**; it can only be set via the `.env` file or a system environment variable.

## Example File

Here is an example `.env` file:

```bash
# ETHOL PENS Credentials
ETHOL_EMAIL=1234567890
ETHOL_PASSWORD=secret_password_here

# Telegram Notification (Optional)
TELEGRAM_TOKEN=123456789:ABCdefGhIJKlmNoPQRsTUVwxyZ
TELEGRAM_CHAT_ID=987654321

# Auto-Presence (Optional, disabled by default)
ETHOL_AUTO_PRESENCE=true
```

## Command Line Flags

You can control the application using command line flags:

| Flag                            | Default              | Description                                                           |
| ------------------------------- | -------------------- | --------------------------------------------------------------------- |
| `--config`                      | `.env`               | Path to the configuration file (optional if env vars/flags provided). |
| `--username`                    | None                 | ETHOL CAS username or NRP.                                            |
| `--telegram-token`              | None                 | Telegram bot token.                                                   |
| `--telegram-chat-id`            | None                 | Telegram chat ID.                                                     |
| `--telegram-command-thread-id`  | `0`                  | Forum topic thread ID where bot commands are accepted.                |
| `--telegram-notif-thread-id`    | `0`                  | Forum topic thread ID where notifications are sent.                   |
| `--state`                       | `attended_keys.json` | Path to the JSON state file.                                          |
| `--once`             | `false`              | Run a single scan pass and exit immediately.                          |
| `--concurrency`      | `4`                  | Number of worker goroutines for course checks.                        |
| `--backup`, `--restore` | empty | Offline operations with a new backup file or state directory. See [deployment](deployment.md). |
| `--log-json` | `false` | Emit one structured JSON log entry per line. |
| `--verbose`          | `false`              | Show debug log messages in the console.                               |
| `--version`          | `false`              | Print program version and exit.                                       |

### Example Flag Commands

Run directly with a CLI username (password comes from `.env` or the environment):

```bash
./ethold --username 1234567890 --once
```

Run one scan with verbose logging:

```bash
./ethold --config /etc/ethol/.env --once --verbose
```

Run with 8 worker threads and a custom state file:

```bash
./ethold --concurrency 8 --state /var/lib/ethol/state.json
```

---

## Log Formatting

`ethold` formats console logs with compact timestamps, level badges (`[DEBUG]`, `[INFO ]`, `[WARN ]`, `[ERROR]`), and key-value attributes.

- **Color Support**: ANSI colors are enabled on interactive terminals (TTY).
- **Auto-Suppression**: Colors are automatically stripped when stdout is redirected, piped to another process, or when `NO_COLOR` / `TERM=dumb` is set.
- **Docker**: Containers run non-TTY stdout by default. To preserve colors in Docker Compose logs, enable `tty: true` on the service.

## Runtime files

Use a separate writable state path per account and bot. Keep the entire directory private. The session contains credentials and reminder history may contain task titles.

| Suffix appended to `--state` | Contents |
|---|---|
| `.session` | Login, NRP and session cookies |
| `.lock` | Exclusive attendance lock on Unix and Windows |
| `.telegram-offset` | Next Telegram update to process |
| `.notifications.json` | Recent notification IDs and pending ETHOL read acknowledgements |
| `.reminders.json` | Reminder settings |
| `.reminders.json.sent` | Confirmed reminder history |
| `.reminders.json.watch` | Per-semester change detection history |

Telegram requests retry throttling once using `retry_after`, subject to cancellation and a one-minute wait limit. Gateway errors receive one application-level retry. A crash between remote acceptance and local persistence can still produce a duplicate. Back up the directory while the daemon is stopped.

## Local testing

The test binary alone reads `ETHOL_SOAK_DURATION`. It accepts positive Go durations up to `72h`. Leave it unset for the 100-cycle test. Set it only on the soak command and choose a longer test timeout. See [performance testing](performance.md).

## Optional Google Calendar sync

Use one private secondary calendar per account. Leave `GOOGLE_CALENDAR_ID` empty to keep sync disabled. The Telegram `/calendar` export works independently.

1. Create a secondary calendar. Copy the Calendar ID from its integration settings. ETHOLD accepts IDs ending in `@group.calendar.google.com` and rejects `primary`.
2. Enable the Google Calendar API in your own Google Cloud project. Create an OAuth client and grant it offline access for your own account with the `https://www.googleapis.com/auth/calendar.events` scope. Follow Google's [OAuth offline access guide](https://developers.google.com/identity/protocols/oauth2/web-server#offline) to obtain a refresh token. ETHOLD does not host an OAuth callback.
3. Set `GOOGLE_CALENDAR_ID`, `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET` and `GOOGLE_REFRESH_TOKEN` in your private environment and restart the daemon. Keep secrets out of chat, logs and Git. The OAuth grant may cover more calendars than the selected destination.
4. Check the dedicated calendar and daemon logs. Clear the calendar ID and restart to stop future writes. Revoke OAuth access in Google if you no longer need it.

Sync runs at startup and every 30 minutes in daemon mode, even when Telegram reminders are off. ETHOLD sends future classes, rooms and pending deadlines for today and the next six WIB days. A deadline occupies one minute. Changes flow only from ETHOL to Google. The daemon uses [private event properties](https://developers.google.com/workspace/calendar/api/guides/extended-properties) to recognize its entries. It creates replacements before removing obsolete marked entries in that window. It leaves past and unrelated events alone. Changing a title, location or time in Google detaches that copy and can result in a new ETHOLD copy. Keep personal content and guests off managed events.
