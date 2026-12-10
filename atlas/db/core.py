"""SQLite access: one writer connection behind a lock, one read-only connection per thread, forward-only migrations.

WAL mode lets readers go on while a write (an indexing job in a worker process, a grant change) is committed.
"""
from __future__ import annotations

import sqlite3
import threading
import time
from contextlib import contextmanager
from pathlib import Path

MIGRATIONS = Path(__file__).parent / "migrations"


def _connect(path: Path, readonly: bool = False) -> sqlite3.Connection:
    if readonly:
        db = sqlite3.connect(f"{path.as_uri()}?mode=ro", uri=True, check_same_thread=False, timeout=30)
    else:
        db = sqlite3.connect(str(path), check_same_thread=False, timeout=30, isolation_level=None)
    db.row_factory = sqlite3.Row
    db.execute("PRAGMA foreign_keys=ON")
    db.execute("PRAGMA busy_timeout=30000")
    if not readonly:
        db.execute("PRAGMA journal_mode=WAL")
        db.execute("PRAGMA synchronous=NORMAL")
    return db


_tuned: bool | None = None


def tune_sqlite() -> bool:
    """Turn off SQLite's memory statistics for this process. Call once at start, before any connection is open.

    With statistics on (the default build) every allocation takes one process-wide lock, and keyword searches from
    several threads queue behind each other: measured on 500,000 entries, ten concurrent keyword queries took 2.0 s
    each with it and 0.19 s without. The setting is SQLite's documented `sqlite3_config(SQLITE_CONFIG_MEMSTATUS, 0)`;
    Python offers no way to set it, so the already loaded library is called directly. If the library cannot be
    found, nothing changes and the service works as before, only slower under load."""
    global _tuned
    if _tuned is not None:
        return _tuned
    _tuned = False
    try:
        import ctypes
        import os
        import sys

        import _sqlite3
        if sys.platform == "win32":
            lib = ctypes.CDLL(os.path.join(os.path.dirname(_sqlite3.__file__), "sqlite3.dll"))
        else:
            lib = ctypes.CDLL(None)          # the process itself: the library _sqlite3 is linked against
            if not hasattr(lib, "sqlite3_config"):
                import ctypes.util
                lib = ctypes.CDLL(ctypes.util.find_library("sqlite3") or "libsqlite3.so.0")
        lib.sqlite3_config.restype = ctypes.c_int
        if lib.sqlite3_shutdown() == 0:
            _tuned = lib.sqlite3_config(9, ctypes.c_int(0)) == 0      # 9 = SQLITE_CONFIG_MEMSTATUS
        lib.sqlite3_initialize()
    except Exception:
        _tuned = False
    return _tuned


class Database:
    def __init__(self, path: str | Path):
        self.path = Path(path)
        self.path.parent.mkdir(parents=True, exist_ok=True)
        self._writer = _connect(self.path)
        self._lock = threading.RLock()
        self._local = threading.local()
        self._depth = 0
        self.migrate()

    # ------------------------------------------------------------------ migrations
    def migrate(self) -> list[str]:
        """Apply migrations that have not run yet, each in its own transaction. Data is never dropped to upgrade."""
        with self._lock:
            self._writer.execute("CREATE TABLE IF NOT EXISTS schema_migrations(version TEXT PRIMARY KEY, applied_at REAL)")
            done = {r[0] for r in self._writer.execute("SELECT version FROM schema_migrations")}
            applied = []
            for f in sorted(MIGRATIONS.glob("*.sql")):
                if f.stem in done:
                    continue
                sql = f.read_text(encoding="utf-8")
                try:
                    self._writer.executescript("BEGIN IMMEDIATE;\n" + sql)
                    self._writer.execute("INSERT INTO schema_migrations(version, applied_at) VALUES(?,?)",
                                         (f.stem, time.time()))
                    self._writer.execute("COMMIT")
                except Exception:
                    if self._writer.in_transaction:
                        self._writer.execute("ROLLBACK")
                    raise
                applied.append(f.stem)
            return applied

    # ------------------------------------------------------------------ access
    @contextmanager
    def write(self):
        """A write transaction on the single writer connection. Re-entrant: nested blocks join the outer one."""
        with self._lock:
            outer = self._depth == 0
            if outer:
                self._writer.execute("BEGIN IMMEDIATE")
            self._depth += 1
            try:
                yield self._writer
            except BaseException:
                self._depth -= 1
                if outer and self._writer.in_transaction:
                    self._writer.execute("ROLLBACK")
                raise
            else:
                self._depth -= 1
                if outer:
                    self._writer.execute("COMMIT")

    def read(self) -> sqlite3.Connection:
        """This thread's read-only connection. It cannot change the database, whatever is executed on it."""
        db = getattr(self._local, "db", None)
        if db is None:
            db = self._local.db = _connect(self.path, readonly=True)
        return db

    def one(self, sql: str, args: tuple = ()):
        return self.read().execute(sql, args).fetchone()

    def all(self, sql: str, args: tuple = ()) -> list:
        return self.read().execute(sql, args).fetchall()

    def backup(self, target: str | Path) -> None:
        """Consistent snapshot of the whole state into one file (online backup)."""
        dst = sqlite3.connect(str(target))
        try:
            with self._lock:
                self._writer.backup(dst)
        finally:
            dst.close()

    def close(self) -> None:
        """Close this thread's reader first, then the writer: the last connection to close folds the write-ahead
        log into the database file, and a read-only connection cannot do that."""
        db = getattr(self._local, "db", None)
        if db is not None:
            db.close()
            self._local.db = None
        with self._lock:
            try:
                self._writer.execute("PRAGMA wal_checkpoint(TRUNCATE)")
            except sqlite3.Error:
                pass
            self._writer.close()
