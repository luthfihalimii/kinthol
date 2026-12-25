"""Compare durable single-row changes with the JSON snapshot benchmark."""
import sqlite3
import statistics
import tempfile
import time
from pathlib import Path

with tempfile.TemporaryDirectory() as directory:
    db = sqlite3.connect(Path(directory) / "state.db")
    try:
        db.execute("PRAGMA journal_mode=WAL")
        db.execute("PRAGMA synchronous=FULL")
        db.execute("CREATE TABLE records (key TEXT PRIMARY KEY, course TEXT, lecturer TEXT, clock TEXT)")
        with db:
            db.executemany(
                "INSERT INTO records VALUES (?, ?, ?, ?)",
                ((f"key_{i:05}", "Pemrograman Web Lanjut", "Dr. Dosen Pengampu, S.Kom., M.T.", "08:00")
                 for i in range(100_000)),
            )
        elapsed = []
        for i in range(101):
            start = time.perf_counter_ns()
            with db:
                db.execute("UPDATE records SET clock=? WHERE key='key_00000'", (f"10:{i % 60:02}",))
            elapsed.append(time.perf_counter_ns() - start)
        assert db.execute("SELECT count(*) FROM records").fetchone() == (100_000,)
        assert db.execute("SELECT clock FROM records WHERE key='key_00000'").fetchone() == ("10:40",)
        print(f"SQLite {sqlite3.sqlite_version} median {statistics.median(elapsed[1:]) / 1e6:.3f} ms/update")
    finally:
        db.close()
