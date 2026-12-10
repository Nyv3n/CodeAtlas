"""The index: extracted facts per library and release, keyword tables, vectors, and the hints stored beside them.

Carried over from the proof of concept's store, on the hosted schema:
- every entry belongs to a library (`lib_id`); nothing is looked up across libraries by name,
- one full-text table per library (`fts_<id>`), so keyword statistics never mix libraries,
- sources arrive as text (`{relative path: content}`), never as a path on this machine,
- a release is built inside one write transaction and is visible only when complete.
"""
from __future__ import annotations

import hashlib
import json
import re
import tempfile
import threading
import time
from pathlib import Path

import numpy as np

from . import extractors as X
from . import langver as LV
from .linking import (context_text, deprecation, index_callsites, split_ident, symbol_key,  # noqa: F401
                      version_key)
from .model import TYPE_KINDS, Symbol

BUILD_FILES = ("build.gradle", "build.gradle.kts", "pom.xml", "Directory.Build.props")
VECTOR_CACHE_BYTES = 1 << 30   # float32 matrices kept in memory, least recently used dropped first


def is_build_file(path: str) -> bool:
    name = path.rsplit("/", 1)[-1]
    return name in BUILD_FILES or name.lower().endswith(".csproj")


def fts_table(lib_id: int) -> str:
    return f"fts_{int(lib_id)}"


class Store:
    def __init__(self, database, embedder=None):
        self.database = database
        self.embedder = embedder
        self._vec: dict[int, tuple[int, np.ndarray, np.ndarray]] = {}   # lib_id -> (index_gen, ids, matrix)
        self._vec_lock = threading.Lock()
        self._sizes: dict[int, tuple[int, int]] = {}   # release id -> (library generation, entries)
        self._masks: dict[int, tuple[int, np.ndarray]] = {}   # release id -> (generation, rows of the matrix in it)

    @property
    def db(self):
        """This thread's read-only connection."""
        return self.database.read()

    # ------------------------------------------------------------------ releases
    def versions(self, lib_id: int, ready_only: bool = True) -> list:
        rows = self.db.execute("SELECT * FROM versions WHERE lib_id=?" + (" AND status='ready'" if ready_only else ""),
                               (lib_id,)).fetchall()
        return sorted(rows, key=lambda r: version_key(r["version"]))

    def pick_version(self, lib_id: int, language: str, language_version=None):
        """The release of a library to use when none is named: the one closest to the target language version that
        does not need a newer language, else the newest (index/langver.py)."""
        target = LV.parse_version(language, language_version) if language_version else None
        return LV.pick_release(self.versions(lib_id), language, target, key=lambda v: version_key(v["version"]))

    def release_language(self, version_ids) -> dict[int, tuple[str, str | None]]:
        ids = ",".join(str(int(i)) for i in version_ids) or "-1"
        return {r[0]: (r[1], r[2]) for r in self.db.execute(
            f"SELECT v.id, l.language, v.language_version FROM versions v JOIN libraries l ON l.id=v.lib_id "
            f"WHERE v.id IN ({ids})")}

    def release_size(self, version_id: int) -> int:
        """Number of entries of a release, remembered until its library changes."""
        r = self.db.execute("""SELECT v.lib_id, l.index_gen FROM versions v JOIN libraries l ON l.id=v.lib_id
                               WHERE v.id=?""", (version_id,)).fetchone()
        if r is None:
            return 0
        hit = self._sizes.get(version_id)
        if hit is None or hit[0] != r["index_gen"]:
            n = self.db.execute("SELECT COUNT(*) FROM symbol_versions WHERE version_id=?", (version_id,)).fetchone()[0]
            if len(self._sizes) > 10_000:
                self._sizes.clear()
            hit = self._sizes[version_id] = (r["index_gen"], n)
        return hit[1]

    def vector_mask(self, lib_id: int, version_id: int) -> np.ndarray:
        """For each row of the library's vector matrix: does that entry exist in this release? Remembered until
        the library changes."""
        ids, _ = self.vectors(lib_id)
        gen = self.db.execute("SELECT index_gen FROM libraries WHERE id=?", (lib_id,)).fetchone()
        gen = gen[0] if gen else -1
        hit = self._masks.get(version_id)
        if hit is None or hit[0] != gen or len(hit[1]) != len(ids):
            own = np.fromiter((r[0] for r in self.db.execute(
                "SELECT symbol_id FROM symbol_versions WHERE version_id=?", (version_id,))), dtype=np.int64)
            if len(self._masks) > 2_000:
                self._masks.clear()
            hit = self._masks[version_id] = (gen, np.isin(ids, own))
        return hit[1]

    def versions_of(self, symbol_id: int) -> list[str]:
        rows = self.db.execute("""SELECT v.version FROM symbol_versions sv JOIN versions v ON v.id=sv.version_id
                                  WHERE sv.symbol_id=? AND v.status='ready'""", (symbol_id,)).fetchall()
        return sorted((r[0] for r in rows), key=version_key)

    def set_language_version(self, lib_id: int, version: str, language_version, source: str = "declared") -> dict:
        row = self.db.execute("""SELECT v.id, l.language FROM versions v JOIN libraries l ON l.id=v.lib_id
                                 WHERE l.id=? AND v.version=?""", (lib_id, version)).fetchone()
        if row is None:
            raise ValueError(f"version {version} is not indexed")
        lv = LV.canonical(row["language"], language_version)
        if lv is None:
            raise ValueError(f"not a language version: {language_version!r}")
        with self.database.write() as w:
            w.execute("UPDATE versions SET language_version=?, language_version_source=? WHERE id=?",
                      (lv, source, row["id"]))
        return {"version": version, "language": row["language"], "language_version": lv, "source": source}

    # ------------------------------------------------------------------ indexing
    def index_release(self, lib_id: int, version: str, sources: dict[str, str], *, build_files: dict | None = None,
                      language_version=None, channel: str = "upload", source_ref: str | None = None,
                      indexed_by: int | None = None, embed: bool = True) -> dict:
        """(Re)build one release from {relative path: file text}, replacing it if it exists. Entries are matched by
        content hash, so unchanged code keeps its entry and vector; entries no release uses any more are pruned.
        The release is written in one transaction: other readers see the old state or the new one, never a mix."""
        t0 = time.time()
        lib = self.db.execute("SELECT id, language FROM libraries WHERE id=?", (lib_id,)).fetchone()
        if lib is None:
            raise ValueError("unknown library")
        language = lib["language"]
        ext = X.get(language)
        if language_version is not None and LV.canonical(language, language_version) is None:
            raise ValueError(f"not a language version: {language_version!r}")
        sources = {p: t for p, t in sources.items() if ext.handles(p)}
        # parsing is the slow part and needs no lock: do it before the write transaction
        facts = [ext.parse_source(text.encode("utf-8"), rel) for rel, text in sorted(sources.items())]
        with self.database.write() as cur:
            report = self._write_release(cur, lib_id, language, ext, version, sources, facts, build_files or {},
                                         language_version, channel, source_ref, indexed_by)
        report["embedded"] = self.embed_missing(lib_id) if embed and self.embedder is not None else 0
        report["seconds"] = round(time.time() - t0, 2)
        return report

    def index_files(self, lib_id: int, version: str, files: dict[str, str], deleted: list[str] | tuple = (),
                    **kw) -> dict:
        """Update single files of a release (creating it if needed). The other files come from the index itself, so
        the whole release is re-linked and calls between files still resolve; only new or changed entries are
        inserted and embedded."""
        ver = self.db.execute("SELECT id FROM versions WHERE lib_id=? AND version=?", (lib_id, version)).fetchone()
        sources = {r["path"]: r["content"] for r in self.db.execute(
            "SELECT path, content FROM files WHERE version_id=?", (ver["id"],))} if ver else {}
        sources.update(files)
        for p in deleted:
            sources.pop(p, None)
        out = self.index_release(lib_id, version, sources, **kw)
        out["changed_files"] = sorted(set(files) | set(deleted))
        return out

    def _write_release(self, cur, lib_id, language, ext, version, sources, facts, build_files, language_version,
                       channel, source_ref, indexed_by) -> dict:
        cur.execute(f"CREATE VIRTUAL TABLE IF NOT EXISTS {fts_table(lib_id)} "
                    "USING fts5(name_words, signature, doc, context, tokenize='porter')")
        old = cur.execute("SELECT id, language_version FROM versions WHERE lib_id=? AND version=?",
                          (lib_id, version)).fetchone()
        if language_version is not None:
            lv, lv_src = LV.canonical(language, language_version), "declared"
        elif old is not None and old["language_version"]:
            lv, lv_src = None, None   # keep what the release has
        else:
            lv, lv_src = detect_language_version(language, sources, build_files)
        before = set()
        now = time.time()
        if old:
            ver_id = old["id"]
            before = {r[0] for r in cur.execute("""SELECT s.key FROM symbol_versions sv JOIN symbols s ON s.id=sv.symbol_id
                                                    WHERE sv.version_id=?""", (ver_id,))}
            for t in ("symbol_versions", "callsites", "files"):
                cur.execute(f"DELETE FROM {t} WHERE version_id=?", (ver_id,))
            cur.execute("UPDATE versions SET indexed_at=?, status='ready', channel=?, source_ref=?, indexed_by=? WHERE id=?",
                        (now, channel, source_ref, indexed_by, ver_id))
            if lv is not None:
                cur.execute("UPDATE versions SET language_version=?, language_version_source=? WHERE id=?",
                            (lv, lv_src, ver_id))
        else:
            ver_id = cur.execute(
                """INSERT INTO versions(lib_id, version, status, indexed_at, language_version,
                   language_version_source, channel, source_ref, indexed_by) VALUES(?,?,'ready',?,?,?,?,?,?)""",
                (lib_id, version, now, lv, lv_src, channel, source_ref, indexed_by)).lastrowid
        cur.executemany("INSERT INTO files(version_id, path, content) VALUES(?,?,?)",
                        [(ver_id, rel, text) for rel, text in sorted(sources.items())])
        existing = {(r["key"], r["content_hash"]): r["id"] for r in
                    cur.execute("SELECT id, key, content_hash FROM symbols WHERE lib_id=?", (lib_id,)).fetchall()}

        all_syms: list[Symbol] = [s for f in facts for s in f.symbols]
        file_text = {rel: text.replace("\r\n", "\n").splitlines() for rel, text in sources.items()}
        type_docs = {(s.package, s.type_path): s for s in all_syms if s.kind in TYPE_KINDS}
        member_names: dict[tuple[str, str], list[str]] = {}
        annotated_by: dict[str, list[str]] = {}
        for s in all_syms:
            if s.kind not in TYPE_KINDS and s.visibility in ("public", "protected"):
                member_names.setdefault((s.package, s.owner), []).append(s.name)
            for a in s.annotations:
                annotated_by.setdefault(re.sub(r"\(.*", "", a).lstrip("@").split(".")[-1], []).append(s.name)
        for names in annotated_by.values():
            names.sort()   # independent of file order
        ids: dict[int, int] = {}
        new_syms = 0
        fts = fts_table(lib_id)
        for s in all_syms:
            owner_sym = type_docs.get((s.package, s.owner))
            ctx = context_text(s, owner_sym)
            if s.kind in TYPE_KINDS:
                names = member_names.get((s.package, s.type_path), [])
                if names:
                    ctx += ". members " + " ".join(dict.fromkeys(split_ident(n) for n in names[:40]))
                if s.name in annotated_by:
                    ctx += f". annotation used on {len(annotated_by[s.name])} declarations: " + " ".join(annotated_by[s.name][:8])
            dep = deprecation(ext, s, file_text.get(s.file, []), type_docs)
            key = symbol_key(s)
            row = (s.kind, s.package, s.owner, s.name, s.fqn, s.signature(), " ".join(s.modifiers), s.visibility,
                   int(s.is_static), s.return_type, json.dumps([p.__dict__ for p in s.params]), json.dumps(s.throws),
                   json.dumps(s.extends), s.javadoc, s.source, json.dumps(s.calls), ctx, json.dumps(s.annotations), dep)
            h = hashlib.sha1(json.dumps(row).encode()).hexdigest()
            sid = existing.get((key, h))
            if sid is None:
                ins = cur.execute(
                    """INSERT INTO symbols(lib_id, key, content_hash, kind, package, owner, name, fqn, signature,
                       modifiers, visibility, is_static, return_type, params, throws, extends, javadoc, source, calls,
                       search_text, annotations, deprecated) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)""",
                    (lib_id, key, h) + row)
                sid = existing[(key, h)] = ins.lastrowid
                new_syms += 1
                cur.execute(f"INSERT INTO {fts}(rowid, name_words, signature, doc, context) VALUES(?,?,?,?,?)",
                            (sid, split_ident(f"{s.owner} {s.name}") + " " + s.name, s.signature(),
                             self._fts_doc(cur, lib_id, key, h, s.javadoc), ctx))
            ids[id(s)] = sid
            cur.execute("INSERT OR IGNORE INTO symbol_versions(symbol_id, version_id, file, line_start, line_end) "
                        "VALUES(?,?,?,?,?)", (sid, ver_id, s.file, s.line_start, s.line_end))

        resolved, total = index_callsites(cur, ver_id, facts, all_syms, ids)
        cur.execute("""UPDATE symbol_versions SET usage_count=(SELECT COUNT(*) FROM callsites c
                       WHERE c.symbol_id=symbol_versions.symbol_id AND c.version_id=?) WHERE version_id=?""",
                    (ver_id, ver_id))
        pruned = self._prune_orphans(cur, lib_id)
        cur.execute("UPDATE libraries SET index_gen=index_gen+1 WHERE id=?", (lib_id,))
        n_unique = len(set(ids.values()))
        lvr = cur.execute("SELECT language_version, language_version_source FROM versions WHERE id=?",
                          (ver_id,)).fetchone()
        # public entries this release did not have before (a method just written): what hints link searches to
        added = [{"key": symbol_key(s), "fqn": s.fqn, "kind": s.kind, "name": s.name, "owner": s.owner,
                  "javadoc": s.javadoc, "id": ids[id(s)]} for s in all_syms
                 if s.visibility in ("public", "protected") and symbol_key(s) not in before]
        return {"version": version, "language": language, "language_version": lvr[0],
                "language_version_source": lvr[1], "files": len(facts), "symbols": len(all_syms),
                "new_entries": new_syms, "reused_from_other_versions": n_unique - new_syms,
                "removed_entries": pruned, "callsites": total, "callsites_resolved": resolved, "added": added}

    def delete_version(self, lib_id: int, version: str) -> bool:
        with self.database.write() as cur:
            n = cur.execute("DELETE FROM versions WHERE lib_id=? AND version=?", (lib_id, version)).rowcount
            if n:
                self._prune_orphans(cur, lib_id)
                cur.execute("UPDATE libraries SET index_gen=index_gen+1 WHERE id=?", (lib_id,))
        return bool(n)

    def delete_library(self, lib_id: int) -> None:
        """Remove a library with everything that belongs to it (releases, entries, vectors, hints, keyword table)."""
        with self.database.write() as cur:
            cur.execute(f"DROP TABLE IF EXISTS {fts_table(lib_id)}")
            cur.execute("DELETE FROM libraries WHERE id=?", (lib_id,))
        with self._vec_lock:
            self._vec.pop(lib_id, None)

    def _prune_orphans(self, cur, lib_id: int) -> int:
        """Delete entries (with their keyword rows and vectors) that no release contains any more."""
        orphans = [r[0] for r in cur.execute(
            "SELECT id FROM symbols WHERE lib_id=? AND id NOT IN (SELECT symbol_id FROM symbol_versions)",
            (lib_id,)).fetchall()]
        fts = fts_table(lib_id)
        if orphans and cur.execute("SELECT 1 FROM sqlite_master WHERE name=?", (fts,)).fetchone():
            cur.executemany(f"DELETE FROM {fts} WHERE rowid=?", [(i,) for i in orphans])
        cur.executemany("DELETE FROM symbols WHERE id=?", [(i,) for i in orphans])   # vectors go by cascade
        return len(orphans)

    # ------------------------------------------------------------------ vectors
    def missing_embeddings(self, lib_id: int) -> int:
        return self.db.execute("""SELECT COUNT(*) FROM symbols WHERE lib_id=? AND visibility IN ('public','protected')
                                  AND id NOT IN (SELECT symbol_id FROM embeddings WHERE lib_id=?)""",
                               (lib_id, lib_id)).fetchone()[0]

    def embed_missing(self, lib_id: int, batch: int = 256) -> int:
        """Embed public and protected entries that have no vector yet; unchanged entries keep theirs. The model runs
        outside the write lock, vectors are committed in batches."""
        if self.embedder is None:
            return 0
        rows = self.db.execute(
            """SELECT id FROM symbols WHERE lib_id=? AND visibility IN ('public','protected')
               AND id NOT IN (SELECT symbol_id FROM embeddings WHERE lib_id=?)""", (lib_id, lib_id)).fetchall()
        ids = [r[0] for r in rows]
        for i in range(0, len(ids), batch):
            chunk = ids[i:i + batch]
            vecs = self.embedder.embed([self.embed_text(s) for s in chunk])
            with self.database.write() as w:
                w.executemany("INSERT OR REPLACE INTO embeddings(symbol_id, lib_id, vec) VALUES(?,?,?)",
                              [(s, lib_id, np.asarray(v, dtype=np.float16).tobytes()) for s, v in zip(chunk, vecs)
                               if w.execute("SELECT 1 FROM symbols WHERE id=?", (s,)).fetchone()])
                w.execute("UPDATE libraries SET index_gen=index_gen+1 WHERE id=?", (lib_id,))
        return len(ids)

    def vectors(self, lib_id: int) -> tuple[np.ndarray, np.ndarray]:
        """(entry ids, unit-length float32 matrix) of one library, cached until the library changes."""
        gen = self.db.execute("SELECT index_gen FROM libraries WHERE id=?", (lib_id,)).fetchone()
        gen = gen[0] if gen else -1
        with self._vec_lock:
            hit = self._vec.get(lib_id)
            if hit is not None and hit[0] == gen:
                self._vec[lib_id] = self._vec.pop(lib_id)   # most recently used last
                return hit[1], hit[2]
        rows = self.db.execute("SELECT symbol_id, vec FROM embeddings WHERE lib_id=?", (lib_id,)).fetchall()
        if rows:
            ids = np.array([r[0] for r in rows], dtype=np.int64)
            mat = np.vstack([np.frombuffer(r[1], dtype=np.float16) for r in rows]).astype(np.float32)
            mat /= np.linalg.norm(mat, axis=1, keepdims=True) + 1e-9
        else:
            ids, mat = np.zeros(0, dtype=np.int64), np.zeros((0, 1), dtype=np.float32)
        with self._vec_lock:
            self._vec[lib_id] = (gen, ids, mat)
            total = sum(m.nbytes for _, _, m in self._vec.values())
            for k in list(self._vec):
                if total <= VECTOR_CACHE_BYTES or k == lib_id:
                    continue
                total -= self._vec.pop(k)[2].nbytes
        return ids, mat

    # ------------------------------------------------------------------ hints: descriptions and query aliases
    def summary(self, symbol_id: int) -> str | None:
        r = self.db.execute("""SELECT d.text FROM symbols s JOIN summaries d
                               ON d.lib_id=s.lib_id AND d.key=s.key AND d.content_hash=s.content_hash
                               WHERE s.id=?""", (symbol_id,)).fetchone()
        return r[0] if r else None

    @staticmethod
    def _aliases(conn, lib_id: int, key: str) -> list[str]:
        rows = conn.execute("SELECT query FROM query_links WHERE lib_id=? AND key=? AND query<>'' ORDER BY ts",
                            (lib_id, key)).fetchall()
        return list(dict.fromkeys(r[0].strip() for r in rows))[:12]

    def _fts_doc(self, conn, lib_id: int, key: str, content_hash: str, javadoc: str | None) -> str:
        """The keyword-indexed 'doc' column: the doc comment, the description, and the queries this entry answered."""
        d = conn.execute("SELECT text FROM summaries WHERE lib_id=? AND key=? AND content_hash=?",
                         (lib_id, key, content_hash)).fetchone()
        al = self._aliases(conn, lib_id, key)
        return "\n".join(x for x in ((javadoc or "").strip(), d[0] if d else "",
                                     ("searched for as: " + " | ".join(al)) if al else "") if x)

    def _refresh_docs(self, cur, lib_id: int, where: str, args: tuple) -> None:
        """Rebuild the keyword doc of the matching entries and drop their vectors (embedded again right after)."""
        fts = fts_table(lib_id)
        for r in cur.execute(f"SELECT id, key, content_hash, javadoc FROM symbols s WHERE s.lib_id=? AND {where}",
                             (lib_id, *args)).fetchall():
            cur.execute(f"UPDATE {fts} SET doc=? WHERE rowid=?",
                        (self._fts_doc(cur, lib_id, r["key"], r["content_hash"], r["javadoc"]), r["id"]))
            cur.execute("DELETE FROM embeddings WHERE symbol_id=?", (r["id"],))
        cur.execute("UPDATE libraries SET index_gen=index_gen+1 WHERE id=?", (lib_id,))

    def embed_text(self, symbol_id: int) -> str:
        """What an entry's vector is made from: the queries it answered and its description first, then the facts."""
        r = self.db.execute("SELECT search_text, key, lib_id FROM symbols WHERE id=?", (symbol_id,)).fetchone()
        d = self.summary(symbol_id)
        al = self._aliases(self.db, r["lib_id"], r["key"])
        head = " ".join(x for x in (("Used for: " + "; ".join(al) + ".") if al else "", d or "") if x)
        return ((head + " " if head else "") + (r["search_text"] or ""))[:1500]

    def set_summaries(self, lib_id: int, rows: list[tuple], origin_member_id: int | None, model: str = "") -> int:
        """rows: (key, content_hash, text). Only entries that exist in the library with that content are accepted.
        The description joins the keyword index and the embedded text of those entries."""
        n = 0
        with self.database.write() as cur:
            for key, h, text in rows:
                if not cur.execute("SELECT 1 FROM symbols WHERE lib_id=? AND key=? AND content_hash=?",
                                   (lib_id, key, h)).fetchone():
                    continue
                cur.execute("""INSERT OR REPLACE INTO summaries(lib_id, key, content_hash, text, origin_member_id, model,
                               created_at) VALUES(?,?,?,?,?,?,?)""", (lib_id, key, h, text, origin_member_id, model, time.time()))
                self._refresh_docs(cur, lib_id, "s.key=? AND s.content_hash=?", (key, h))
                n += 1
        self.embed_missing(lib_id)
        return n

    def undescribed(self, lib_id: int, limit: int = 50, after_id: int = 0) -> list[dict]:
        rows = self.db.execute(
            """SELECT s.id, s.key, s.content_hash, s.fqn, s.kind, s.signature, s.javadoc, s.source FROM symbols s
               WHERE s.lib_id=? AND s.id>? AND s.visibility IN ('public','protected') AND s.kind<>'field'
               AND NOT EXISTS(SELECT 1 FROM summaries d WHERE d.lib_id=s.lib_id AND d.key=s.key AND d.content_hash=s.content_hash)
               ORDER BY s.id LIMIT ?""", (lib_id, after_id, limit)).fetchall()
        return [dict(r) for r in rows]

    def add_query_link(self, request_id: int, lib_id: int, key: str, fqn: str, query: str, how: str, score: float,
                       member_id: int | None) -> bool:
        """Record that a request led to an entry; its query becomes an alias of the entry. True if new."""
        with self.database.write() as cur:
            c = cur.execute("""INSERT OR IGNORE INTO query_links(request_id, lib_id, key, fqn, query, how, score, ts,
                               member_id) VALUES(?,?,?,?,?,?,?,?,?)""",
                            (request_id, lib_id, key, fqn, query, how, round(score, 3), time.time(), member_id))
            new = bool(c.rowcount)
            if new:
                self._refresh_docs(cur, lib_id, "s.key=?", (key,))
        if new:
            self.embed_missing(lib_id)
        return new

    # ------------------------------------------------------------------ notes
    def add_note(self, lib_id: int, fqn: str, text: str, author_member_id: int | None, author: str,
                 project_id: int | None = None, version_range: str = "*", kind: str = "note") -> int:
        with self.database.write() as cur:
            return cur.execute(
                """INSERT INTO notes(lib_id, fqn, version_range, text, author_member_id, author, project_id, kind,
                   created_at) VALUES(?,?,?,?,?,?,?,?,?)""",
                (lib_id, fqn, version_range, text, author_member_id, author, project_id, kind, time.time())).lastrowid

    def notes_for(self, lib_id: int, fqn: str) -> list[dict]:
        return [dict(r) for r in self.db.execute(
            "SELECT * FROM notes WHERE lib_id=? AND fqn=? ORDER BY created_at", (lib_id, fqn))]


def detect_language_version(language: str, sources: dict[str, str], build_files: dict[str, str]):
    """(language version, where it came from): the build file nearest the top of the tree, else the syntax used.
    Build files are given as text; they are laid out in a private temporary directory for the detection code."""
    if not build_files:
        return LV.detect(language, None, sources)
    with tempfile.TemporaryDirectory(prefix="atlas-build-") as tmp:
        root = Path(tmp, "a", "b", "c", "d", "root")   # deep enough that parent lookups stay inside `tmp`
        root.mkdir(parents=True)
        for rel in sorted(build_files, key=lambda p: (-p.count("/"), p)):   # shallowest written last: it wins
            (root / rel.rsplit("/", 1)[-1]).write_text(build_files[rel], encoding="utf-8")
        return LV.detect(language, root, sources)
