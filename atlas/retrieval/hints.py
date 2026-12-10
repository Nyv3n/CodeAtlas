"""Request history and the feedback loop from it (FR-041, US8), carried over from the proof of concept.

Every lookup is logged for the member who made it. After a member indexes code they wrote, their own recent
searches in the same project are linked to what came of them: an entry the edit added that answers the search
('created'), or a search result the new code now uses ('used'). The query of a linked search becomes an alias of
that entry inside its library: it joins the keyword text and the embedded text, never an answer.

Logging never changes an answer and never fails a request.
"""
from __future__ import annotations

import json
import re
import time

from ..index.linking import split_ident
from ..index.store import Store

WINDOW = 30 * 60        # seconds: searches older than this are not linked to an edit
MAX_RECENT = 25         # at most this many of the newest searches are considered
CREATED_MIN = 0.5       # share of the query's words an added entry must cover to count as its answer
STOP = {"the", "a", "an", "to", "of", "and", "or", "for", "in", "on", "with", "is", "it", "that", "this", "from",
        "by", "as", "be", "are", "how", "do", "does", "i", "me", "my", "get", "set", "into", "at", "if", "its", "all",
        "any", "some", "new", "can", "should", "which", "what", "when", "method", "class", "function", "helper",
        "using", "use", "util", "utils", "value", "given", "e", "g"}


# ---------------------------------------------------------------------------------------------- logging
def search_outcome(out, info: dict | None = None) -> tuple[str | None, float | None, list[dict]]:
    """(verdict, best similarity, compact top results) of a search answer (a list or the 'nothing similar' dict)."""
    res = out.get("results", []) if isinstance(out, dict) else (out or [])
    top = [{k: r.get(k) for k in ("fqn", "kind", "library", "similarity", "match", "score") if r.get(k) is not None}
           for r in res[:10]]
    sims = [r["similarity"] for r in res if isinstance(r.get("similarity"), (int, float))]
    verdict = (info or {}).get("best_match") or (out.get("note") and "weak" if isinstance(out, dict) else None)
    return verdict, (max(sims) if sims else None), top


def _outcome(tool: str, out) -> str | None:
    if isinstance(out, dict):
        if out.get("error"):
            return "error"
        if tool == "check_code":
            return "ok" if not out.get("problems") else "problems"
        return "found"
    if isinstance(out, list):
        return "found" if out else "empty"
    return None


def log(database, member_id: int, project_id: int | None, channel: str, tool: str, query: str, args: dict, scope,
        out, ms: float, error: str | None = None, info: dict | None = None) -> int | None:
    """Log one request. Never raises."""
    try:
        if error is None and isinstance(out, dict) and isinstance(out.get("error"), str):
            error = out["error"]
        if tool == "search":
            verdict, best, top = search_outcome(out, info)
        else:
            verdict, best, top = _outcome(tool, out), None, []
        with database.write() as w:
            return w.execute(
                """INSERT INTO requests(ts, member_id, project_id, channel, tool, query, args, scope, verdict,
                   best_similarity, n_results, results, ms, error) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)""",
                (time.time(), member_id, project_id, channel, tool, (query or "")[:2000],
                 json.dumps(args, default=str)[:8000], json.dumps(scope), verdict, best, len(top), json.dumps(top),
                 round(ms, 1), (error or None) and error[:500])).lastrowid
    except Exception:
        return None


def history(database, member_id: int, limit: int = 100, before: int | None = None) -> list[dict]:
    """A member's own requests, newest first."""
    rows = database.all(
        """SELECT r.id, r.ts, r.channel, r.tool, r.query, r.args, r.scope, r.verdict, r.best_similarity, r.n_results,
                  r.results, r.ms, r.error, p.name AS project FROM requests r LEFT JOIN projects p ON p.id=r.project_id
           WHERE r.member_id=? AND (? IS NULL OR r.id < ?) ORDER BY r.id DESC LIMIT ?""",
        (member_id, before, before, min(limit, 500)))
    return [{**dict(r), "args": json.loads(r["args"] or "{}"), "scope": json.loads(r["scope"] or "null"),
             "results": json.loads(r["results"] or "[]")} for r in rows]


def purge(database, older_than_days: int) -> int:
    with database.write() as w:
        return w.execute("DELETE FROM requests WHERE ts < ?", (time.time() - older_than_days * 86400,)).rowcount


# ---------------------------------------------------------------------------------------------- linking
def _stem(w: str) -> str:
    for suf in ("ing", "ed", "es", "s"):
        if len(w) > len(suf) + 3 and w.endswith(suf):
            return w[: -len(suf)]
    return w


def _words(text: str) -> set[str]:
    ws = re.findall(r"[a-z0-9]+", split_ident(text or ""))
    return {_stem(w) for w in ws if len(w) > 2 and w not in STOP}


def created_score(request: dict, entry: dict) -> float:
    """How well an added entry answers a search: 1.0 if the sketch named it, else the share of the query's content
    words found in the entry's name, owner and doc comment."""
    from .search import parse_sketch
    sk = parse_sketch(request["args"].get("code") or "")
    if sk and sk["name"] and sk["name"].lower() == (entry["name"] or "").lower() and entry["kind"] in ("method", "constructor"):
        return 1.0
    q = _words(request.get("query") or "")
    if not q:
        return 0.0
    e = _words(f"{entry.get('owner') or ''} {entry['name']} {entry.get('javadoc') or ''}")
    return len(q & e) / len(q)


def _alias(r: dict) -> str:
    q = (r.get("query") or "").strip()
    if q:
        return q[:200]
    return (r["args"].get("code") or "").strip().split("{")[0].strip()[:200]


def recent_searches(database, member_id: int, project_id: int, since: float) -> list[dict]:
    rows = database.all(
        """SELECT id, ts, query, args, results FROM requests WHERE member_id=? AND project_id=? AND tool='search'
           AND ts>=? AND error IS NULL ORDER BY ts DESC LIMIT ?""", (member_id, project_id, since, MAX_RECENT))
    return [{"id": r["id"], "ts": r["ts"], "query": r["query"], "args": json.loads(r["args"] or "{}"),
             "results": json.loads(r["results"] or "[]")} for r in rows]


def link_edit(store: Store, member_id: int, project_id: int, library_id: int, added: list[dict],
              references: list[str], alias_to_library: dict[str, int], now: float | None = None) -> list[dict]:
    """Link the member's recent searches in this project to an edit. `library_id`: where the edited code is indexed.
    `alias_to_library`: the member's current scope, so a 'used' link can only land in a library they can read."""
    now = now or time.time()
    reqs = recent_searches(store.database, member_id, project_id, now - WINDOW)
    links = []
    cands = [e for e in added if e["kind"] != "constructor"]
    for r in reqs:
        if not (r.get("query") or r["args"].get("code")):
            continue
        scored = sorted(((created_score(r, e), e) for e in cands), key=lambda x: -x[0])
        if scored and scored[0][0] >= CREATED_MIN:
            best = scored[0][0]
            for s, e in scored:
                if s < best:
                    break
                if store.add_query_link(r["id"], library_id, e["key"], e["fqn"], _alias(r), "created", s, member_id):
                    links.append({"query": _alias(r), "fqn": e["fqn"], "how": "created", "score": round(s, 3)})
            continue
        refs = set(references)
        used = [(rank, res) for rank, res in enumerate(r["results"], 1) if res.get("fqn") in refs]
        used.sort(key=lambda x: (x[1].get("kind") not in ("method", "constructor", "field"), x[0]))
        for rank, res in used[:1]:
            lib = alias_to_library.get((res.get("library") or "").partition("@")[0])
            if lib is None:
                continue
            for (key,) in store.db.execute("SELECT DISTINCT key FROM symbols WHERE lib_id=? AND fqn=?", (lib, res["fqn"])).fetchall():
                if store.add_query_link(r["id"], lib, key, res["fqn"], _alias(r), "used", 1.0 / rank, member_id):
                    links.append({"query": _alias(r), "fqn": res["fqn"], "how": "used", "rank": rank})
    return links
