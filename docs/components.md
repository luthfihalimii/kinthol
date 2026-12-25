# Components

This document describes each module in the `internal/ethol` package.

## Module Summary

| File | Primary Role |
|---|---|
| `config.go` | Reads and parses `.env` files. |
| `client.go` | Creates HTTP clients with browser fingerprints and cookie jars. |
| `auth.go` | Executes CAS single sign-on and maintains active user sessions. |
| `courses.go` | Fetches and caches student course registrations. |
| `presence.go` | Checks course attendance status and submits attendance codes. |
| `scheduler.go` | Calculates scan intervals based on Western Indonesia Time (WIB). |
| `scanner.go` | Plans scans and runs the daemon loop. |
| `scanner_workers.go`, `scanner_retry.go`, `scanner_status.go` | Run checks, retry pending submissions and record scan outcomes. |
| `commands.go`, `agenda.go`, `commands_academic.go`, `commands_reminder.go` | Route Telegram commands and handle academic queries and settings. |
| `academic_format.go` | Renders academic replies from fetched data. |
| `academic.go` | Academic manager struct, cache lifecycle, and common utilities. |
| `academic_schedule.go` | Retrieves timetable schedules, matches active courses, and formats schedule views. |
| `academic_exams.go` | Queries UTS/UAS exam schedules and formats exam timetables. |
| `academic_tasks.go` | Queries course assignments, validates submission status, and formats task lists. |
| `academic_materials.go` | Fetches lecture materials, video recordings, and formats material lists. |
| `academic_announcements.go` | Fetches campus-wide announcements and formats bulletin updates. |
| `academic_attendance.go` | Computes attendance statistics, retrieves class rosters, and formats recap data. |
| `academic_notif.go` | Polls ETHOL notifications, marks items as read, and handles alert dispatch. |
| `debug.go` | Handles the `/debug` Telegram command, reporting runtime diagnostics. |
| `log.go` | Formats colored, neat CLI log output for `slog`. |
| `state.go` | Persists attendance keys and records to disk atomically. |
| `telegram.go`, `telegram_poll.go`, `telegram_notify.go` | Send messages, poll updates and deliver alerts. |
| `health.go` | Serves liveness and readiness checks. |

---

## 1. Config (`config.go`)

This file parses configuration key-value pairs from files.

### Key Types

- `Config`: Holds runtime configuration fields:
  - `Username string`
  - `Password string`
  - `TelegramToken string`
  - `TelegramChatID string`
  - `AutoPresence bool`

### Primary Functions

- `LoadConfig(path string, overrides ...Config) (*Config, error)`: Resolves configuration values with precedence (overrides > system environment variables > file at `path`), and validates required credentials.

---

## 2. HTTP Client (`client.go`)

This file configures the underlying HTTP transport for all network communication.

### Features

- **Cookie Jar:** Uses `net/http/cookiejar` so that all requests share session cookies.
- **Browser Profile:** Selects a realistic browser header profile on startup (Chrome, Firefox, Safari, or Edge).
- **Header Injection:** Wraps transport with `headerTransport` to add `User-Agent`, `Accept-Language`, and `Sec-CH-UA` headers to target hosts.
- **Connection Pooling:** Configures up to 64 idle connections (32 per host), 90-second idle timeout, 30-second total request timeout.

### Primary Functions

- `NewHTTPClient() (*http.Client, error)`: Returns a configured client instance with shared cookie jar and custom transport.

---

## 3. Authentication (`auth.go`)

This file manages the CAS login lifecycle.

### Key Types

- `UserInfo`: Represents the authenticated user:
  - `Nomor int`: Internal user number.
  - `Nama string`: Full name of the user.
  - `NipNrp string`: Academic identifier or NRP.
- `AuthManager`: Thread-safe manager that holds current credentials and active user data.

### Primary Functions

- `NewAuthManager(client, baseURL, username, password) *AuthManager`: Constructs a new manager.
- `(a *AuthManager) Login(ctx context.Context) (*UserInfo, error)`: Performs the 4-step CAS login flow.
- `(a *AuthManager) Relogin(ctx context.Context) (*UserInfo, error)`: Resets the cookie jar and performs a full login; used by `/relogin`.
- `(a *AuthManager) EnsureSession(ctx context.Context) error`: Refreshes session via `/api/auth/refresh` or triggers a new login.
- `(a *AuthManager) User() *UserInfo`: Returns the current user profile in a thread-safe manner.

---

## 4. Courses (`courses.go`)

This file fetches enrolled courses and caches the results in memory.

### Key Types

- `Course`: Represents an academic course:
  - `Nomor int`: Course registration identifier.
  - `JenisSchema int`: Scheme category.
  - `KuliahAsal int`: Source course reference ID.
  - `Dosen string`: Name of the primary lecturer.
  - `CourseName() string`: Method that parses polymorphic name fields into a string.
- `CourseManager`: Caches course lists using a configured time-to-live (TTL) duration.

### Primary Functions

- `NewCourseManager(client, baseURL, ttl) *CourseManager`: Creates the manager with the specified cache TTL.
- `(cm *CourseManager) GetCourses(ctx) ([]Course, error)`: Returns cached courses if fresh, or refreshes from API.
- `(cm *CourseManager) Refresh(ctx) ([]Course, error)`: Forces an update from `/api/kuliah`.
- `(cm *CourseManager) ActivePeriod(ctx) (year, semester int, error)`: Queries `/api/auth/config` for active term values.
- `(cm *CourseManager) CachedCourses() []Course`: Returns the current in-memory course list without a network call.
- `(cm *CourseManager) CachedCount() int`: Returns the number of cached courses.
- `(cm *CourseManager) CachedActivePeriod() (year, semester int, ok bool)`: Returns cached year/semester without a network call.
- `(cm *CourseManager) CacheAge() (time.Duration, bool)`: Returns how long ago the cache was last populated.

---

## 5. Presence Engine (`presence.go`)

This file inspects and submits course attendance.

### Key Types

- `PresenceEngine`: Handles attendance API communication.

### Primary Functions

- `NewPresenceEngine(client, baseURL) *PresenceEngine`: Constructs the engine.
- `(pe *PresenceEngine) CheckCourse(ctx, course) (key string, open bool, error)`: Calls `/api/presensi/aktif-kuliah`. Returns true when attendance is open.
- `(pe *PresenceEngine) Submit(ctx, course, key, studentID) (msg string, ok bool, error)`: Sends attendance submission to `/api/presensi/mahasiswa`.

---

## 6. Scheduler (`scheduler.go`)

This file manages schedule-driven scan timing based on class schedules and Western Indonesia Time (WIB, UTC+7).

### Scan Tiers

| Tier | Condition | Base Interval | Scope |
|---|---|---|---|
| Active Window | Inside class time window (`start - 15m` to `end + 20m`) | 60 seconds | Targeted course(s) only |
| Background Sweep | Outside active class windows | 15 minutes | All enrolled courses (ad-hoc catch) |

### Primary Functions

- `NowWIB() time.Time`: Returns the current time in the WIB timezone.
- `TodayDate(t time.Time) string`: Returns date formatted as `YYYY-MM-DD`.
- `ComputeScanWindows(items []ScheduleItem, courses []Course, day time.Time) []ScanWindow`: Calculates and merges active scan windows for a given day.
- `NextScanPlan(now time.Time, windows []ScanWindow) ScanPlan`: Computes scan target courses and wait duration for the next cycle.

---

## 7. Scanner (`scanner.go`)

This file orchestrates scanning operations, concurrency, and daemon lifecycle.

### Key Types

- `Scanner`: The central daemon coordinator.
- `ScannerStatus`: Snapshot of operational metrics, queue sizes and scan counters.

### Primary Functions

- `NewScanner(auth, courses, presence, academic, state, notifier, concurrency) *Scanner`: Constructs a new scanner.
- `(s *Scanner) Run(ctx context.Context) error`: Executes the continuous loop until the context cancels.
- `(s *Scanner) ScanOnce(ctx context.Context) (int, error)`: Runs a single scan pass across all courses.
- `(s *Scanner) TryScanOnce(ctx context.Context) (int, bool, error)`: Non-blocking variant; returns `false` if a scan is already in progress.
- `(s *Scanner) ScanCourses(ctx context.Context, courses []Course) (int, error)`: Scans a specific subset of courses.
- `(s *Scanner) TryScanCourses(ctx context.Context, courses []Course) (int, bool, error)`: Non-blocking variant of `ScanCourses`.
- `(s *Scanner) Status() ScannerStatus`: Returns a snapshot of current operational metrics.
- `(s *Scanner) NotifyStartup(ctx context.Context, version string) error`: Sends daemon startup notification with runtime parameters to Telegram.

---

## 7.1 Telegram Commands (`commands.go`)

This file handles routing and response formatting for interactive Telegram bot commands.

### Primary Functions

- `(s *Scanner) HandleTelegramCommand(ctx context.Context, cmd, args string) string`: Routes and executes Telegram bot commands.

---

## 8. Academic Manager (`academic.go`, `academic_*.go`)

The academic module queries academic information including timetables, assignments, materials, videos, student rosters, and notifications. Logic is organized across specialized files within the `ethol` package:

- `academic.go`: Defines `AcademicManager`, cache containers, TTL cache invalidation, and common parsing utilities.
- `academic_schedule.go`: Queries class timetables, formats schedule views, and determines currently active courses by comparing clock ranges against current WIB time.
- `academic_exams.go`: Retrieves midterm (UTS) and final (UAS) examination schedules, sorting by date and formatting exam timetables.
- `academic_tasks.go`: Retrieves assignment lists across courses, checks individual student submission status, sorts by deadline, highlights urgent tasks, and formats task messages.
- `academic_materials.go`: Fetches downloadable lecture files and external video links for monitored courses, formatting them with HTML links.
- `academic_announcements.go`: Fetches official campus bulletins and important notifications, stripping HTML tags and formatting announcement views.
- `academic_attendance.go`: Queries official attendance dashboard stats (`stat-beranda-mahasiswa`) and course history (`riwayat`), calculates semester attendance percentages, and inspects live class attendance rosters.
- `academic_notif.go`: Manages background polling of ETHOL notifications, tracking seen IDs to prevent duplicate alerts, and triggering callbacks on new presence, task, or other system notifications.

### Key Types

- `AcademicManager`: Central coordinator struct managing HTTP client, caches, and sync locks.
- `ScheduleItem`: Represents a scheduled class period.
- `ExamItem`: Represents an exam session with course, time window, room, and lecturer.
- `TaskItem`: Represents an assignment with due dates and submission state.
- `MaterialItem`: Represents course documents and lecture slides.
- `VideoItem`: Represents recorded lectures.
- `AnnouncementItem`: Represents campus administrative announcement bulletins.
- `RosterItem`: Contains attendee student ID and name.
- `AttendanceStats`: Contains semester and daily presence statistics.

### Primary Functions

- `NewAcademicManager(client, baseURL, cacheTTL) *AcademicManager`: Creates a new academic manager with shared caching.
- `(am *AcademicManager) GetSchedule(ctx, year, semester)`: Queries class schedules (`academic_schedule.go`).
- `(am *AcademicManager) GetActiveCourse(ctx, now, year, semester, courses)`: Determines the current course based on timetable (`academic_schedule.go`).
- `(am *AcademicManager) CachedActiveCourse(now, year, semester, courses)`: Non-network variant using the cached schedule only.
- `(am *AcademicManager) GetExams(ctx, year, semester, jenis)`: Queries exam items for UTS (1) or UAS (2) (`academic_exams.go`).
- `(am *AcademicManager) FormatExamsText(ctx, year, semester)`: Formats full exam timetable (`academic_exams.go`).
- `(am *AcademicManager) GetPendingTasks(ctx, courses)`: Fetches open assignments (`academic_tasks.go`).
- `(am *AcademicManager) GetCourseMaterials(ctx, courses)`: Fetches uploaded materials (`academic_materials.go`).
- `(am *AcademicManager) GetCourseVideos(ctx, courses)`: Fetches recorded videos (`academic_materials.go`).
- `(am *AcademicManager) GetAnnouncements(ctx)`: Fetches campus announcements (`academic_announcements.go`).
- `(am *AcademicManager) FormatAnnouncementsText(ctx)`: Formats campus announcements message (`academic_announcements.go`).
- `(am *AcademicManager) FormatAttendanceStatsText(ctx, now, year, semester, studentID, courses)`: Computes and formats attendance statistics (`academic_attendance.go`).
- `(am *AcademicManager) GetAttendanceRoster(ctx, course, key)`: Fetches attendees and absentees for a session (`academic_attendance.go`).
- `FormatRosterText(course, key, attendees, absentees, totalEnrolled)`: Standalone formatter for session attendee and absentee roster (`academic_attendance.go`).
- `(am *AcademicManager) FormatScheduleText(ctx, now, year, semester)`: Formats full schedule message (`academic_schedule.go`).
- `(am *AcademicManager) FormatTasksText(ctx, courses)`: Formats pending assignments message (`academic_tasks.go`).
- `(am *AcademicManager) FormatMaterialsText(ctx, courses)`: Formats materials and recorded video links (`academic_materials.go`).
- `(am *AcademicManager) InitNotificationBaseline(ctx)`: Snapshots existing unread notification IDs on first use without dispatching alerts (`academic_notif.go`).
- `(am *AcademicManager) StartNotificationPoller(ctx, interval, authFn, onPres, onTask, onOther)`: Polls ETHOL notifications. Delivery callbacks receive the poll context and return an error if delivery fails.
- `(am *AcademicManager) InvalidateAttendanceCache()`: Clears the attendance stats cache; called after a successful presence submission (`academic.go`).
- `(am *AcademicManager) CacheStats() AcademicCacheStats`: Returns entry counts for all in-memory caches (`academic.go`).

---

## 9. State Manager (`state.go`)

This file manages disk persistence for recorded attendance keys.

### Key Types

- `PresenceRecord`: Contains metadata for an attended session:
  - `Key string`
  - `CourseName string`
  - `Dosen string`
  - `Time string`
- `StateManager`: Manages in-memory maps and disk synchronization.

### Primary Functions

- `NewExclusiveStateManager(path string) (*StateManager, error)`: Loads existing state and verifies file permissions.
- `(sm *StateManager) Has(key string) bool`: Checks if a key was already recorded.
- `(sm *StateManager) counts(prefix string)` returns the unique attendance total, matching prefix count and pending count under one lock. The first two counts are cached by prefix until the key set changes.
- `(sm *StateManager) AddRecord(records ...PresenceRecord) error`: Adds records and writes atomically to disk.
- `(sm *StateManager) RecordsWithPrefix(prefix string) []PresenceRecord`: Returns records matching a date prefix.
- `(sm *StateManager) AddPending(p PendingSubmission) error`: Queues or updates a failed submission for retry.
- `(sm *StateManager) RemovePending(key string) error`: Drops a queued submission after success or permanent failure.
- `(sm *StateManager) Pending() []PendingSubmission`: Returns queued submissions sorted by first-seen time.

---

## 10. Debug (`debug.go`)

This file handles the `/debug` Telegram command.

### Primary Functions

- `(s *Scanner) handleDebug(ctx context.Context) string`: Formats a full diagnostic report including:
  - Go runtime version, OS, architecture, PID, CPU count, goroutine count.
  - Memory statistics: `Alloc`, `TotalAlloc`, `Sys`, `HeapInuse`, `HeapObjects`, GC cycles.
  - Daemon state: uptime, concurrency, min/max delay and stagger ranges, scan mode, last scan time.
  - Attendance totals, cache counts, partial scans, pending submissions and read acknowledgements.
  - Session status, last successful notification poll and failed notification count.

---

## 11. Telegram Notifier (`telegram.go`)

This file interfaces with the Telegram Bot API.

### Key Types

- `TelegramNotifier`: Manages outgoing alerts and incoming command updates.

### Primary Functions

- `NewTelegramNotifier(client, baseURL, token, chatID) *TelegramNotifier`: Creates the notifier.
- `(tn *TelegramNotifier) SendMessage(ctx, text string) error`: Sends an HTML formatted message.
- `(tn *TelegramNotifier) SendMessageIDs(ctx context.Context, text string) ([]int64, error)`: Sends formatted message chunks and returns their message IDs.
- `(tn *TelegramNotifier) SendMessageIDsWithMarkupToThread(ctx context.Context, text string, markup any, threadID int64) ([]int64, error)`: Sends formatted message chunks with optional Telegram reply markup attached to the final chunk.
- `(tn *TelegramNotifier) EditMessageText(ctx context.Context, messageID int64, text string, markup any) error`: Edits an existing message in-place using Telegram's `editMessageText` endpoint, maintaining inline keyboard buttons.
- `(tn *TelegramNotifier) SendChatAction(ctx context.Context, action string, threadID int64) error`: Broadcasts a chat action status (e.g. typing) to Telegram.
- `(tn *TelegramNotifier) SetInlineKeyboard(buttons [][]InlineButton)`: Configures an interactive inline keyboard (`InlineKeyboardMarkup`) attached to command replies, sending slash commands via `callback_query` without user message echoes.
- `(tn *TelegramNotifier) DeleteMessages(ctx context.Context, messageIDs []int64) error`: Deletes messages in batches of up to 100 using Telegram's `deleteMessages` endpoint.
- `(tn *TelegramNotifier) NotifyPresenceSuccess(ctx, course, lecturer, key, msg) error`: Sends formatted attendance alerts.
- `(tn *TelegramNotifier) NotifyServerError(ctx context.Context, err error) error`: Sends server outage notification.
- `(tn *TelegramNotifier) NotifyServerRecovery(ctx context.Context) error`: Sends server recovery notification.
- `(tn *TelegramNotifier) NotifyAuthFailure(ctx context.Context, err error) error`: Sends authentication failure alert.
- `(tn *TelegramNotifier) NotifyStartup(ctx context.Context, info StartupInfo) error`: Sends daemon boot status and operational metadata alert.
- `(tn *TelegramNotifier) SendDocument(ctx context.Context, filename string, content []byte, caption string, threadID int64) error`: Uploads a document (e.g. CSV export) via Telegram's `sendDocument` endpoint.
- `(tn *TelegramNotifier) StartCommandPoller(ctx, handler)`: Runs the update polling loop. Processes each update before advancing the offset and requesting another batch.

---

## 12. Log Handler (`log.go`)

This file implements a custom `slog.Handler` formatting records for terminal readability.

### Key Types

- `PrettyHandlerOptions`: Configures minimum level and color preferences (`NoColor`, `ForceColor`).
- `PrettyHandler`: Custom `slog.Handler` rendering compact timestamped, color-coded level badges and attributes.

### Primary Functions

- `NewPrettyHandler(w io.Writer, opts *PrettyHandlerOptions) *PrettyHandler`: Instantiates the CLI handler with auto-detected TTY and `NO_COLOR` support. ANSI colors are automatically suppressed when standard output is not a terminal (e.g. piped or Docker without `tty: true`).


---

## 13. Reminder Engine (`reminders.go`)

Sends class and task reminders, a weekly digest and an optional daily agenda, staged task reminders and opt-in academic change alerts. Class reminders use the class start date for deduplication across midnight.

### Key Types

- `ReminderEngine`: Holds references to the academic manager, course manager, auth manager, and notifier, plus a persisted history of successful sends.

### Primary Functions

- `NewReminderEngine(auth, courses, academic, notifier) *ReminderEngine`: Constructs the engine.
- `(re *ReminderEngine) Run(ctx context.Context, interval time.Duration)`: Polls `CheckOnce` on the given interval (default 5 minutes).
- `(re *ReminderEngine) CheckOnce(ctx context.Context) int`: Sends due reminders and returns the count. Honours the current `ReminderSettings` (enabled flags, class lead time, task window, digest day/hour).
- `(re *ReminderEngine) SetSettingsPath(path string)`: Loads persisted settings from `<state>.reminders.json`.
- `(re *ReminderEngine) Settings() ReminderSettings`: Returns a copy of the active settings.
- `(re *ReminderEngine) UpdateSettings(mut func(*ReminderSettings)) error`: Applies and persists a settings change.

Class and digest keys expire after 48 hours. Task keys cover the maximum 336-hour reminder window. Settings live in `settings.go` (`ReminderSettings`).

## Academic changes and Google Calendar

`watch.go` compares independent semester snapshots under the reminder check lock. Failed sources retain their last successful sample. The optional attendance warning uses the per-course data behind `/rekap`.

`google.go` runs a separate worker with a two-minute cycle deadline. It shares agenda reads with Telegram and uses a separate HTTP client for Google OAuth and calendar calls. An ETHOL fetch error aborts synchronization before any calendar writes. The worker never forwards the ETHOL cookie jar to Google.
