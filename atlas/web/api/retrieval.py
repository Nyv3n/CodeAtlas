"""The web interface's view of the index (US7): browse, search with explanation, check code, compare versions,
notes, own request history. Also the administrator's usage figures and eval runs.

Every call goes through the same tool layer and scope resolution as an agent's. With `project` the scope is exactly
what an agent connected to that project gets for this member; without it, everything the member may read.
"""
from __future__ import annotations

import time

from starlette.routing import Route

from ...access import catalog
from ...index.model import TYPE_KINDS
from ...retrieval import evals as E
from ...retrieval import hints
from ...retrieval.lookup import Atlas
from ...retrieval.tools import NoScope, Toolbox
from ..http import ApiError, endpoint


def _project(req, source) -> int | None:
    raw = source.get("project")
    if raw in (None, "", "all"):
        return None
    try:
        pid = int(raw)
    except (TypeError, ValueError):
        raise LookupError("project") from None
    catalog.project_row(req.ctx.db, req.member, pid)   # 404 unless the member may use it
    return pid


def _box(req, source=None) -> Toolbox:
    return Toolbox(req.ctx, req.member, _project(req, req.query if source is None else source), "web")


def _libs(value) -> list[str] | None:
    if not value:
        return None
    return [x for x in (value if isinstance(value, list) else str(value).split(",")) if x]


def _guard(fn):
    def wrapped(req):
        try:
            return fn(req)
        except NoScope:
            raise LookupError("project") from None
    wrapped.__name__ = fn.__name__
    return endpoint(wrapped)


@_guard
def scope_get(req):
    """What the member can look into right now: the libraries of the scope with their releases."""
    box = _box(req)
    sc = box.scope()
    return {"project": box.project_id, "language": sc.language, "language_version": sc.language_version,
            "libraries": Atlas(req.ctx.store, sc).libraries()}


@_guard
def tree(req):
    """Packages and their top-level types for one library of the scope."""
    box = _box(req)
    lib = req.query.get("library") or ""
    atlas = Atlas(req.ctx.store, box.scope())
    try:
        atlas._scope([lib] if lib else None)
    except ValueError as e:
        raise ApiError(400, "invalid_request", str(e)) from None
    kinds = ",".join(f"'{k}'" for k in sorted(TYPE_KINDS))
    rows = req.ctx.store.db.execute(
        f"""SELECT package, name, kind, fqn, lib, lib_version, deprecated IS NOT NULL AS deprecated,
                   (SELECT COUNT(*) FROM scoped m WHERE m.package=t.package AND m.owner=t.name AND m.lib=t.lib
                    AND m.visibility IN ('public','protected')) AS members
            FROM scoped t WHERE kind IN ({kinds}) AND owner='' AND visibility IN ('public','protected')
            ORDER BY lib, package, name LIMIT 5000""").fetchall()
    out: dict[tuple, list] = {}
    for r in rows:
        out.setdefault((f"{r['lib']}@{r['lib_version']}", r["package"]), []).append(
            {"name": r["name"], "kind": r["kind"], "fqn": r["fqn"], "members": r["members"], "deprecated": bool(r["deprecated"])})
    return {"packages": [{"library": k[0], "package": k[1], "types": v} for k, v in out.items()]}


@_guard
def entry(req):
    """A type's outline or a member's detail with source, usages and notes."""
    box = _box(req)
    fqn = req.query.get("fqn") or ""
    libs = _libs(req.query.get("libraries"))
    out = box.get_symbol(fqn, True, libs) if "#" in fqn else box.get_type(fqn, libs, include_private=req.query.get("private") == "1")
    if "#" not in fqn and isinstance(out, dict) and out.get("error"):
        out = box.get_symbol(fqn, True, libs)
    return out


@_guard
def file(req):
    """One indexed source file of a release in scope: `library` is alias@version."""
    box = _box(req)
    alias, _, version = (req.query.get("library") or "").partition("@")
    e = box.scope().by_alias(alias)
    if e is None:
        raise LookupError("file")
    version = version or e.pinned_version
    r = req.ctx.db.one("""SELECT f.content FROM files f JOIN versions v ON v.id=f.version_id
                          WHERE v.lib_id=? AND v.version=? AND v.status='ready' AND f.path=?""",
                       (e.library_id, version, req.query.get("path") or ""))
    if r is None:
        raise LookupError("file")
    return {"library": f"{alias}@{version}", "path": req.query["path"], "content": r["content"]}


@_guard
def search(req):
    b = req.json()
    explain: list = []
    out = _box(req, b).search(str(b.get("query") or ""), str(b.get("signature") or ""), str(b.get("kind") or ""),
                              bool(b.get("static_only")), str(b.get("package") or ""), b.get("limit") or 20,
                              _libs(b.get("libraries")), str(b.get("code") or ""), str(b.get("language") or ""),
                              str(b.get("language_version") or ""), explain=explain, wrap_weak=False)
    if isinstance(out, dict):
        return out
    best = max((r.get("similarity") or 0 for r in out), default=None)
    # internal entry ids stay inside: the explanation is matched to results by position
    explain = [{k: v for k, v in e.items() if k != "id"} | {"fqn": r["fqn"]} for e, r in zip(explain, out)]
    return {"results": out, "explain": explain, "best_similarity": best,
            "nothing_similar": bool(out) and all(r.get("match") == "weak" for r in out[:1])}


@_guard
def check(req):
    b = req.json()
    code = b.get("code")
    if not isinstance(code, str) or not code.strip():
        raise ApiError(400, "invalid_request", "code is required")
    if len(code) > req.ctx.settings.limits.file_mb << 20:
        raise ApiError(413, "too_large", "code is too large")
    return _box(req, b).check_code(code, _libs(b.get("libraries")), str(b.get("language") or ""),
                                   str(b.get("language_version") or ""))


@_guard
def diff(req):
    q = req.query
    return _box(req).diff_versions(q.get("library") or "", q.get("from") or "", q.get("to") or "")


@_guard
def history(req):
    out = _box(req).symbol_history(req.query.get("fqn") or "", _libs(req.query.get("libraries")))
    return out if isinstance(out, dict) else {"history": out}


@_guard
def notes_get(req):
    out = _box(req).notes(req.query.get("fqn") or "", req.query.get("library") or "")
    return out if isinstance(out, dict) else {"notes": out}


@_guard
def notes_post(req):
    b = req.json()
    return _box(req, b).add_note(str(b.get("fqn") or ""), b.get("text"), str(b.get("versions") or "*"),
                                 str(b.get("library") or ""))


@endpoint
def note_delete(req):
    """A note's author, or whoever may manage the library, can remove it."""
    n = req.ctx.db.one("SELECT id, lib_id, author_member_id FROM notes WHERE id=?", (req.int_path("id"),))
    if n is None or not catalog.policy.can_read(req.ctx.db, req.member, n["lib_id"]):
        raise LookupError("note")
    if n["author_member_id"] != req.member.id and not catalog.policy.can_manage(req.ctx.db, req.member, n["lib_id"]):
        raise PermissionError("only the author or the library's owner may delete a note")
    with req.ctx.db.write() as w:
        w.execute("DELETE FROM notes WHERE id=?", (n["id"],))
    return {"ok": True}


@endpoint
def requests_get(req):
    q = req.query
    return {"requests": hints.history(req.ctx.db, req.member.id, int(q["limit"]) if q.get("limit", "").isdigit() else 100,
                                      int(q["before"]) if q.get("before", "").isdigit() else None)}


# ---------------------------------------------------------------------- administration: usage and evals
@endpoint(auth="admin")
def usage(req):
    """Counts per member and tool for the last days. No queries, no code: those belong to each member's own history."""
    days = min(int(req.query["days"]) if req.query.get("days", "").isdigit() else 7, 90)
    since = time.time() - days * 86400
    db = req.ctx.db
    per_member = [dict(r) for r in db.all(
        """SELECT m.email, COUNT(*) AS requests, SUM(r.error IS NOT NULL) AS errors,
                  SUM(r.tool='search') AS searches, SUM(r.tool='search' AND r.verdict='weak') AS nothing_similar,
                  ROUND(AVG(r.ms), 1) AS avg_ms, MAX(r.ts) AS last_at
           FROM requests r JOIN members m ON m.id=r.member_id WHERE r.ts>=? GROUP BY m.id ORDER BY requests DESC""", (since,))]
    per_tool = [dict(r) for r in db.all(
        """SELECT tool, channel, COUNT(*) AS requests, ROUND(AVG(ms), 1) AS avg_ms, ROUND(MAX(ms), 1) AS max_ms
           FROM requests WHERE ts>=? GROUP BY tool, channel ORDER BY requests DESC""", (since,))]
    totals = dict(db.one("""SELECT (SELECT COUNT(*) FROM members WHERE status='active') AS members,
                                   (SELECT COUNT(*) FROM libraries WHERE kind='library') AS libraries,
                                   (SELECT COUNT(*) FROM versions) AS releases, (SELECT COUNT(*) FROM symbols) AS entries,
                                   (SELECT COUNT(*) FROM projects) AS projects"""))
    return {"days": days, "totals": totals, "members": per_member, "tools": per_tool}


@endpoint(auth="admin")
def evals_list(req):
    return {"suites": [E.suite_summary(s) for s in E.load_suites()]}


@endpoint(auth="admin")
def evals_run(req):
    """Run one suite inside one of the administrator's own projects (the suite's library names must be aliases
    there): the administrator sees no more through an eval than through a search."""
    b = req.json()
    suite = next((s for s in E.load_suites() if s["id"] == b.get("suite")), None)
    if suite is None:
        raise LookupError("suite")
    box = _box(req, b)
    try:
        out = E.run_suite(Atlas(req.ctx.store, box.scope()), suite)
    except NoScope:
        raise LookupError("project") from None
    out["ran_at"] = time.time()
    return out


def routes(ctx) -> list[Route]:
    return [
        Route("/api/scope", scope_get), Route("/api/tree", tree), Route("/api/entry", entry), Route("/api/file", file),
        Route("/api/search", search, methods=["POST"]), Route("/api/check", check, methods=["POST"]),
        Route("/api/diff", diff), Route("/api/history", history),
        Route("/api/notes", notes_get), Route("/api/notes", notes_post, methods=["POST"]),
        Route("/api/notes/{id}", note_delete, methods=["DELETE"]),
        Route("/api/requests", requests_get),
        Route("/api/admin/usage", usage), Route("/api/admin/evals", evals_list),
        Route("/api/admin/evals/run", evals_run, methods=["POST"]),
    ]
