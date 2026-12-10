"""Indexing jobs: bulk work (an archive, a fetch from a Git host, an import) that must not slow down lookups.

A job is a row plus, for archives, a payload file in the data directory. It runs in a separate worker process
(`python -m atlas.index.worker <id>`), one at a time, so parsing and embedding never hold the serving process's
interpreter. Tests set `jobs_inline` and run the same function in-process.

A release is written in one transaction (index/store.py): a job that fails leaves the index as it was.
"""
from __future__ import annotations

import json
import os
import queue
import subprocess
import sys
import threading
import time
from pathlib import Path

from . import forge
from .archive import ArchiveError, read_archive

KINDS = ("index", "git_fetch", "import")


def jobs_dir(settings) -> Path:
    d = settings.data_dir / "jobs"
    d.mkdir(parents=True, exist_ok=True)
    return d


def payload_path(settings, job_id: int) -> Path:
    return jobs_dir(settings) / f"{int(job_id)}.bin"


def view(db, job_id: int) -> dict | None:
    r = db.one("SELECT * FROM jobs WHERE id=?", (job_id,))
    if r is None:
        return None
    return {"id": r["id"], "kind": r["kind"], "library_id": r["library_id"], "version": r["version"],
            "status": r["status"], "progress": r["progress"], "counts": json.loads(r["counts_json"] or "{}"),
            "error": r["error"], "created_by": r["created_by"], "created_at": r["created_at"],
            "finished_at": r["finished_at"]}


def _set(db, job_id: int, **fields) -> None:
    cols = ", ".join(f"{k}=?" for k in fields)
    with db.write() as w:
        w.execute(f"UPDATE jobs SET {cols} WHERE id=?", (*fields.values(), job_id))


def run_job(db, store, settings, job_id: int, egress=None, vault=None) -> None:
    """Do one job to the end. Used by the worker process and, inline, by tests."""
    job = db.one("SELECT * FROM jobs WHERE id=?", (job_id,))
    if job is None or job["status"] not in ("queued", "running"):
        return
    spec = json.loads(job["spec_json"] or "{}")
    payload = payload_path(settings, job_id)
    _set(db, job_id, status="running", progress="reading")
    try:
        if job["kind"] == "import":
            from .importer import import_poc
            counts = import_poc(db, store, payload, job["created_by"], progress=lambda p: _set(db, job_id, progress=p))
        else:
            lib = db.one("SELECT language FROM libraries WHERE id=?", (job["library_id"],))
            if lib is None:
                raise ValueError("the library no longer exists")
            if job["kind"] == "git_fetch":
                link = db.one("SELECT url, token_enc FROM source_links WHERE library_id=?", (job["library_id"],))
                if link is None:
                    raise ValueError("the library has no linked repository")
                _set(db, job_id, progress="fetching")
                fetch_status = "failed"
                try:
                    repo = forge.parse_repo_url(egress, link["url"])
                    data = forge.fetch_archive(egress, repo, spec["ref"], vault.decrypt(link["token_enc"]),
                                               settings.limits.archive_mb << 20)
                    fetch_status = "ok"
                except ValueError as e:
                    fetch_status = str(e)[:200]
                    raise
                finally:
                    with db.write() as w:
                        w.execute("UPDATE source_links SET last_fetch_at=?, last_fetch_status=? WHERE library_id=?",
                                  (time.time(), fetch_status, job["library_id"]))
                strip_root = True
            else:
                data = payload.read_bytes()
                strip_root = bool(spec.get("strip_root"))
            sources, build, report = read_archive(data, lib["language"], settings.limits, strip_root=strip_root)
            del data
            if not sources:
                raise ValueError("the archive contains no source files of the library's language")
            _set(db, job_id, progress=f"indexing {len(sources)} files")
            out = store.index_release(job["library_id"], job["version"], sources, build_files=build,
                                      language_version=spec.get("language_version") or None,
                                      channel=spec.get("channel", "upload"), source_ref=spec.get("source_ref"),
                                      indexed_by=job["created_by"])
            counts = {k: out[k] for k in ("files", "symbols", "new_entries", "reused_from_other_versions",
                                          "removed_entries", "callsites", "callsites_resolved", "embedded",
                                          "language_version", "language_version_source", "seconds")}
            counts["skipped"] = report["skipped"]
            counts["skipped_total"] = report["skipped_total"]
        _set(db, job_id, status="done", progress="done", counts_json=json.dumps(counts), finished_at=time.time())
    except (ValueError, ArchiveError) as e:
        _set(db, job_id, status="failed", progress="failed", error=str(e)[:500], finished_at=time.time())
    except Exception as e:   # unexpected: say that it failed, not how (details belong in the log)
        _set(db, job_id, status="failed", progress="failed", error=f"internal error ({type(e).__name__})",
             finished_at=time.time())
        raise
    finally:
        try:
            payload.unlink(missing_ok=True)
        except OSError:
            pass


class Jobs:
    def __init__(self, ctx):
        self.ctx = ctx
        self._queue: queue.Queue[int] = queue.Queue()
        self._thread: threading.Thread | None = None
        self._lock = threading.Lock()
        # jobs a previous process left unfinished cannot be resumed (their worker is gone)
        with ctx.db.write() as w:
            w.execute("UPDATE jobs SET status='failed', error='interrupted by a restart', finished_at=? "
                      "WHERE status IN ('queued','running')", (time.time(),))
        for f in jobs_dir(ctx.settings).glob("*.bin"):
            try:
                f.unlink()
            except OSError:
                pass

    def submit(self, kind: str, library_id: int | None, version: str | None, spec: dict, created_by: int,
               payload: bytes | None = None) -> int:
        db = self.ctx.db
        with db.write() as w:
            if library_id is not None and w.execute(
                    "SELECT 1 FROM jobs WHERE library_id=? AND version=? AND status IN ('queued','running')",
                    (library_id, version)).fetchone():
                raise ValueError("this release is already being indexed")
            if w.execute("SELECT COUNT(*) FROM jobs WHERE status IN ('queued','running')").fetchone()[0] >= 20:
                raise ValueError("too many indexing jobs are waiting: try again in a moment")
            job_id = w.execute("""INSERT INTO jobs(kind, library_id, version, status, spec_json, created_by, created_at)
                                  VALUES(?,?,?,'queued',?,?,?)""",
                               (kind, library_id, version, json.dumps(spec), created_by, time.time())).lastrowid
        if payload is not None:
            payload_path(self.ctx.settings, job_id).write_bytes(payload)
        if self.ctx.settings.jobs_inline:
            try:
                run_job(db, self.ctx.store, self.ctx.settings, job_id, self.ctx.egress, self.ctx.vault)
            except Exception:
                pass   # recorded on the job
        else:
            self._queue.put(job_id)
            self._ensure_thread()
        return job_id

    def _ensure_thread(self) -> None:
        with self._lock:
            if self._thread is None or not self._thread.is_alive():
                self._thread = threading.Thread(target=self._drain, name="atlas-jobs", daemon=True)
                self._thread.start()

    def _drain(self) -> None:
        while True:
            try:
                job_id = self._queue.get(timeout=30)
            except queue.Empty:
                return
            try:
                proc = subprocess.run([sys.executable, "-m", "atlas.index.worker", str(job_id)],
                                      env=dict(os.environ), capture_output=True, timeout=3600)
                failed = proc.returncode != 0
            except (subprocess.TimeoutExpired, OSError):
                failed = True
            if failed:
                r = self.ctx.db.one("SELECT status FROM jobs WHERE id=?", (job_id,))
                if r is not None and r["status"] in ("queued", "running"):
                    _set(self.ctx.db, job_id, status="failed", progress="failed", error="the indexing worker stopped",
                         finished_at=time.time())
                try:
                    payload_path(self.ctx.settings, job_id).unlink(missing_ok=True)
                except OSError:
                    pass
