"""Administration (US6): allow-list, members, library visibility and ownership, source hosts, audit log."""
from __future__ import annotations

import json
import re
import time

from starlette.routing import Route

from ...access import catalog
from ...auth import members
from ...security import audit
from ..http import ApiError, endpoint

HOST = re.compile(r"^(?=.{1,253}$)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$")


def admin_endpoint(fn):
    return endpoint(fn, auth="admin")


@admin_endpoint
def allowlist_get(req):
    return {"allowlist": members.allowlist(req.ctx.db, req.ctx.settings)}


@admin_endpoint
def allowlist_add(req):
    b = req.json()
    return {"email": members.allow(req.ctx.db, req.actor, str(b.get("email") or ""), str(b.get("note") or ""))}


@admin_endpoint
def allowlist_remove(req):
    email = req.query.get("email") or ""
    if not members.disallow(req.ctx.db, req.ctx.settings, req.actor, email):
        raise LookupError("entry")
    req.ctx.creds.forget()
    return {"ok": True}


@admin_endpoint
def members_get(req):
    return {"members": members.list_members(req.ctx.db, include_removed=req.query.get("removed") == "1")}


@admin_endpoint
def member_patch(req):
    b, mid = req.json(), req.int_path("id")
    if b.get("status") == "removed":
        members.remove(req.ctx.db, req.ctx.settings, req.actor, mid)
        req.ctx.creds.forget()
    elif "role" in b:
        members.set_role(req.ctx.db, req.ctx.settings, req.actor, mid, b["role"])
    else:
        raise ApiError(400, "invalid_request", "send 'role' or 'status': 'removed'")
    return {"ok": True}


@admin_endpoint
def libraries_get(req):
    """Every library by name and owner (what an administrator needs to manage them), without any content."""
    rows = req.ctx.db.all("""SELECT l.id, l.name, l.language, l.visibility, l.created_at, m.id AS owner_id, m.email AS owner_email,
                             m.status AS owner_status, (SELECT COUNT(*) FROM versions v WHERE v.lib_id=l.id) AS releases
                             FROM libraries l JOIN members m ON m.id=l.owner_id WHERE l.kind='library' ORDER BY l.name, l.id""")
    return {"libraries": [dict(r) for r in rows]}


@admin_endpoint
def visibility(req):
    catalog.set_visibility(req.ctx.db, req.member, req.int_path("id"), req.json().get("visibility"), req.addr)
    return {"ok": True}


@admin_endpoint
def owner(req):
    m = req.json().get("member")
    if not isinstance(m, int):
        raise ApiError(400, "invalid_request", "member must be a member id")
    catalog.set_owner(req.ctx.db, req.member, req.int_path("id"), m, req.addr)
    return {"ok": True}


@admin_endpoint
def hosts_get(req):
    return {"source_hosts": [dict(r) for r in req.ctx.db.all("SELECT host, platform, internal, added_at FROM source_hosts ORDER BY host")]}


@admin_endpoint
def hosts_add(req):
    b = req.json()
    host = str(b.get("host") or "").strip().lower()
    if not HOST.match(host):
        raise ApiError(400, "invalid_request", "host must be a domain name such as github.com (no scheme, path or port)")
    if b.get("platform") not in ("github", "gitlab", "gitea"):
        raise ApiError(400, "invalid_request", "platform must be github, gitlab or gitea")
    with req.ctx.db.write() as w:
        w.execute("INSERT OR REPLACE INTO source_hosts(host, platform, internal, added_by, added_at) VALUES(?,?,?,?,?)",
                  (host, b["platform"], 1 if b.get("internal") is True else 0, req.member.id, time.time()))
        audit.record(req.ctx.db, "source_host.add", req.actor, "source_host", host, platform=b["platform"],
                     internal=b.get("internal") is True)
    return {"ok": True}


@admin_endpoint
def hosts_remove(req):
    host = (req.query.get("host") or "").lower()
    with req.ctx.db.write() as w:
        if not w.execute("DELETE FROM source_hosts WHERE host=?", (host,)).rowcount:
            raise LookupError("host")
        audit.record(req.ctx.db, "source_host.remove", req.actor, "source_host", host)
    return {"ok": True}


@admin_endpoint
def audit_get(req):
    q = req.query
    where, args = ["1=1"], []
    if q.get("action"):
        where.append("action LIKE ?")
        args.append(q["action"].replace("%", "") + "%")
    if q.get("actor"):
        where.append("actor_label LIKE ?")
        args.append("%" + q["actor"].replace("%", "") + "%")
    if q.get("outcome") in ("ok", "denied", "failed"):
        where.append("outcome=?")
        args.append(q["outcome"])
    if q.get("before", "").isdigit():
        where.append("id < ?")
        args.append(int(q["before"]))
    limit = min(int(q["limit"]) if q.get("limit", "").isdigit() else 100, 500)
    rows = req.ctx.db.all(f"SELECT * FROM audit_events WHERE {' AND '.join(where)} ORDER BY id DESC LIMIT ?", (*args, limit))
    return {"events": [{**{k: r[k] for k in r.keys() if k != "detail_json"}, "detail": json.loads(r["detail_json"])}
                       for r in rows]}


def routes(ctx) -> list[Route]:
    return [
        Route("/api/admin/allowlist", allowlist_get), Route("/api/admin/allowlist", allowlist_add, methods=["POST"]),
        Route("/api/admin/allowlist", allowlist_remove, methods=["DELETE"]),
        Route("/api/admin/members", members_get), Route("/api/admin/members/{id}", member_patch, methods=["PATCH"]),
        Route("/api/admin/libraries", libraries_get),
        Route("/api/admin/libraries/{id}/visibility", visibility, methods=["POST"]),
        Route("/api/admin/libraries/{id}/owner", owner, methods=["POST"]),
        Route("/api/admin/source-hosts", hosts_get), Route("/api/admin/source-hosts", hosts_add, methods=["POST"]),
        Route("/api/admin/source-hosts", hosts_remove, methods=["DELETE"]),
        Route("/api/admin/audit", audit_get),
    ]
