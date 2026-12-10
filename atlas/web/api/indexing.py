"""Getting code in through the website: archive upload, linked Git repository, job status, script sign-in approval,
proof-of-concept import (US5)."""
from __future__ import annotations

import time
from urllib.parse import parse_qs

import anyio
from starlette.responses import JSONResponse
from starlette.routing import Route

from ...access import catalog, policy
from ...auth import device
from ...index import forge
from ...index import jobs as J
from ...security import audit
from ..http import ApiError, endpoint, read_body


def archive_bytes(content_type: str, body: bytes) -> bytes:
    """The archive from a request body: sent as-is, or as the single file of a multipart form."""
    if content_type.startswith("multipart/form-data"):
        import email.parser
        import email.policy
        msg = email.parser.BytesParser(policy=email.policy.HTTP).parsebytes(
            b"Content-Type: " + content_type.encode("latin-1") + b"\r\n\r\n" + body)
        for part in msg.iter_parts():
            if part.get_filename():
                return part.get_payload(decode=True) or b""
        raise ApiError(400, "invalid_request", "the form contains no file")
    return body


def submit_archive(ctx, member, library_id: int, version: str, data: bytes, channel: str,
                   language_version: str | None, addr: str) -> int:
    catalog.need_maintain(ctx.db, member, library_id, addr)
    catalog.check_version(version)
    if not data:
        raise ApiError(400, "invalid_request", "the archive is empty")
    if data[:2] not in (b"PK", b"\x1f\x8b"):
        raise ApiError(400, "invalid_request", "send a zip or tar.gz archive")
    return ctx.jobs.submit("index", library_id, version, {"channel": channel, "language_version": language_version},
                           member.id, payload=data)


def _form(req) -> dict:
    return {k: v[0] for k, v in parse_qs(req.body.decode("utf-8", "replace")).items()}


def routes(ctx) -> list[Route]:
    ctx.jobs = J.Jobs(ctx)
    max_archive = (ctx.settings.limits.archive_mb << 20) + (1 << 20)

    @endpoint(raw=True)
    async def upload(req):
        body = await read_body(req.request, max_archive)
        data = archive_bytes(req.request.headers.get("content-type", ""), body)
        job = await anyio.to_thread.run_sync(
            submit_archive, ctx, req.member, req.int_path("id"), req.path["version"], data, "upload",
            req.query.get("language_version") or None, req.addr)
        return JSONResponse({"job": job}, status_code=202)

    @endpoint
    def link_put(req):
        lib = req.int_path("id")
        catalog.need_manage(ctx.db, req.member, lib, req.addr)
        b = req.json()
        token = b.get("token")
        repo = forge.parse_repo_url(ctx.egress, str(b.get("url") or ""))
        if not isinstance(token, str) or not 8 <= len(token) <= 500 or any(c.isspace() for c in token):
            raise ApiError(400, "invalid_request", "an access token is required")
        with ctx.db.write() as w:
            w.execute("""INSERT OR REPLACE INTO source_links(library_id, url, token_enc, linked_by, linked_at)
                         VALUES(?,?,?,?,?)""", (lib, repo.url, ctx.vault.encrypt(token), req.member.id, time.time()))
            audit.record(ctx.db, "source_link.set", req.actor, "library", lib, url=repo.url)
        return {"url": repo.url, "platform": repo.platform}

    @endpoint
    def link_delete(req):
        lib = req.int_path("id")
        catalog.need_manage(ctx.db, req.member, lib, req.addr)
        with ctx.db.write() as w:
            if w.execute("DELETE FROM source_links WHERE library_id=?", (lib,)).rowcount:
                audit.record(ctx.db, "source_link.remove", req.actor, "library", lib)
        return {"ok": True}

    @endpoint
    def fetch(req):
        lib = req.int_path("id")
        catalog.need_maintain(ctx.db, req.member, lib, req.addr)
        b = req.json()
        ref = forge.check_ref(b.get("ref"))
        version = catalog.check_version(b.get("version") or ref.rsplit("/", 1)[-1].removeprefix("v"))
        link = ctx.db.one("SELECT url FROM source_links WHERE library_id=?", (lib,))
        if link is None:
            raise ApiError(400, "invalid_request", "this library has no linked repository")
        forge.parse_repo_url(ctx.egress, link["url"])   # the host may have been removed since
        job = ctx.jobs.submit("git_fetch", lib, version,
                              {"ref": ref, "channel": "git", "source_ref": ref,
                               "language_version": b.get("language_version") or None}, req.member.id)
        return JSONResponse({"job": job}, status_code=202)

    @endpoint
    def job_get(req):
        j = J.view(ctx.db, req.int_path("id"))
        if j is None or (j["created_by"] != req.member.id and not (
                j["library_id"] and policy.can_maintain(ctx.db, req.member, j["library_id"]))):
            raise LookupError("job")
        return j

    @endpoint
    def device_get(req):
        d = device.describe(ctx.db, req.member, req.path["code"])
        if d is None:
            raise LookupError("code")
        return d

    @endpoint
    def device_post(req):
        decision = req.json().get("decision")
        if decision not in ("approve", "deny"):
            raise ApiError(400, "invalid_request", "decision must be 'approve' or 'deny'")
        if not device.decide(ctx.db, req.member, req.path["code"], decision == "approve", req.addr):
            raise LookupError("code")
        return {"ok": True}

    @endpoint(auth="public", limit="auth", max_body=4096)
    def device_authorize(req):
        lib = _form(req).get("library") or None
        if lib is not None:
            catalog.check_name(lib, "library")
        return device.start(ctx.db, ctx.settings, lib)

    @endpoint(auth="public", limit="auth", max_body=4096)
    def device_token(req):
        status, body = device.poll(ctx.db, ctx.creds, _form(req).get("device_code", ""))
        return JSONResponse(body, status_code=status, headers={"Cache-Control": "no-store"})

    @endpoint(auth="admin", raw=True)
    async def import_poc(req):
        body = await read_body(req.request, 4 * max_archive)
        data = archive_bytes(req.request.headers.get("content-type", ""), body)
        if data[:16] != b"SQLite format 3\x00":
            raise ApiError(400, "invalid_request", "send the proof of concept's atlas.db")
        job = await anyio.to_thread.run_sync(
            lambda: ctx.jobs.submit("import", None, None, {}, req.member.id, payload=data))
        audit.record(ctx.db, "import.poc", req.actor, "job", job)
        return JSONResponse({"job": job}, status_code=202)

    return [
        Route("/api/libraries/{id}/releases/{version}/archive", upload, methods=["POST"]),
        Route("/api/libraries/{id}/source-link", link_put, methods=["PUT"]),
        Route("/api/libraries/{id}/source-link", link_delete, methods=["DELETE"]),
        Route("/api/libraries/{id}/fetch", fetch, methods=["POST"]),
        Route("/api/jobs/{id}", job_get),
        Route("/api/device/{code}", device_get), Route("/api/device/{code}", device_post, methods=["POST"]),
        Route("/device/authorize", device_authorize, methods=["POST"]),
        Route("/device/token", device_token, methods=["POST"]),
        Route("/api/admin/import", import_poc, methods=["POST"]),
    ]
