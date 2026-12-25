# Telegram Bot Commands

This document describes all interactive commands available through the Telegram bot.

## Authorization

The bot only processes commands sent from the configured `TELEGRAM_CHAT_ID`.
The bot ignores messages from unauthorized users.
When configured with `TELEGRAM_COMMAND_THREAD_ID`, the bot only accepts and replies to commands within the specified forum topic thread. Commands or button presses sent outside that topic are ignored or rejected. When configured with `TELEGRAM_NOTIF_THREAD_ID`, commands and button presses sent within the notification topic thread are rejected.
Commands can include bot mention suffixes (for example, `/status@my_bot`).
The command parser removes these suffixes before execution.
Incoming commands are throttled via a token bucket (burst: 3, refill: 1 token/second, with a 5-second warning cooldown). Outgoing messages are automatically split across multiple messages if exceeding 4,000 characters.
The bot operates as a single-message interface to keep the chat clutter-free. Tapping inline keyboard buttons or submitting typed commands seamlessly updates the active message in-place via Telegram's `editMessageText` API without producing new message clutter or redundant alerts. When commands are typed manually, the user's prompt is removed immediately in the background upon receipt, and a typing indicator is broadcast while the response is generated.

For group chats, set `TELEGRAM_ALLOWED_USER_IDS`. Empty allowlist rejects all group users. Direct chats retain existing chat ID authorization.
Command replies automatically attach an interactive inline keyboard (`InlineKeyboardMarkup`) containing clean action buttons (e.g. `📅 Jadwal`, `📝 Tugas`, `👥 Presensi Kelas`, `📊 Rekap`, `⚡ Scan Presensi`, `📌 Hari Ini`, `ℹ️ Status`, `❓ Bantuan`) that transmit slash commands via background `callback_query` without posting user message bubbles into the chat.
Additionally, all bot commands support human-friendly text aliases (with or without emoji, plain lowercase words, case-insensitive, e.g. `jadwal`, `tugas`, `ujian`, `matkul`, `whoami`, `relogin`).

---

## Command Reference

### Service Control Commands

#### `/ping`
- **Description:** Checks if the service is online.
- **Response:** `🏓 Pong!`

#### `/help` or `/start`
- **Description:** Returns the complete menu of available commands.

#### `/status`
- **Description:** Returns a detailed report of system status.
- **Included Details:**
  - Service uptime.
  - Active schedule mode and interval.
  - Scan counts and success rates.
  - Last scan time and duration.
  - Paused state.
  - Go runtime memory usage and goroutine count.

#### `/debug`
- **Description:** Returns full runtime diagnostics for troubleshooting.
- **Included Details:**
  - Go version, OS, architecture, PID, CPU count, goroutine count.
  - Memory statistics: heap allocation, GC cycle count.
  - Daemon configuration: worker count, min/max delay and stagger ranges, current scan mode, last scan timestamp.
  - Attendance totals, cache counts, partial scans and outstanding submissions.
  - Session status, last successful notification poll in WIB, failed notifications and pending read acknowledgements. The report omits the user name, NRP and state file path.

#### `/pause`
- **Description:** Pauses automatic background attendance scanning (requires `ETHOL_AUTO_PRESENCE=true`).
- **Response:** Confirms that automatic scanning is suspended.

#### `/resume`
- **Description:** Resumes automatic background scanning (requires `ETHOL_AUTO_PRESENCE=true`).
- **Response:** Confirms that automatic scanning is active.

---

## Information Commands

#### `/whoami`
- **Description:** Displays the identity of the authenticated student.
- **Included Details:** Student name, NRP, and internal student ID number.

#### `/courses`
- **Description:** Lists all enrolled courses for the active academic semester.

#### `/today`
Shows classes and pending deadlines for today in WIB. With automatic attendance enabled, the reply also lists today's local attendance records.

#### `/tomorrow`, `/week`, `/deadline`, `/calendar`

`/tomorrow` shows the next day. `/week` covers today and the following six days. `/deadline` counts down to all known upcoming deadlines for open, unsubmitted tasks. `/calendar` sends the seven-day agenda as an iCalendar `.ics` snapshot with UTC timestamps. Import it in your calendar app. Changes in ETHOL require a new export.

#### `/stats` and `/diagnose`

`/stats` shows process counters and pending queue sizes. `/diagnose` checks the current session against ETHOL and reports the response time. It does not submit attendance.

#### `/jadwal`
- **Description:** Shows the complete weekly class timetable grouped by day.

#### `/ujian`
- **Description:** Displays scheduled midterm (UTS) and final (UAS) online exam timetables with time windows, room, and lecturer.

#### `/tugas`
- **Description:** Lists open and pending assignments across all enrolled courses with sorted deadlines and urgency indicators.

#### `/materi`
- **Description:** Lists uploaded lecture materials and recorded video links.

#### `/pengumuman`
- **Description:** Displays active campus announcements and important administrative bulletins.

#### `/presensi_kelas`
- **Description:** Shows the student attendee list, yet-to-present student list, and attendance count for the currently active class session (requires `ETHOL_AUTO_PRESENCE=true`).
- **Note:** Responses are cached for 20 seconds to prevent hammering the ETHOL roster API.

#### `/rekap`
- **Description:** Displays overall attendance percentages and a course-by-course breakdown for the semester.

#### `/export`
- **Description:** Sends the semester attendance recap as a CSV document.
- **Response:** Uploads `rekap_presensi_<date>.csv` and confirms delivery.

#### `/settings` and `/reminder`

Open `/settings` for on/off buttons. Both commands accept the same arguments.

- **Description:** Shows reminder settings and lets you change them.
- **Sub-commands:** `/reminder on|off`, `/reminder class on|off`, `/reminder task on|off`, `/reminder daily on|off`, `/reminder digest on|off`, `/reminder lead <menit>`, `/reminder window <jam>`, `/reminder day <0-6|nama>`, `/reminder hour <0-23>`.
- **Persistence:** Settings are stored in `<state>.reminders.json` and survive restarts.

---

## Action Commands

#### `/check`
- **Description:** Manually triggers an immediate scan of all courses for active presence sessions (requires `ETHOL_AUTO_PRESENCE=true`).
- **Response:** Reports whether any open attendance sessions were found or submitted.
- **Note:** Enforces a 15-second cooldown between scan invocations.

#### `/relogin`
- **Description:** Forces a session re-authentication against the PENS CAS server.
- **Response:** Confirms successful authentication or reports an error message.
- **Note:** Enforces a 30-second cooldown between invocations to prevent rapid re-authentication loops.

---

## Proactive Reminders

When Telegram is configured, the daemon polls the schedule and task list every 5 minutes and pushes reminders automatically:

- **Class start:** sent when a class begins within the configured lead time (default 15 minutes).
- **Task deadline:** sent when a pending assignment is due within the configured window (default 24 hours).
- **Daily agenda** is off by default. Enable it with `/settings daily on`. The first successful poll at or after the shared digest hour (07:00 WIB by default) sends today’s classes and pending deadlines. Weekly and daily summaries can both arrive on the same day.
- **Weekly digest:** on the configured day/hour (default Monday 07:00 WIB), summarising semester attendance, assignments due within 7 days, and the day's schedule.

Lead time, task window, digest day/hour, and each reminder type can be changed via `/reminder`.
Successful reminders are recorded in `<state>.reminders.json.sent` across restarts. Class and digest keys expire after 48 hours, task keys after 336 hours. A failed settings write leaves the previous settings active.

### Optional academic alerts

Use `/settings on` to enable the reminder engine. Each feature below starts off.

| Command | Effect |
|---|---|
| `/settings daily on` | Send a morning agenda at the shared digest hour. |
| `/settings stages on` | While task reminders are enabled, replace the single task window with 7 days, 3 days, 24 hours and 1 hour. A late poll sends only the closest applicable stage. |
| `/settings updates on` | Compare class times, rooms and lecturers, and report new materials and announcements. The first successful sample per source and semester is silent. |
| `/settings minimum 75` | Warn when a course is within five percentage points above your chosen minimum or lower. This example is a personal threshold. Check the actual rules with your lecturer. |

Use `off` for toggles or `/settings minimum 0` to disable warnings. See `/rekap` for each course's attendance. Empty histories do not trigger warnings. Data refresh follows the academic cache lifetime. Protect `<state>.reminders.json.watch` as it stores course and announcement details. A failed delivery does not advance that source's comparison.
