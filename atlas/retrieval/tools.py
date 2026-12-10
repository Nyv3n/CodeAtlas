"""The tool layer: what an agent (MCP), the web interface and the editor hook can ask for, for one member working
in one project. Every call resolves the effective scope afresh (FR-016), runs inside it, is logged to the member's
history and answers input errors as `{"error": ...}`.
"""
from __future__ import annotations

import time

from ..access import catalog, policy
from ..access import scope as SC
from ..index import extractors as X
from ..index.store import is_build_file
from . import hints
from .lookup import Atlas

MAX_NOTE = 2000
MAX_DESCRIPTION = 600
MAX_DESCRIPTIONS_PER_CALL = 100
NOTHING_SIMILAR = ("nothing similar in the scoped libraries: even the best result is a weak match. Unless its source "
                   "shows it does what you need, write the code yourself (with a one-line doc comment).")


class NoScope(Exception):
    """The member may not (or no longer) use this project."""


def check_path(path) -> str:
    """A source path as scripts and agents send it: relative, forward slashes, no way out of the tree."""
    if not isinstance(path, str) or not path or len(path) > 400:
        raise ValueError("path must be a relative path of at most 400 characters")
    p = path.replace("\\", "/")
    if p.startswith("/") or (len(p) > 1 and p[1] == ":") or any(part in ("", ".", "..") for part in p.split("/")) \
            or any(ord(c) < 32 for c in p):
        raise ValueError(f"path must be relative, without '..' or empty parts: {path!r}")
    return p


class Toolbox:
    def __init__(self, ctx, member: policy.Member, project_id: int | None, channel: str = "mcp"):
        self.ctx = ctx
        self.db = ctx.db
        self.store = ctx.store
        self.member = member
        self.project_id = project_id
        self.channel = channel

    # ------------------------------------------------------------------ scope
    def scope(self) -> SC.Scope:
        member = policy.load_member(self.db, self.member.id)
        if member is None or not member.active:
            raise NoScope()
        if self.project_id is None:
            return SC.resolve_all(self.db, member)
        sc = SC.resolve(self.db, member, self.project_id)
        if sc is None:
            raise NoScope()
        return sc

    def _atlas(self) -> Atlas:
        return Atlas(self.store, self.scope())

    def _run(self, tool: str, query: str, args: dict, libraries, call):
        """Run a lookup and log it."""
        t0 = time.perf_counter()
        info: dict = {}
        try:
            out = call(info)
        except NoScope:
            raise
        except Exception as e:
            hints.log(self.db, self.member.id, self.project_id, self.channel, tool, query, args, libraries, None,
                      (time.perf_counter() - t0) * 1000, error=f"{type(e).__name__}: {e}")
            raise
        hints.log(self.db, self.member.id, self.project_id, self.channel, tool, query, args, libraries, out,
                  (time.perf_counter() - t0) * 1000, info=info)
        return out

    # ------------------------------------------------------------------ read tools
    def list_libraries(self) -> list[dict]:
        return self._run("list_libraries", "", {}, None, lambda _: self._atlas().libraries())

    def search(self, query="", signature="", kind="", static_only=False, package="", limit=10, libraries=None,
               code="", language="", language_version="", explain: list | None = None, wrap_weak: bool = True):
        def run(info):
            res = self._atlas().search(query=query, signature=signature, kind=kind, static_only=bool(static_only),
                                       package=package, limit=max(1, min(int(limit), 30)), libraries=libraries or None,
                                       code=code, info=info, language=language or None,
                                       language_version=language_version or None, explain=explain)
            if wrap_weak and isinstance(res, list) and res and info.get("best_match") == "weak":
                return {"note": NOTHING_SIMILAR, "results": res}
            return res
        args = {k: v for k, v in dict(signature=signature, kind=kind, static_only=static_only, package=package,
                                      code=code, language=language, language_version=language_version).items() if v}
        return self._run("search", query, args, libraries, run)

    def get_symbol(self, fqn, include_source=True, libraries=None, language="", language_version=""):
        return self._run("get_symbol", fqn, {}, libraries, lambda _: self._atlas().symbol(
            fqn, include_source=bool(include_source), libraries=libraries or None, language=language or None,
            language_version=language_version or None))

    def get_type(self, fqn, libraries=None, language="", language_version="", include_private=False):
        return self._run("get_type", fqn, {}, libraries, lambda _: self._atlas().type_outline(
            fqn, include_private=include_private, libraries=libraries or None, language=language or None,
            language_version=language_version or None))

    def find_usages(self, fqn, limit=8, libraries=None, language="", language_version=""):
        return self._run("find_usages", fqn, {}, libraries, lambda _: self._atlas().usages(
            fqn, max(1, min(int(limit), 50)), libraries=libraries or None, language=language or None,
            language_version=language_version or None))

    def check_code(self, code, libraries=None, language="", language_version=""):
        return self._run("check_code", "", {"code_chars": len(code or "")}, libraries, lambda _: self._atlas().check_code(
            code, libraries=libraries or None, language=language or None, language_version=language_version or None))

    def symbol_history(self, fqn, libraries=None):
        def run(_):
            try:
                return self._atlas().history(fqn, libraries=libraries or None)
            except ValueError as e:
                return {"error": str(e)}
        return self._run("symbol_history", fqn, {}, libraries, run)

    def diff_versions(self, library, from_version, to_version):
        def run(_):
            try:
                return self._atlas().diff_versions(library, from_version, to_version)
            except ValueError as e:
                return {"error": str(e)}
        return self._run("diff_versions", f"{library} {from_version}..{to_version}", {}, [library], run)

    # ------------------------------------------------------------------ hints
    def _library_of(self, sc: SC.Scope, library: str | None, fqn: str | None = None) -> SC.Entry:
        """The scope entry a hint or an indexing call is meant for."""
        if library:
            e = sc.by_alias(library.partition("@")[0])
            if e is None:
                raise ValueError(SC.unknown_library(library))
            return e
        ids = ",".join(str(i) for i in sc.library_ids) or "-1"
        libs = [r[0] for r in self.store.db.execute(
            f"SELECT DISTINCT lib_id FROM symbols WHERE fqn=? AND lib_id IN ({ids})", (fqn,))]
        if not libs:
            raise ValueError(f"no indexed symbol {fqn}: notes attach to an exact name as search returns it")
        if len(libs) > 1:
            names = sorted(sc.alias_of(i) for i in libs)
            raise ValueError(f"{fqn} exists in several libraries ({', '.join(names)}): pass `library`")
        return next(e for e in sc.entries if e.library_id == libs[0])

    def add_note(self, fqn, text, versions="*", library=""):
        def run(_):
            try:
                if not isinstance(text, str) or not text.strip():
                    raise ValueError("text is required")
                if len(text) > MAX_NOTE:
                    raise ValueError(f"a note has at most {MAX_NOTE} characters")
                e = self._library_of(self.scope(), library, fqn)
                if not self.store.db.execute("SELECT 1 FROM symbols WHERE lib_id=? AND fqn=?", (e.library_id, fqn)).fetchone():
                    raise ValueError(f"no indexed symbol {fqn} in {e.alias}")
                nid = self.store.add_note(e.library_id, fqn, text.strip(), self.member.id, self.member.name or self.member.email,
                                          project_id=self.project_id, version_range=str(versions or "*")[:60])
                return {"id": nid, "library": e.alias}
            except ValueError as err:
                return {"error": str(err)}
        return self._run("add_note", fqn, {}, [library] if library else None, run)

    def notes(self, fqn: str, library: str = "") -> list[dict] | dict:
        try:
            sc = self.scope()
            e = self._library_of(sc, library, fqn)
        except ValueError as err:
            return {"error": str(err)}
        return [{"id": n["id"], "text": n["text"], "author": n["author"], "kind": n["kind"], "versions": n["version_range"],
                 "created_at": n["created_at"], "library": e.alias, "mine": n["author_member_id"] == self.member.id}
                for n in self.store.notes_for(e.library_id, fqn)]

    def _maintainable(self, library: str) -> SC.Entry:
        if not library:
            raise ValueError("library is required")
        e = self._library_of(self.scope(), library)
        if not policy.can_maintain(self.db, self.member, e.library_id):
            raise ValueError(f"you may read {e.alias} but not change it")
        return e

    def list_undescribed(self, library, limit=20, cursor=0):
        def run(_):
            try:
                e = self._maintainable(library)
                rows = self.store.undescribed(e.library_id, max(1, min(int(limit), 50)), int(cursor or 0))
            except ValueError as err:
                return {"error": str(err)}
            return {"library": e.alias, "items": [{"key": r["key"], "content_hash": r["content_hash"], "fqn": r["fqn"],
                                                   "kind": r["kind"], "signature": r["signature"], "doc": r["javadoc"],
                                                   "source": (r["source"] or "")[:3000]} for r in rows],
                    "cursor": rows[-1]["id"] if rows else None,
                    "remaining": max(0, self._undescribed_count(e.library_id) - 0)}
        return self._run("list_undescribed", "", {}, [library], run)

    def _undescribed_count(self, lib_id: int) -> int:
        return self.store.db.execute(
            """SELECT COUNT(*) FROM symbols s WHERE s.lib_id=? AND s.visibility IN ('public','protected') AND s.kind<>'field'
               AND NOT EXISTS(SELECT 1 FROM summaries d WHERE d.lib_id=s.lib_id AND d.key=s.key AND d.content_hash=s.content_hash)""",
            (lib_id,)).fetchone()[0]

    def submit_descriptions(self, library, items, model=""):
        def run(_):
            try:
                e = self._maintainable(library)
                if not isinstance(items, list) or not items:
                    raise ValueError("items must be a non-empty list of {key, content_hash, text}")
                if len(items) > MAX_DESCRIPTIONS_PER_CALL:
                    raise ValueError(f"at most {MAX_DESCRIPTIONS_PER_CALL} items per call")
                rows = []
                for it in items:
                    if not isinstance(it, dict) or not all(isinstance(it.get(k), str) and it.get(k) for k in ("key", "content_hash", "text")):
                        raise ValueError("every item needs key, content_hash and text")
                    if len(it["text"]) > MAX_DESCRIPTION:
                        raise ValueError(f"a description has at most {MAX_DESCRIPTION} characters")
                    rows.append((it["key"], it["content_hash"], it["text"].strip()))
            except ValueError as err:
                return {"error": str(err)}
            n = self.store.set_summaries(e.library_id, rows, self.member.id, str(model or "")[:80])
            return {"stored": n, "ignored": len(rows) - n, "remaining": self._undescribed_count(e.library_id)}
        return self._run("submit_descriptions", "", {"items": len(items) if isinstance(items, list) else 0}, [library], run)

    # ------------------------------------------------------------------ indexing by the agent
    def reindex(self, files=None, deleted=None, library="", version="", channel="agent") -> dict:
        """Index files the caller sends. Without `library`: into the member's working copy of the project."""
        limits = self.ctx.settings.limits
        try:
            if self.project_id is None:
                raise ValueError("indexing needs a project")
            files, deleted = files or [], deleted or []
            if not isinstance(files, list) or not isinstance(deleted, list) or not (files or deleted):
                raise ValueError("send `files` ([{path, content}]) and/or `deleted` ([path])")
            sent: dict[str, str] = {}
            total = 0
            for f in files:
                if not isinstance(f, dict) or not isinstance(f.get("content"), str):
                    raise ValueError("every file needs `path` and `content` (text)")
                path = check_path(f.get("path"))
                size = len(f["content"].encode("utf-8"))
                if size > limits.file_mb << 20:
                    raise ValueError(f"{path} is larger than {limits.file_mb} MB")
                total += size
                sent[path] = f["content"]
            if total > limits.batch_mb << 20:
                raise ValueError(f"more than {limits.batch_mb} MB in one call: send fewer files per call")
            gone = [check_path(p) for p in deleted]
            sc = self.scope()
            if library:
                e = self._library_of(sc, library)
                if e.alias == SC.WORKSPACE_ALIAS:
                    lib_id, ver, language = e.library_id, SC.WORKSPACE_VERSION, e.language
                else:
                    if not policy.can_maintain(self.db, self.member, e.library_id):
                        raise ValueError(f"you may read {e.alias} but not index into it")
                    lib_id, ver, language = e.library_id, catalog.check_version(version or library.partition("@")[2]), e.language
            else:
                language = sc.language or "java"
                lib_id = catalog.workspace_of(self.db, self.member, self.project_id, language, create=True)
                language = self.db.one("SELECT language FROM libraries WHERE id=?", (lib_id,))["language"]
                ver = SC.WORKSPACE_VERSION
            ext = X.get(language)
            build = {p: t for p, t in sent.items() if is_build_file(p)}
            sources = {p: t for p, t in sent.items() if ext.handles(p)}
            skipped = sorted(set(sent) - set(sources) - set(build))
            report = self.store.index_files(lib_id, ver, sources, [p for p in gone if ext.handles(p)],
                                            build_files=build or None, channel=channel, indexed_by=self.member.id)
        except NoScope:
            raise
        except ValueError as err:
            out = {"error": str(err)}
            hints.log(self.db, self.member.id, self.project_id, self.channel, "reindex", "", {}, None, out, 0)
            return out
        added = report.pop("added", [])
        problems, missing, references = [], [], []
        atlas = self._atlas()   # the scope now includes what was just indexed
        target = sc.language_version
        for path, text in sorted(sources.items()):
            if ext.language == "java":
                res = atlas.check_code(text, language=language, language_version=target)
                references += res.get("references", [])
                for p in res.get("problems", [])[:20]:
                    problems.append({"file": path, **p})
            facts = ext.parse_source(text.encode("utf-8"), path)
            bare = [s for s in facts.symbols if s.kind in ("method", "constructor") and s.visibility == "public"
                    and not (s.javadoc or "").strip()]
            missing += [{"file": path, "method": f"{s.name}({', '.join(p.type for p in s.params)})"} for s in bare[:20]]
        linked = []
        if not problems:
            try:
                linked = hints.link_edit(self.store, self.member.id, self.project_id, lib_id, added, references,
                                         {e.alias: e.library_id for e in self.scope().entries})
            except Exception:
                linked = []
        out = {"library": sc.alias_of(lib_id) or SC.WORKSPACE_ALIAS, "version": ver,
               "indexed": len(sources), "removed": len([p for p in gone if ext.handles(p)]), "skipped": skipped,
               "added_entries": [a["fqn"] for a in added][:50], "problems": problems, "missing_docs": missing,
               "doc_comment": ext.doc_comment, "doc_example": ext.doc_example,
               "language_version": report.get("language_version")}
        if linked:
            out["linked_searches"] = linked
        hints.log(self.db, self.member.id, self.project_id, self.channel, "reindex", "", {"files": len(sent)}, None,
                  {"indexed": len(sources)}, report.get("seconds", 0) * 1000)
        return out
