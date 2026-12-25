# Architecture

This document describes the software design and runtime behavior of the system.

## System Overview

The system is a single binary written in Go.
All domain logic lives in one package: `internal/ethol`.
The program runs as a long-lived service or as a single-scan command.

## Component Diagram

```
+-------------------------------------------------------------------------+
|                              cmd/ethold                                 |
|                               (main.go)                                 |
+------------------------------------+------------------------------------+
                                     |
                                     v
+-------------------------------------------------------------------------+
|                         Scanner (Daemon Loop)                           |
|                                                                         |
|  +------------------+  +------------------+  +-----------------------+  |
|  |  Scan Scheduler  |  |   Worker Pool    |  | Telegram Command Bus  |  |
|  +------------------+  +------------------+  +-----------------------+  |
+----+-------------+--------------+-----------------+----------------+----+
     |             |              |                 |                |
     v             v              v                 v                v
+----------+ +-----------+ +--------------+ +---------------+ +-----------+
|   Auth   | |  Courses  | |   Presence   | |   Academic    | | Telegram  |
| Manager  | |  Manager  | |    Engine    | |    Manager    | | Notifier  |
+----+-----+ +-----+-----+ +------+-------+ +-------+-------+ +-----+-----+
     |             |              |                 |               |
     +-------------+--------------+-----------------+               |
                                  |                                 |
                                  v                                 v
                       +--------------------+             +------------------+
                       |    HTTP Client     |             | Telegram Bot API |
                       | (Cookie Jar + UA)  |             +------------------+
                       +----------+---------+
                                  |
                                  v
                       +--------------------+
                       |     ETHOL PENS     |
                       |    (Remote API)    |
                       +--------------------+
```

## Shared State and Persistence

The system uses a JSON file to store records of submitted attendance.
The `StateManager` component manages this file.
The default path is `attended_keys.json`.

```
+--------------------+      writes to temp file      +--------------------+
|    StateManager    | ----------------------------> |  attended_keys.tmp |
+--------------------+                               +---------+----------+
                                                               |
                                                          atomic rename
                                                               |
                                                               v
                                                     +--------------------+
                                                     | attended_keys.json |
                                                     +--------------------+
```

The file saves three types of data:
- A list of keys for completed attendance checks (`attended_keys`).
- Detailed metadata records (`records`) with time, lecturer, and course name.
- A queue of failed submissions (`pending`) retried on later scan cycles, dropped after 5 attempts or 30 minutes.

The scanner snapshots the retry queue before processing open sessions. Each key goes through either the normal submission path or the pending queue once per scan. New failures wait until a later scan. A retry skips a key already recorded under its raw value or today's dated value. The HTTP client can still retry transient gateway or transport errors. A crash after remote acceptance but before the local save can also lead to a repeated request.

The write operation uses a temporary file and an atomic rename.
A failed write rolls back the corresponding change in memory. The daemon refuses to overwrite an empty or malformed state file. Restore a known-good backup before restarting. On startup and on the first successful save after each WIB midnight, dated records older than 365 days expire along with matching raw keys. Legacy keys without a dated counterpart remain available for duplicate detection.

A failed course check, an unconfirmed submission or a persistence error makes the scan unsuccessful. The error distinguishes a partial result from a failure of every course check. HTTP 200 alone never confirms attendance.

## Data Flow

A normal scan cycle follows these steps:

1. **Check Session:** The `Scanner` calls `AuthManager.EnsureSession()`.
   If the session expired, the manager refreshes or logs in again.
2. **Fetch Courses:** The `Scanner` calls `CourseManager.GetCourses()`.
   The manager returns cached courses or requests the list from ETHOL.
3. **Sort Queue:** The scanner checks the current timetable with `AcademicManager`.
   The scanner puts the active course at the front of the queue.
   The scanner randomizes the order of the other courses.
4. **Inspect Courses:** Workers check each course for an open attendance session.
   Workers add a small pause between checks to avoid rate limits.
5. **Submit Presence:** When a worker finds an open session with a new key:
   - The worker waits for a random delay between 2 and 10 seconds.
   - The worker sends the attendance request to the ETHOL API.
   - The worker saves the key in `StateManager`.
   - The worker sends a notification message through Telegram.

## Concurrency Model

The software uses standard Go concurrency primitives:

- **Worker Pool:** The scanner uses a channel of course items.
  A fixed number of worker goroutines read from this channel.
  The default worker count is 4.
- **Background Tasks:** The daemon waits for the command poller, notifications, reminders and health server to stop before releasing its state lock. Single-pass mode skips these services.
  - The Telegram command poller handles updates in order and saves the offset after each completed command. An interrupted command may be replayed. Consecutive polling failures double the base delay from 3 seconds up to 60 seconds, with ±20% jitter. A successful poll resets the delay. Cancellation interrupts the wait.
  - The reminder engine persists successful sends and retries failed reminders while they remain due.
  - The notification poller checks ETHOL system alerts. On first use it captures unread IDs as a baseline. Later starts restore the most recent 1,000 IDs and any outstanding read acknowledgements. Presence scanning operates independently via schedule windows; `PRESENSI` system notifications are acknowledged without triggering scans or alerts. Task (`TUGAS`) and other alerts are delivered to Telegram before ETHOL is asked to mark them read. A failed send leaves the alert unread for a later poll. A failed acknowledgement is retried separately.
- **Locks:**
  - `sync.RWMutex` guards cached data in `CourseManager` and `AcademicManager`.
  - `sync.Mutex` guards login calls and file write operations.
  - `atomic.Bool` stores the pause state of the scanner.

## Shared reads and persistence

Schedule, task, material, video, exam and announcement requests share a TTL cache per resource. Concurrent misses for the same endpoint wait for the current fetch. Each waiter can cancel independently. A failed fetch leaves the cache empty and a waiter may retry. Course data uses both the course number and schema. The attendance cache has a generation counter so an in-flight fetch cannot repopulate it after a successful submission invalidates it.

Manual and scheduled scans share one locked execution path. Status counts each completed attempt once. Partial failures increment both the failure and partial counters. The state manager reuses sorted attendance keys until an addition or expiry and encodes the records map under the write lock, preserving rollback on save failures. Legacy entries without metadata may appear as key-only records in the next JSON snapshot.

### Academic API failures

The academic list cache validates key fields before accepting new data. Three failed loads for the same URL pause further attempts for one minute. A single in-flight request tests recovery. Cancellations and authorization failures do not open the circuit. Session-aware callers refresh and retry once. Materials and videos can be displayed independently with an explicit warning for the unavailable part.

After three failed notification polls, ETHOLD attempts one outage message and backs off to at least a one-minute base interval with jitter. A successful poll triggers a recovery message if the outage alert was delivered. This is independent of automatic attendance.
