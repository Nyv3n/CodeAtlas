"""Editor hook endpoint (FR-057, decision D-016): a client-side hook posts a file the agent just wrote; the file is
indexed into the member's working copy and checked, and the answer is in Claude Code's hook output format."""
from __future__ import annotations

import anyio
from starlette.requests import Request
from starlette.responses import JSONResponse
from starlette.routing import Route

from ...mcp.server import SLUG
from ...retrieval.tools import NoScope, Toolbox
from ..http import ApiError, error_response, limited, read_body, remote_addr

MAX_LINES = 12


def hook_output(name: str, out: dict) -> dict:
    """Claude Code PostToolUse hook output for a reindex result."""
    if out.get("error"):
        return {}
    if out.get("problems"):
        lines = [f"CodeAtlas found {len(out['problems'])} problem(s) in {name}:"]
        for p in out["problems"][:MAX_LINES]:
            sug = p.get("did_you_mean") or p.get("suggest") or p.get("exists_in_other_versions")
            lines.append(f"- line {p.get('line')}: {p.get('problem')}" + (
                f" (did you mean: {', '.join(map(str, sug)) if isinstance(sug, list) else sug})" if sug else ""))
        lines.append("These calls do not exist in the indexed code. Look the API up (search / get_type) and fix them.")
        return {"decision": "block", "reason": "\n".join(lines)}
    if out.get("missing_docs"):
        names = ", ".join(m["method"] for m in out["missing_docs"][:8])
        return {"hookSpecificOutput": {"hookEventName": "PostToolUse", "additionalContext": (
            f"CodeAtlas: {len(out['missing_docs'])} public method(s) in {name} have no {out['doc_comment']}: {names}. "
            f"Add a one-line {out['doc_comment']} (what it does, plus a short example call, e.g. {out['doc_example']}) "
            "so later searches find and reuse them.")}}
    return {}


def routes(ctx) -> list[Route]:
    limit = (ctx.settings.limits.file_mb << 20) + 1024

    def work(slug: str, token: str | None, path: str, deleted: bool, body: bytes):
        cred = ctx.creds.verify(token, ("connection", "access"))
        p = ctx.db.one("SELECT id FROM projects WHERE slug=?", (slug,)) if cred is not None and SLUG.match(slug) else None
        if p is None or cred.project_id != p["id"]:
            return None
        box = Toolbox(ctx, cred.member, p["id"], "hook")
        try:
            box.scope()
        except NoScope:
            return None
        if deleted:
            out = box.reindex(deleted=[path], channel="hook")
        else:
            out = box.reindex(files=[{"path": path, "content": body.decode("utf-8", errors="replace")}], channel="hook")
        return cred.id, hook_output(path.rsplit("/", 1)[-1], out)

    async def file(request: Request):
        addr = remote_addr(request, ctx.settings)
        kind, _, value = (request.headers.get("authorization") or "").partition(" ")
        token = value.strip() if kind.lower() == "bearer" else None
        try:
            body = await read_body(request, limit)
            res = await anyio.to_thread.run_sync(work, request.path_params["slug"], token,
                                                 request.query_params.get("path", ""),
                                                 request.query_params.get("deleted") == "1", body)
            if res is None:
                limited(ctx, ctx.rl_auth, f"ip:{addr}", addr, "hook")
                raise ApiError(401, "unauthenticated", "authentication required",
                               {"WWW-Authenticate": 'Bearer realm="codeatlas"'})
            limited(ctx, ctx.rl_req, f"cred:{res[0]}", addr, "hook")
        except ApiError as e:
            return error_response(e)
        return JSONResponse(res[1], headers={"Cache-Control": "no-store"})

    return [Route("/hook/v1/p/{slug}/file", file, methods=["POST"])]
