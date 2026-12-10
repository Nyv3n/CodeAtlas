"""Static search evals: fixed request sets with known answers, run against the index.

Suites are JSON files in atlas/retrieval/eval_suites/ (add one to add a test). A suite names the libraries it was
written for; it runs inside the scope of whoever runs it, where those names must be aliases (carried over from the
proof of concept, SC-007). Two suite types:

retrieval   Does the answer rank high? Each case: query, target, optional sketch / signature / kind. Every case runs
            in each of the suite's modes:
              query            the plain request (keyword + semantic rankers)
              query+signature  plus the signature derived from the sketch
              sketch           only the code sketch
              query+sketch     request and sketch together (the "sketch" ranker)
            Reports the target's rank per case and mode, and MRR / recall@k per mode.
confidence  Does the verdict hold? Positives (an answer exists: target) and negatives (nothing answers it), searched in
            one mode ("query" or "sketch") and optionally one kind ("type"). Reports each request's best similarity
            and the label the MCP server acts on (best_match 'weak' = it says "nothing similar"), the target's rank
            and similarity, and how many verdicts are right.

A target is an fqn suffix ("TextUtils#colorize", "command.CommandBuilder") or a list of acceptable ones.
"""
from __future__ import annotations

import json
import time
from pathlib import Path

from . import search as S

SUITES = Path(__file__).resolve().parent / "eval_suites"
MODES = ("query", "query+signature", "sketch", "query+sketch")
LIMIT = 100


def load_suites(folder: Path = SUITES) -> list[dict]:
    out = []
    for f in sorted(folder.glob("*.json")):
        s = json.loads(f.read_text(encoding="utf-8"))
        s["id"] = f.stem
        out.append(s)
    return out


def suite_summary(s: dict) -> dict:
    n = len(s.get("cases", [])) if s["type"] == "retrieval" else len(s.get("positives", [])) + len(s.get("negatives", []))
    return {"id": s["id"], "title": s["title"], "type": s["type"], "description": s.get("description", ""),
            "libraries": s.get("libraries"), "requests": n, "kind": s.get("kind", ""),
            "modes": s.get("modes") or ([s["mode"]] if s.get("mode") else [])}


def _targets(t) -> list[str]:
    return [t] if isinstance(t, str) else list(t or [])


def matches(fqn: str, target) -> bool:
    for t in _targets(target):
        if fqn == t or (fqn.endswith(t) and fqn[-len(t) - 1] in ".$"):
            return True
    return False


def _mode_args(mode: str, case: dict) -> dict:
    q, code = case.get("query", ""), case.get("sketch", "")
    sig = case.get("signature") or (S.parse_sketch(code) or {}).get("signature", "") if code else case.get("signature", "")
    return {"query": {"query": q},
            "query+signature": {"query": q, "signature": sig},
            "sketch": {"code": code},
            "query+sketch": {"query": q, "code": code}}[mode]


def _search(atlas, libraries, args: dict, kind: str = "", limit: int = LIMIT):
    info: dict = {}
    res = atlas.search(libraries=libraries, kind=kind, limit=limit, info=info, **args)
    if isinstance(res, dict):   # scope error
        raise ValueError(res.get("error", "search failed"))
    return res, info


def _hit(res: list[dict], target):
    for i, r in enumerate(res):
        if matches(r["fqn"], target):
            return i + 1, r
    return None, None


def run_retrieval(atlas, suite: dict) -> dict:
    libs = suite.get("libraries")
    modes = suite.get("modes") or list(MODES)
    rows, ranks = [], {m: [] for m in modes}
    for case in suite["cases"]:
        row = {"query": case["query"], "target": _targets(case["target"]), "sketch": case.get("sketch", ""), "modes": {}}
        for m in modes:
            if "sketch" in m and not case.get("sketch"):
                row["modes"][m] = None   # mode needs a sketch the case doesn't have
                continue
            res, info = _search(atlas, libs, _mode_args(m, case), case.get("kind", suite.get("kind", "")))
            rank, hit = _hit(res, case["target"])
            ranks[m].append(rank)
            row["modes"][m] = {"rank": rank, "found": hit["fqn"] if hit else None,
                               "similarity": hit.get("similarity") if hit else None,
                               "top": [{"fqn": r["fqn"], "similarity": r.get("similarity"), "match": r.get("match")}
                                       for r in res[:3]]}
        rows.append(row)
    metrics = {}
    for m, rr in ranks.items():
        n = len(rr) or 1
        metrics[m] = {"cases": len(rr), "mrr": round(sum(1 / r for r in rr if r) / n, 3),
                      **{f"r@{k}": round(sum(1 for r in rr if r and r <= k) / n, 3) for k in (1, 3, 5, 10)}}
    return {"modes": modes, "metrics": metrics, "cases": rows}


def run_confidence(atlas, suite: dict) -> dict:
    libs, kind, mode = suite.get("libraries"), suite.get("kind", ""), suite.get("mode", "query")
    thresholds = S.MATCH_THRESHOLDS["type" if kind == "type" else mode]

    def one(case: dict, positive: bool) -> dict:
        args = {"query": case.get("query", "")}
        if mode == "sketch" and case.get("sketch"):
            args["code"] = case["sketch"]
        res, info = _search(atlas, libs, args, kind, limit=10)   # what an agent sees
        best = max(res, key=lambda r: r.get("similarity") or 0, default=None)
        out = {"query": case["query"], "sketch": args.get("code", ""), "positive": positive,
               "verdict": info.get("best_match"),
               "best": {"fqn": best["fqn"], "similarity": best.get("similarity"), "match": best.get("match")} if best else None}
        if positive:
            res_all, _ = _search(atlas, libs, args, kind, limit=LIMIT)
            rank, hit = _hit(res_all, case["target"])
            out.update(target=_targets(case["target"]), rank=rank, found=hit["fqn"] if hit else None,
                       target_similarity=hit.get("similarity") if hit else None,
                       target_match=hit.get("match") if hit else None)
        # right = a positive is not called "nothing similar"; a negative is
        out["right"] = (out["verdict"] != "weak") if positive else (out["verdict"] == "weak")
        return out

    pos = [one(c, True) for c in suite.get("positives", [])]
    neg = [one(c, False) for c in suite.get("negatives", [])]
    sims_pos = [p["target_similarity"] for p in pos if p.get("target_similarity") is not None]
    sims_neg = [n["best"]["similarity"] for n in neg if n["best"] and n["best"].get("similarity") is not None]
    summary = {
        "positives": len(pos), "negatives": len(neg),
        "false_nothing_similar": sum(1 for p in pos if p["verdict"] == "weak"),
        "negatives_flagged": sum(1 for n in neg if n["verdict"] == "weak"),
        "target_in_top10": sum(1 for p in pos if p.get("rank") and p["rank"] <= 10),
        "target_similarity_min": min(sims_pos) if sims_pos else None,
        "negative_best_max": max(sims_neg) if sims_neg else None,
        "accuracy": round(sum(x["right"] for x in pos + neg) / max(1, len(pos) + len(neg)), 3),
    }
    return {"mode": mode, "kind": kind, "thresholds": thresholds, "summary": summary, "positives": pos, "negatives": neg}


def run_suite(atlas, suite: dict) -> dict:
    t0 = time.time()
    fn = {"retrieval": run_retrieval, "confidence": run_confidence}.get(suite["type"])
    if fn is None:
        raise ValueError(f"unknown suite type {suite['type']!r}")
    out = fn(atlas, suite)
    out.update(suite_summary(suite), seconds=round(time.time() - t0, 2), semantic=atlas.embedder is not None)
    return out
