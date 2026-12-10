"""One-time import of a proof-of-concept index (FR-047): libraries, releases with their source files, descriptions
and notes. Sources are re-extracted and re-embedded by this service; nothing is taken over that could not be
rebuilt from them, except the hints.

The file is opened read-only and only read with plain SELECTs. Imported libraries are private and belong to the
administrator who ran the import.
"""
from __future__ import annotations

import sqlite3
import time
from pathlib import Path

from ..access.catalog import NAME
from . import extractors as X
from . import langver as LV


def import_poc(db, store, path: str | Path, owner_id: int, progress=lambda text: None) -> dict:
    try:
        src = sqlite3.connect(f"{Path(path).resolve().as_uri()}?mode=ro&immutable=1", uri=True)
        src.row_factory = sqlite3.Row
        src.execute("PRAGMA trusted_schema=OFF")
        tables = {r[0] for r in src.execute("SELECT name FROM sqlite_master WHERE type='table'")}
    except sqlite3.Error:
        raise ValueError("not a readable SQLite database") from None
    if not {"libraries", "versions", "files"} <= tables:
        src.close()
        raise ValueError("not a proof-of-concept index (libraries, versions or files table missing)")
    counts = {"libraries": 0, "releases": 0, "files": 0, "descriptions": 0, "notes": 0, "skipped": []}
    try:
        for lib in src.execute("SELECT id, name, language FROM libraries").fetchall():
            name = lib["name"] if NAME.match(lib["name"] or "") else f"imported-{lib['id']}"
            lang = LV.norm_language(lib["language"] or "java") or "java"
            try:
                X.get(lang)
            except ValueError:
                counts["skipped"].append(f"{name}: no extractor for {lang}")
                continue
            with db.write() as w:
                row = w.execute("SELECT id FROM libraries WHERE owner_id=? AND name=?", (owner_id, name)).fetchone()
                lib_id = row["id"] if row else w.execute(
                    "INSERT INTO libraries(owner_id, name, language, created_at) VALUES(?,?,?,?)",
                    (owner_id, name, lang, time.time())).lastrowid
            counts["libraries"] += 1
            vcols = {r[1] for r in src.execute("PRAGMA table_info(versions)")}
            for ver in src.execute("SELECT * FROM versions WHERE lib_id=? ORDER BY id", (lib["id"],)).fetchall():
                sources = {r["path"]: r["content"] for r in src.execute(
                    "SELECT path, content FROM files WHERE version_id=?", (ver["id"],))}
                if not sources:
                    counts["skipped"].append(f"{name}@{ver['version']}: no stored source files")
                    continue
                progress(f"indexing {name}@{ver['version']} ({len(sources)} files)")
                lv = ver["language_version"] if "language_version" in vcols else None
                store.index_release(lib_id, ver["version"], sources, language_version=lv or None, channel="import",
                                    indexed_by=owner_id, embed=False)
                counts["releases"] += 1
                counts["files"] += len(sources)
            if "summaries" in tables:
                rows = [(r["key"], r["content_hash"], r["text"]) for r in
                        src.execute("SELECT key, content_hash, text FROM summaries")]
                progress(f"importing descriptions for {name}")
                counts["descriptions"] += _summaries(db, store, lib_id, rows, owner_id)
            if "notes" in tables:
                for n in src.execute("SELECT * FROM notes WHERE lib_name=? OR lib_name='' OR lib_name IS NULL",
                                     (lib["name"],)).fetchall():
                    if db.one("SELECT 1 FROM symbols WHERE lib_id=? AND fqn=?", (lib_id, n["fqn"])):
                        store.add_note(lib_id, n["fqn"], n["text"], owner_id, n["author"] or "imported",
                                       version_range=n["version_range"] or "*", kind=n["kind"] or "note")
                        counts["notes"] += 1
            progress(f"embedding {name}")
            store.embed_missing(lib_id)
    finally:
        src.close()
    return counts


def _summaries(db, store, lib_id: int, rows: list[tuple], owner_id: int) -> int:
    """Descriptions whose entry (same key and content) exists in the imported library. Written in one transaction;
    vectors are computed afterwards."""
    have = {(r["key"], r["content_hash"]) for r in
            db.all("SELECT key, content_hash FROM symbols WHERE lib_id=?", (lib_id,))}
    keep = [r for r in rows if (r[0], r[1]) in have and r[2]]
    now = time.time()
    with db.write() as w:
        w.executemany("""INSERT OR REPLACE INTO summaries(lib_id, key, content_hash, text, origin_member_id, model,
                         created_at) VALUES(?,?,?,?,?,'imported',?)""",
                      [(lib_id, k, h, t, owner_id, now) for k, h, t in keep])
        for k, h, _ in keep:
            store._refresh_docs(w, lib_id, "s.key=? AND s.content_hash=?", (k, h))
    return len(keep)
