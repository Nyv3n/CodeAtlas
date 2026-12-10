"""Connection credentials (agents without a browser) and indexing tokens (scripts). The secret is in the answer to
the creating request and nowhere afterwards."""
from __future__ import annotations

from starlette.routing import Route

from ...access import catalog
from ...auth.credentials import DAY, LIFETIME
from ...security import audit
from ..http import ApiError, endpoint


def _ttl(body: dict, kind: str) -> float:
    days = body.get("days")
    if days is None:
        return LIFETIME[kind]
    if not isinstance(days, (int, float)) or isinstance(days, bool):
        raise ApiError(400, "invalid_request", "days must be a number")
    return float(days) * DAY


@endpoint
def project_list(req):
    p = catalog.project_row(req.ctx.db, req.member, req.int_path("id"))
    return {"credentials": req.ctx.creds.listing(req.member.id, "connection", p["id"])}


@endpoint
def project_create(req):
    p = catalog.project_row(req.ctx.db, req.member, req.int_path("id"))
    b = req.json()
    cid, secret, exp = req.ctx.creds.issue("connection", req.member.id, project_id=p["id"], label=str(b.get("label") or ""),
                                           ttl=_ttl(b, "connection"), actor=req.actor)
    return {"id": cid, "secret": secret, "expires_at": exp,
            "mcp_url": req.ctx.settings.url(f"/p/{p['slug']}/mcp")}


@endpoint
def indexing_list(req):
    return {"credentials": req.ctx.creds.listing(req.member.id, "indexing")}


@endpoint
def indexing_create(req):
    b = req.json()
    lib = b.get("library")
    if lib is not None:
        if not isinstance(lib, int):
            raise ApiError(400, "invalid_request", "library must be a library id")
        catalog.need_maintain(req.ctx.db, req.member, lib, req.addr)
    cid, secret, exp = req.ctx.creds.issue("indexing", req.member.id, library_id=lib, label=str(b.get("label") or ""),
                                           ttl=_ttl(b, "indexing"), actor=req.actor)
    return {"id": cid, "secret": secret, "expires_at": exp}


@endpoint
def revoke(req):
    cid = req.int_path("id")
    r = req.ctx.db.one("SELECT member_id FROM credentials WHERE id=?", (cid,))
    if r is None or (r["member_id"] != req.member.id and not req.member.is_admin):
        raise LookupError("credential")
    req.ctx.creds.revoke(cid, req.actor)
    return {"ok": True}


def routes(ctx) -> list[Route]:
    return [
        Route("/api/projects/{id}/credentials", project_list),
        Route("/api/projects/{id}/credentials", project_create, methods=["POST"]),
        Route("/api/indexing-tokens", indexing_list), Route("/api/indexing-tokens", indexing_create, methods=["POST"]),
        Route("/api/credentials/{id}", revoke, methods=["DELETE"]),
    ]


__all__ = ["routes", "audit"]
