"""Projects: named sub-sets of libraries an agent connection is bound to (US4)."""
from __future__ import annotations

from starlette.routing import Route

from ...access import catalog
from ..http import endpoint


def _view(req, pid: int) -> dict:
    return catalog.project_view(req.ctx.db, req.member, catalog.project_row(req.ctx.db, req.member, pid))


@endpoint
def list_(req):
    return {"projects": catalog.list_projects(req.ctx.db, req.member)}


@endpoint
def create(req):
    b = req.json()
    pid = catalog.create_project(req.ctx.db, req.member, b.get("name"), b.get("language"), b.get("language_version"), req.addr)
    return _view(req, pid)


@endpoint
def detail(req):
    return _view(req, req.int_path("id"))


@endpoint
def patch(req):
    catalog.update_project(req.ctx.db, req.member, req.int_path("id"), req.json(), req.addr)
    return _view(req, req.int_path("id"))


@endpoint
def delete(req):
    catalog.delete_project(req.ctx.db, req.ctx.store, req.member, req.int_path("id"), req.addr)
    req.ctx.creds.forget()
    return {"ok": True}


@endpoint
def library_put(req):
    b = req.json()
    catalog.put_project_library(req.ctx.db, req.ctx.store, req.member, req.int_path("id"), req.int_path("library"),
                                b.get("alias"), b.get("pinned_version"), req.addr)
    return _view(req, req.int_path("id"))


@endpoint
def library_delete(req):
    catalog.remove_project_library(req.ctx.db, req.member, req.int_path("id"), req.int_path("library"), req.addr)
    return _view(req, req.int_path("id"))


@endpoint
def member_put(req):
    catalog.share_project(req.ctx.db, req.member, req.int_path("id"), req.int_path("member"), req.addr)
    return _view(req, req.int_path("id"))


@endpoint
def member_delete(req):
    catalog.unshare_project(req.ctx.db, req.ctx.store, req.member, req.int_path("id"), req.int_path("member"), req.addr)
    req.ctx.creds.forget()
    return {"ok": True}


def routes(ctx) -> list[Route]:
    return [
        Route("/api/projects", list_), Route("/api/projects", create, methods=["POST"]),
        Route("/api/projects/{id}", detail), Route("/api/projects/{id}", patch, methods=["PATCH"]),
        Route("/api/projects/{id}", delete, methods=["DELETE"]),
        Route("/api/projects/{id}/libraries/{library}", library_put, methods=["PUT"]),
        Route("/api/projects/{id}/libraries/{library}", library_delete, methods=["DELETE"]),
        Route("/api/projects/{id}/members/{member}", member_put, methods=["PUT"]),
        Route("/api/projects/{id}/members/{member}", member_delete, methods=["DELETE"]),
    ]
