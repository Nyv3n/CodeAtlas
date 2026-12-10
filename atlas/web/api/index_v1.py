"""The indexing interface for scripts (`/index/v1/*`, FR-051): everything a local script needs to get a library in,
authenticated by an indexing token and by nothing else."""
from __future__ import annotations

import anyio
from starlette.requests import Request
from starlette.responses import JSONResponse, Response
from starlette.routing import Route

from ...access import catalog, policy
from ...index import extractors as X
from ...index import jobs as J
from ...index.store import is_build_file
from ...retrieval.tools import check_path
from ..http import ApiError, Req, error_response, limited, not_found, read_body, remote_addr
from .indexing import submit_archive


def routes(ctx) -> list[Route]:
    limits = ctx.settings.limits
    max_archive = (limits.archive_mb << 20) + (1 << 20)

    def token_endpoint(fn=None, *, raw: bool = False, max_body: int = 1 << 20):
        def wrap(fn):
            async def handler(request: Request) -> Response:
                addr = remote_addr(request, ctx.settings)
                try:
                    kind, _, value = (request.headers.get("authorization") or "").partition(" ")
                    cred = await anyio.to_thread.run_sync(
                        ctx.creds.verify, value.strip() if kind.lower() == "bearer" else None, ("indexing",))
                    if cred is None:
                        limited(ctx, ctx.rl_auth, f"ip:{addr}", addr, "index/v1")
                        raise ApiError(401, "unauthenticated", "a valid indexing token is required",
                                       {"WWW-Authenticate": 'Bearer realm="codeatlas-index"'})
                    limited(ctx, ctx.rl_req, f"cred:{cred.id}", addr, "index/v1")
                    body = b"" if raw or request.method == "GET" else await read_body(request, max_body)
                    req = Req(request, ctx, body, None, addr)
                    req.cred = cred
                    out = await fn(req) if raw else await anyio.to_thread.run_sync(fn, req)
                except ApiError as e:
                    return error_response(e)
                except LookupError:
                    return error_response(not_found())
                except PermissionError as e:
                    return error_response(ApiError(403, "forbidden", str(e)))
                except ValueError as e:
                    return error_response(ApiError(400, "invalid_request", str(e)))
                return out if isinstance(out, Response) else JSONResponse(out, headers={"Cache-Control": "no-store"})
            return handler
        return wrap(fn) if fn is not None else wrap

    def allowed(cred) -> list:
        """Libraries this token may index into: the one it is bound to, or all its member may maintain."""
        rows = ctx.db.all("SELECT * FROM libraries WHERE kind='library' ORDER BY name, id")
        return [r for r in rows if policy.can_maintain(ctx.db, cred.member, r["id"])
                and (cred.library_id is None or cred.library_id == r["id"])]

    def library(req):
        name = req.path["name"]
        rows = [r for r in allowed(req.cred) if r["name"] == name]
        own = [r for r in rows if r["owner_id"] == req.cred.member.id]
        if own:
            return own[0]
        if len(rows) == 1:
            return rows[0]
        if rows:
            raise ApiError(409, "ambiguous", "several libraries you may index have this name: use a token bound to one")
        raise LookupError("library")

    @token_endpoint
    def libraries(req):
        return {"libraries": [{"id": r["id"], "name": r["name"], "language": r["language"],
                               "releases": [v["version"] for v in ctx.store.versions(r["id"])]}
                              for r in allowed(req.cred)]}

    @token_endpoint(raw=True)
    async def archive(req):
        body = await read_body(req.request, max_archive)
        lib = await anyio.to_thread.run_sync(library, req)
        job = await anyio.to_thread.run_sync(
            submit_archive, ctx, req.cred.member, lib["id"], req.path["version"], body, "api",
            req.query.get("language_version") or None, req.addr)
        return JSONResponse({"job": job}, status_code=202)

    @token_endpoint(max_body=(limits.batch_mb << 20) + (1 << 20))
    def files(req):
        lib = library(req)
        version = catalog.check_version(req.path["version"])
        b = req.json()
        sent, deleted = b.get("files") or [], b.get("deleted") or []
        if not isinstance(sent, list) or not isinstance(deleted, list) or not (sent or deleted):
            raise ApiError(400, "invalid_request", "send `files` ([{path, content}]) and/or `deleted` ([path])")
        ext = X.get(lib["language"])
        sources, build, skipped, total = {}, {}, [], 0
        for f in sent:
            if not isinstance(f, dict) or not isinstance(f.get("content"), str):
                raise ApiError(400, "invalid_request", "every file needs `path` and `content` (text)")
            path = check_path(f.get("path"))
            size = len(f["content"].encode("utf-8"))
            total += size
            if size > limits.file_mb << 20:
                skipped.append({"path": path, "reason": f"larger than {limits.file_mb} MB"})
            elif ext.handles(path):
                sources[path] = f["content"]
            elif is_build_file(path):
                build[path] = f["content"]
            else:
                skipped.append({"path": path, "reason": "not a source file"})
        if total > limits.batch_mb << 20:
            raise ApiError(413, "too_large", f"more than {limits.batch_mb} MB in one call")
        gone = [p for p in (check_path(p) for p in deleted) if ext.handles(p)]
        out = ctx.store.index_files(lib["id"], version, sources, gone, build_files=build or None, channel="api",
                                    indexed_by=req.cred.member.id)
        return {"indexed": len(sources), "removed": len(gone), "skipped": skipped, "entries": out["symbols"],
                "new_entries": out["new_entries"], "language_version": out["language_version"]}

    @token_endpoint
    def release_delete(req):
        lib = library(req)
        catalog.delete_release(ctx.db, ctx.store, req.cred.member, lib["id"], req.path["version"], req.addr)
        return Response(status_code=204)

    @token_endpoint
    def job(req):
        j = J.view(ctx.db, req.int_path("id"))
        if j is None or j["created_by"] != req.cred.member.id or (
                req.cred.library_id is not None and j["library_id"] != req.cred.library_id):
            raise LookupError("job")
        return {k: j[k] for k in ("status", "progress", "counts", "error")}

    @token_endpoint
    def undescribed(req):
        lib = library(req)
        q = req.query
        limit = min(int(q["limit"]) if q.get("limit", "").isdigit() else 50, 200)
        rows = ctx.store.undescribed(lib["id"], limit, int(q["cursor"]) if q.get("cursor", "").isdigit() else 0)
        return {"items": [{"key": r["key"], "content_hash": r["content_hash"], "fqn": r["fqn"], "kind": r["kind"],
                           "signature": r["signature"], "doc": r["javadoc"], "source": (r["source"] or "")[:6000]}
                          for r in rows], "cursor": rows[-1]["id"] if rows else None}

    @token_endpoint(max_body=2 << 20)
    def descriptions(req):
        lib = library(req)
        items = req.json().get("items")
        if not isinstance(items, list) or not items or len(items) > 500:
            raise ApiError(400, "invalid_request", "items must be a list of 1-500 {key, content_hash, text}")
        rows = []
        for it in items:
            if not isinstance(it, dict) or not all(isinstance(it.get(k), str) and it.get(k)
                                                   for k in ("key", "content_hash", "text")):
                raise ApiError(400, "invalid_request", "every item needs key, content_hash and text")
            if len(it["text"]) > 600:
                raise ApiError(400, "invalid_request", "a description has at most 600 characters")
            rows.append((it["key"], it["content_hash"], it["text"].strip()))
        model = str(req.json().get("model") or "")[:80]
        return {"stored": ctx.store.set_summaries(lib["id"], rows, req.cred.member.id, model)}

    base = "/index/v1"
    return [
        Route(f"{base}/libraries", libraries),
        Route(f"{base}/libraries/{{name}}/releases/{{version}}/archive", archive, methods=["POST"]),
        Route(f"{base}/libraries/{{name}}/releases/{{version}}/files", files, methods=["POST"]),
        Route(f"{base}/libraries/{{name}}/releases/{{version}}", release_delete, methods=["DELETE"]),
        Route(f"{base}/jobs/{{id}}", job),
        Route(f"{base}/libraries/{{name}}/undescribed", undescribed),
        Route(f"{base}/libraries/{{name}}/descriptions", descriptions, methods=["POST"]),
    ]
