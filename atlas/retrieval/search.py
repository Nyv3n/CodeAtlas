"""Hybrid retrieval: keyword (FTS5 BM25) + embeddings + type-signature matching, fused by rank.

Carried over from the proof of concept. What changed for the hosted service: a search runs inside a resolved scope
(release ids plus the alias each library has in the caller's project); keyword and vector search read only the
in-scope libraries' own tables, so out-of-scope data influences neither order nor verdicts (FR-033); the opt-in
reranker is gone.
"""
from __future__ import annotations

import json
import re

import numpy as np

from ..index import extractors as X
from ..index import langver as LV
from ..index.linking import norm_type, split_ident
from ..index.model import TYPE_KINDS
from ..index.store import Store, fts_table


def parse_signature(sig: str) -> tuple[list[str] | None, str | None]:
    """'(String, int) -> Text' | '(Player)' | '-> boolean' | 'String,int->Text' -> (params, return)."""
    if not sig or not sig.strip():
        return None, None
    s = sig.strip()
    ret = None
    if "->" in s:
        s, ret = s.split("->", 1)
        ret = norm_type(ret.strip()) if ret.strip() else None
    s = s.strip().strip("()").strip()
    params = None
    if s:
        parts, depth, cur = [], 0, ""
        for ch in s:
            if ch == "<":
                depth += 1
            elif ch == ">":
                depth -= 1
            if ch == "," and depth == 0:
                parts.append(cur)
                cur = ""
            else:
                cur += ch
        parts.append(cur)
        params = [norm_type(p.strip().split(" ")[0]) for p in parts if p.strip()]
    elif sig.strip().startswith("("):
        params = []
    return params, ret


WILDCARD = {"Object", "T", "E", "K", "V", "R", "U", "?", "*", "Any"}


def _type_match(q: str, t: str) -> float:
    if q == t:
        return 1.0
    if q in WILDCARD or (len(t) == 1 and t.isupper()):
        return 0.6
    # interface prefix: ITextComponent ~ IFormattableTextComponent once both are 'textcomponent'-ish
    ql, tl = re.sub(r"^I(?=[A-Z])", "", q).lower(), re.sub(r"^I(?=[A-Z])", "", t).lower()
    if ql in tl or tl in ql:   # ServerPlayerEntity ~ PlayerEntity, Text ~ ITextComponent (weak)
        return 0.5
    return 0.0


def signature_score(q_params, q_ret, row) -> float:
    """0..1. Receiver of instance methods counts as an optional first parameter."""
    params = [norm_type(p["type"] + ("[]" if p.get("varargs") else "")) for p in json.loads(row["params"])]
    variants = [params]
    if row["kind"] == "method" and not row["is_static"]:
        variants.append([norm_type(row["owner"].split(".")[-1])] + params)
    if row["kind"] == "constructor":
        ret_t = norm_type(row["owner"].split(".")[-1])
    else:
        ret_t = norm_type(row["return_type"] or "void")
    best = 0.0
    for ps in variants:
        score, weight = 0.0, 0.0
        if q_params is not None:
            weight += 2.0
            if not q_params and not ps:
                score += 2.0
            elif q_params and ps:
                remaining = list(ps)
                hit = 0.0
                for q in q_params:
                    m = max(((_type_match(q, t), i) for i, t in enumerate(remaining)), default=(0.0, -1))
                    if m[0] > 0:
                        hit += m[0]
                        remaining.pop(m[1])
                score += 2.0 * hit / max(len(q_params), len(ps))
        if q_ret is not None:
            weight += 1.0
            score += _type_match(q_ret, ret_t)
        if weight:
            best = max(best, score / weight)
    return best


# The embedding ranker (of the sketch, else of the query) counts 3x a plain ranker: a code sketch carries the intent
# and a concrete shape, and with LLM descriptions (hints) a plain query's embedding is just as reliable.
# Tuned on 16 hand-written cases over the evaluation library (sketch: MRR 0.66 -> 0.83; semantic x3 with descriptions: query MRR
# 0.80 -> 0.86); see the README.
RANKER_WEIGHTS = {"sketch": 3.0, "semantic": 3.0}
# In-scope entries up to which the signature ranker scores every callable (see search()).
SIGNATURE_SCAN_MAX = 50_000
# Deprecated entries rank a little lower so that a live alternative wins a close call. Not more: when a whole subsystem
# is deprecated (the evaluation library's command package) it is still the answer to "how do I register a command", and at 0.75 it sank
# below unrelated entries (the proof of concept's calibrate_types, "register a command" kind=type: #14 at 0.75, #2 at 0.9). Results
# carry `deprecated` with the reason, so the caller still sees it.
DEPRECATED_FACTOR = 0.9
# cosine of the best result -> label; per mode, as a sketch embeds closer to code than a bare query does.
# Calibrated by the proof of concept's calibrate_confidence on the evaluation library with LLM descriptions (16 requests whose method exists; 12
# sketch / 18 plain requests whose doesn't): every existing target scored >= 0.75 (query) / 0.81 (sketch), no
# "nothing like it" request above 0.74, so none reached "strong". The few that reach "related" are near misses.
MATCH_THRESHOLDS = {"sketch": {"strong": 0.78, "related": 0.70}, "query": {"strong": 0.75, "related": 0.70},
                    # types (class/interface/enum/record/annotation) embed further from a request than methods: on
                    # 12 type requests whose answer exists (the proof of concept's calibrate_types) the target scored 0.65-0.76, and
                    # 7 of 12 requests nothing answers stayed below 0.64. The two groups overlap above 0.64, so a
                    # type is never "weak" when it is the answer, but "related" doesn't mean it is.
                    "type": {"strong": 0.75, "related": 0.64},
                    }


def parse_sketch(code: str, language: str | None = None) -> dict | None:
    """A guessed method ("code sketch"), e.g. 'static ITextComponent parseColors(String s) { ... }' ->
    name, derived signature and the calls it makes, parsed as `language` (default Java). Bodies that don't parse
    (pseudo-code) fall back to the header."""
    if not code or not code.strip():
        return None
    try:
        ms = X.get(language).sketch_methods(code)
    except ValueError:   # a language without an extractor: the sketch still counts as text for the embedding
        return None
    if not ms:
        return None
    m = ms[0]
    params = ", ".join(p.type + ("..." if p.varargs else "") for p in m.params)
    ret = m.owner.split(".")[-1] if m.kind == "constructor" else (m.return_type or "void")
    return {"name": m.name, "owner": "" if m.owner == "__Sketch" else m.owner,
            "signature": f"({params}) -> {ret}", "calls": m.calls}


def _fts_query(text: str) -> str:
    words = [w for w in re.findall(r"[A-Za-z0-9]+", split_ident(text)) if len(w) > 1]
    stop = {"the", "a", "an", "to", "of", "and", "or", "for", "in", "on", "with", "is", "it", "that", "this",
            "from", "by", "as", "be", "are", "how", "do", "i", "me", "my", "get", "set"}
    words = [w for w in words if w not in stop] or words
    return " OR ".join(f'"{w}"' for w in dict.fromkeys(words))


def alias_sql(aliases: dict[int, str], column: str = "l.id") -> str:
    """SQL expression giving a library's alias in the caller's scope. Aliases are validated identifiers; quotes are
    doubled all the same."""
    if not aliases:
        return "''"
    return "CASE " + column + " " + " ".join(
        f"WHEN {int(i)} THEN '{a.replace(chr(39), chr(39) * 2)}'" for i, a in aliases.items()) + " ELSE '' END"


def search(store: Store, embedder, query: str = "", signature: str = "", kind: str = "",
           static_only: bool = False, package: str = "", scope: list[int] | None = None, limit: int = 10,
           include_private: bool = False, explain: list | None = None, code: str = "",
           info: dict | None = None, language_version=None, language: str | None = None,
           aliases: dict[int, str] | None = None) -> list[dict]:
    """scope: release ids of the caller's effective scope. Only entries that exist in those releases are returned.
    aliases: library id -> the name the library has in the caller's scope (shown as `library` in results).
    language: what a code sketch is written in; by default the language of the scoped libraries (Java if mixed).

    code: a guessed sketch of the wanted method (HyDE). It is embedded together with the query as its own ranker
    ("sketch"), and when no signature is given, the sketch's signature is used for the signature ranker.
    info: if a dict is passed, it receives what the inputs were turned into (keyword query, sketch, signature).
    language_version: the language version the caller builds against. Entries are then ranked by version distance
    (prior `language_version`, index/langver.py) and flagged when their release needs a newer language.

    explain: if a list is passed, one dict per returned result is appended to it (same order) with the symbol id,
    the rank each retriever gave it and every factor that went into its final score.
    """
    db = store.db
    if not scope:
        return []
    where, args = [f"sv.version_id IN ({','.join(str(int(v)) for v in scope)})"], []
    if not include_private:
        where.append("s.visibility IN ('public','protected')")
    if kind:
        kinds = [k.strip() for k in kind.split(",") if k.strip()]
        expand = {"type": list(TYPE_KINDS)}
        kinds = [x for k in kinds for x in expand.get(k, [k])]
        where.append(f"s.kind IN ({','.join('?' * len(kinds))})")
        args += kinds
    if static_only:
        where.append("s.is_static=1")
    if package:
        where.append("s.package LIKE ?")
        args.append(package + "%")
    # The entries a request may return are those matching `where`. They are never loaded as a whole: each ranker
    # produces candidate ids, and only candidates are read (and thereby checked against scope and filters) here.
    row_sql = f"""SELECT s.*, sv.usage_count, sv.file, sv.line_start, sv.version_id, v.version AS lib_version,
                         {alias_sql(aliases or {})} AS lib,
                         l.language AS lib_language, v.language_version AS lib_language_version
                  FROM symbol_versions sv JOIN symbols s ON s.id=sv.symbol_id JOIN versions v ON v.id=sv.version_id
                  JOIN libraries l ON l.id=v.lib_id WHERE {' AND '.join(where)}"""
    allowed: dict[int, object] = {}     # candidate id -> row, for candidates that are in scope
    seen: set[int] = set()              # candidate ids already looked up

    def admit(ids) -> None:
        todo = [int(i) for i in ids if int(i) not in seen]
        seen.update(todo)
        for i in range(0, len(todo), 500):
            chunk = ",".join(map(str, todo[i:i + 500]))
            for r in db.execute(f"{row_sql} AND s.id IN ({chunk})", args):
                allowed[r["id"]] = r

    scoped = db.execute(f"""SELECT v.id, v.lib_id, l.language FROM versions v JOIN libraries l ON l.id=v.lib_id
                            WHERE v.id IN ({','.join(str(int(v)) for v in scope)})""").fetchall()
    if not scoped:
        return []

    rankings: list[list[int]] = []
    names: list[str] = []
    info = info if info is not None else {}

    sims: list = []   # (ids, cosines) of the request (sketch+query, else query) to every vector: confidence
    pool: list[int] = []   # the vector rankers' wider candidate lists, for the signature ranker on large scopes

    lib_ids = sorted({r["lib_id"] for r in scoped})

    def similarity(sid: int) -> float | None:
        if not sims:
            return None
        hit = np.nonzero(sims[0] == sid)[0]
        return float(sims[1][hit[0]]) if len(hit) else None

    def by_vector(text: str) -> list[int]:
        parts = []
        for lib in lib_ids:
            ids, mat = store.vectors(lib)
            if len(ids):
                mask = None
                for r in scoped:
                    if r["lib_id"] == lib:
                        m = store.vector_mask(lib, r["id"])
                        mask = m if mask is None else (mask | m)
                parts.append((ids, mat, mask))
        if not parts:
            return []
        q = embedder.query(text)
        ids = np.concatenate([p[0] for p in parts])
        cos = np.concatenate([p[1] @ q for p in parts])
        if not sims:
            sims.extend((ids, cos))
        # rank the vectors of in-scope releases only (a library's matrix also holds its other releases' entries)
        ranked = np.where(np.concatenate([p[2] for p in parts]), cos, -np.inf)
        k = min(600, int(np.count_nonzero(ranked > -np.inf)))
        if k == 0:
            return []
        best = np.argpartition(-ranked, k - 1)[:k] if k < len(ranked) else np.nonzero(ranked > -np.inf)[0]
        order = best[np.lexsort((best, -ranked[best]))]      # by similarity, ties in stored order
        cand = [int(ids[i]) for i in order]
        pool.extend(cand[:300])
        out: list[int] = []
        for i in range(0, len(cand), 150):                   # filters (kind, package, ...) are applied by reading
            admit(cand[i:i + 150])
            out += [sid for sid in cand[i:i + 150] if sid in allowed]
            if len(out) >= 100:
                break
        return out[:100]

    def by_keyword(fq: str) -> list[int]:
        # each in-scope library's own table gives its best 400; scope, filters, order and the cut to 100 happen
        # inside the one statement
        tables = [fts_table(lib) for lib in lib_ids]
        hits = " UNION ALL ".join(
            f"SELECT * FROM (SELECT rowid AS id, bm25({t}, 4.0, 1.0, 2.0, 1.0) AS b FROM {t} WHERE {t} MATCH ? "
            "ORDER BY b LIMIT 400)" for t in tables)
        rows = db.execute(
            # CROSS JOIN fixes the join order: start from the few hundred hits, never from the releases' entries
            f"""SELECT h.id FROM ({hits}) h CROSS JOIN symbols s ON s.id=h.id
                CROSS JOIN symbol_versions sv ON sv.symbol_id=h.id
                WHERE {' AND '.join(where)} ORDER BY h.b, h.id LIMIT 100""", [fq] * len(tables) + args).fetchall()
        out = [r[0] for r in rows]
        pool.extend(out)
        return out

    if not language:
        langs = {r["language"] for r in scoped}
        language = langs.pop() if len(langs) == 1 else None
    sketch = parse_sketch(code, language)
    info["sketch"] = sketch
    if sketch and not signature.strip():
        signature = sketch["signature"]
        info["signature_from_sketch"] = True
    info["signature"] = signature or None
    if code.strip() and embedder is not None:
        rankings.append(by_vector(f"{query.strip()}\n{code.strip()}" if query.strip() else code.strip()))
        names.append("sketch")
    if query.strip():
        fq = _fts_query(query)
        info["fts_query"] = fq
        if fq:
            rankings.append(by_keyword(fq))
            names.append("keyword")
        # with a sketch the query is already embedded together with it ("sketch" ranker)
        if embedder is not None and not code.strip():
            rankings.append(by_vector(query))
            names.append("semantic")
    q_params, q_ret = parse_signature(signature)
    sig_scores = {}
    if q_params is not None or q_ret is not None:
        # The signature ranker scores callables by shape. Up to SIGNATURE_SCAN_MAX in-scope entries it looks at all
        # of them (as the proof of concept did); above that, and when another ranker ran, at that ranker's
        # candidates only: on a large scope thousands of entries share any given shape, so the shape alone ranks
        # nothing and a full scan per request would cost seconds.
        size = sum(store.release_size(int(v)) for v in scope)
        if size <= SIGNATURE_SCAN_MAX or not rankings:
            sig_rows = db.execute(f"{row_sql} AND s.kind IN ('method','constructor')", args)
        else:
            admit(pool)
            sig_rows = [allowed[sid] for sid in dict.fromkeys(pool) if sid in allowed]
            info["signature_scope"] = "candidates"
        for row in sig_rows:
            if row["kind"] in ("method", "constructor"):
                sc = signature_score(q_params, q_ret, row)
                if sc >= 0.5:
                    sig_scores[row["id"]] = sc
                    allowed.setdefault(row["id"], row)
        rankings.append(sorted(sig_scores, key=lambda k: -sig_scores[k])[:100])
        names.append("signature")

    fused: dict[int, float] = {}
    ranks: dict[int, dict[str, int]] = {}
    info["rankers"] = {n: RANKER_WEIGHTS.get(n, 1.0) for n in names}
    for name, rk in zip(names, rankings):
        for pos, sid in enumerate(rk):
            fused[sid] = fused.get(sid, 0.0) + RANKER_WEIGHTS.get(name, 1.0) / (60 + pos)
            ranks.setdefault(sid, {})[name] = pos + 1
    rrf = dict(fused)
    admit(fused)
    factors: dict[int, dict[str, float]] = {}
    for sid in list(fused):
        row = allowed[sid]
        f = factors[sid] = {}
        # priors: things the codebase itself uses are more likely to be the intended API; internals rank lower
        f["usage"] = 1.0 + min(row["usage_count"], 20) * 0.01
        if ".internal" in row["package"] or ".test" in row["package"] or row["package"].endswith(".mixin"):
            f["internal_package"] = 0.7
        if row["deprecated"] is not None:
            f["deprecated"] = DEPRECATED_FACTOR
        if sig_scores:
            f["signature_fit"] = 0.5 + sig_scores.get(sid, 0.0)
        if language_version:
            lang = row["lib_language"]
            lvf = LV.rank_factor(LV.parse_version(lang, language_version), LV.parse_version(lang, row["lib_language_version"]))
            if lvf != 1.0:
                f["language_version"] = lvf
        for v in f.values():
            fused[sid] *= v
    if not rankings:
        return []
    top = sorted(fused, key=lambda k: -fused[k])[:limit]
    if explain is not None:
        explain.extend({"id": s, "ranks": ranks.get(s, {}), "rrf": round(rrf[s] * 100, 3),
                        "factors": {k: round(v, 3) for k, v in factors[s].items()},
                        "final": round(fused[s] * 100, 3)} for s in top)
    info["language_version"] = language_version or None
    out = [summarize(allowed[s], fused[s], sig_scores.get(s), store.versions_of(s), language_version) for s in top]
    for r, sid in zip(out, top):
        d = store.summary(sid)
        if d:
            r["summary"] = d   # written by an agent: a hint, the source is the truth
    if sims:
        for r, sid in zip(out, top):
            sim = similarity(sid)
            if sim is not None:
                r["similarity"] = round(sim, 3)
                r["match"] = match_label(sim, label_mode(r["kind"], bool(code.strip())))
        # the best of the returned results, not the first: fusion can put a closer match at #2
        labels = [r["match"] for r in out if "match" in r]
        info["best_match"] = max(labels, key=LABEL_ORDER.index) if labels else None
        info["similarity_source"] = "embedding"
    return out


LABEL_ORDER = ["weak", "related", "strong"]


def label_mode(kind: str, sketch: bool) -> str:
    """Which thresholds judge an entry: types have their own, members those of the request's mode."""
    return "type" if kind in TYPE_KINDS else ("sketch" if sketch else "query")


def match_label(similarity: float, mode: str = "sketch") -> str:
    """How close an entry is to the request, from the cosine of their embeddings (thresholds in MATCH_THRESHOLDS,
    calibrated with the proof of concept's calibrate_confidence). 'weak' means: probably not what you are looking for."""
    t = MATCH_THRESHOLDS[mode]
    return "strong" if similarity >= t["strong"] else ("related" if similarity >= t["related"] else "weak")


def compact_versions(vs: list[str]) -> str:
    return ", ".join(vs) if len(vs) <= 3 else f"{vs[0]} .. {vs[-1]} ({len(vs)} versions)"


def language_fields(row, target=None) -> dict:
    """'language' of the release an entry comes from (e.g. 'Java 8'), and 'requires_newer_language' when that release
    needs a newer language version than the caller's target."""
    keys = row.keys()
    if "lib_language" not in keys:
        return {}
    lang, lv = row["lib_language"], row["lib_language_version"]
    out = {"language": LV.display(lang, lv)}
    d = LV.distance(LV.parse_version(lang, target), LV.parse_version(lang, lv)) if target else None
    if d is not None and d < 0:
        out["requires_newer_language"] = (f"built for {LV.display(lang, lv)}, newer than your "
                                          f"{LV.display(lang, LV.canonical(lang, target))}")
    return out


def import_line(language: str | None, package: str, owner: str, name: str) -> str:
    """What to write to use an entry: `import pkg.Type;` in Java, `using Namespace;` in C#."""
    if LV.norm_language(language) == "csharp":
        return f"using {package};" if package else ""
    return f"import {package}.{owner.split('.')[0] if owner else name};"


def summarize(row, score: float | None = None, sig: float | None = None, versions: list[str] | None = None,
              language_version=None) -> dict:
    owner_simple = row["owner"].split(".")[-1] if row["owner"] else row["name"]
    out = {
        "fqn": row["fqn"],
        "kind": row["kind"],
        "signature": row["signature"],
        "import": import_line(row["lib_language"] if "lib_language" in row.keys() else None, row["package"],
                              row["owner"], row["name"]),
        "library": f"{row['lib']}@{row['lib_version']}" if "lib" in row.keys() else None,
        "doc": (row["javadoc"] or "").split("\n\n")[0][:200],
        "used_in_codebase": row["usage_count"],
    }
    if versions:
        out["in_versions"] = compact_versions(versions)
    out.update(language_fields(row, language_version))
    if row["deprecated"] is not None:
        out["deprecated"] = row["deprecated"] or True
    if row["kind"] == "method":
        out["call_as"] = f"{owner_simple}.{row['name']}(...)" if row["is_static"] else f"<{owner_simple}>.{row['name']}(...)"
    if score is not None:
        out["score"] = round(score * 100, 2)
    if sig is not None:
        out["signature_match"] = round(sig, 2)
    return out
