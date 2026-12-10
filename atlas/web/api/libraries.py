"""Libraries, grants and releases (US3)."""
from __future__ import annotations

from starlette.routing import Route

from ...access import catalog
from ...auth import members
from ..http import ApiError, endpoint


def _lib(req) -> int:
    return req.int_path("id")


@endpoint
def list_(req):
    return {"libraries": catalog.list_libraries(req.ctx.db, req.ctx.store, req.member)}


@endpoint
def create(req):
    b = req.json()
    lib = catalog.create_library(req.ctx.db, req.member, b.get("name"), b.get("language", "java"), req.addr)
    return catalog.library_view(req.ctx.db, req.ctx.store, req.member, catalog.readable_library(req.ctx.db, req.member, lib))


@endpoint
def detail(req):
    return catalog.library_view(req.ctx.db, req.ctx.store, req.member,
                                catalog.readable_library(req.ctx.db, req.member, _lib(req)))


@endpoint
def patch(req):
    catalog.rename_library(req.ctx.db, req.member, _lib(req), req.json().get("name"), req.addr)
    return {"ok": True}


@endpoint
def delete(req):
    catalog.delete_library(req.ctx.db, req.ctx.store, req.member, _lib(req), req.addr)
    return {"ok": True}


@endpoint
def grants(req):
    return {"grants": catalog.grants(req.ctx.db, req.member, _lib(req), req.addr)}


@endpoint
def grant_put(req):
    catalog.set_grant(req.ctx.db, req.member, _lib(req), req.int_path("member"), req.json().get("level"), req.addr)
    return {"ok": True}


@endpoint
def grant_delete(req):
    catalog.remove_grant(req.ctx.db, req.member, _lib(req), req.int_path("member"), req.addr)
    return {"ok": True}


@endpoint
def releases(req):
    lib = catalog.readable_library(req.ctx.db, req.member, _lib(req))
    return {"releases": catalog.library_view(req.ctx.db, req.ctx.store, req.member, lib)["releases"]}


@endpoint
def release_patch(req):
    catalog.need_maintain(req.ctx.db, req.member, _lib(req), req.addr)
    try:
        return req.ctx.store.set_language_version(_lib(req), req.path["version"], req.json().get("language_version"))
    except ValueError as e:
        if "is not indexed" in str(e):
            raise LookupError("release") from None
        raise


@endpoint
def release_delete(req):
    catalog.delete_release(req.ctx.db, req.ctx.store, req.member, _lib(req), req.path["version"], req.addr)
    return {"ok": True}


@endpoint
def member_search(req):
    q = req.query.get("q", "")
    if len(q.strip()) < 2:
        raise ApiError(400, "invalid_request", "type at least two characters")
    return {"members": [m for m in members.find(req.ctx.db, q) if m["id"] != req.member.id]}


def routes(ctx) -> list[Route]:
    return [
        Route("/api/libraries", list_), Route("/api/libraries", create, methods=["POST"]),
        Route("/api/libraries/{id}", detail), Route("/api/libraries/{id}", patch, methods=["PATCH"]),
        Route("/api/libraries/{id}", delete, methods=["DELETE"]),
        Route("/api/libraries/{id}/grants", grants),
        Route("/api/libraries/{id}/grants/{member}", grant_put, methods=["PUT"]),
        Route("/api/libraries/{id}/grants/{member}", grant_delete, methods=["DELETE"]),
        Route("/api/libraries/{id}/releases", releases),
        Route("/api/libraries/{id}/releases/{version}", release_patch, methods=["PATCH"]),
        Route("/api/libraries/{id}/releases/{version}", release_delete, methods=["DELETE"]),
        Route("/api/members", member_search),
    ]
