"""Plumbing shared by every HTTP endpoint: the application context, request wrapper, authentication by web session,
CSRF and Origin checks, rate limiting, and JSON errors of one shape.

Endpoints are plain functions `fn(req) -> dict | list | Response`; `endpoint(...)` turns them into Starlette
handlers. They run in a worker thread, so they may use the database directly.
"""
from __future__ import annotations

import ipaddress
import json
import time
from dataclasses import dataclass, field

import anyio
from starlette.requests import Request
from starlette.responses import JSONResponse, Response

from ..access.policy import Member
from ..auth import sessions
from ..security import audit, tokens
from ..security.audit import Actor

MAX_JSON_BODY = 1 << 20


class ApiError(Exception):
    def __init__(self, status: int, code: str, message: str, headers: dict | None = None):
        super().__init__(message)
        self.status, self.code, self.message, self.headers = status, code, message, headers or {}


def not_found() -> ApiError:
    """One answer for "does not exist" and "not yours to see" (FR-011)."""
    return ApiError(404, "not_found", "not found")


def error_response(e: ApiError) -> JSONResponse:
    return JSONResponse({"error": e.code, "message": e.message}, status_code=e.status,
                        headers={"Cache-Control": "no-store", **e.headers})


def remote_addr(scope_or_request, settings) -> str:
    """The client's address. Forwarding headers count only when the direct peer is a configured proxy."""
    scope = getattr(scope_or_request, "scope", scope_or_request)
    peer = (scope.get("client") or ("", 0))[0] or ""
    if peer in settings.trusted_proxies:
        for k, v in scope.get("headers", []):
            if k == b"x-forwarded-for":
                for part in reversed(v.decode("latin-1").split(",")):
                    cand = part.strip()
                    try:
                        ipaddress.ip_address(cand)
                    except ValueError:
                        continue
                    if cand not in settings.trusted_proxies:
                        return cand
    return peer


@dataclass
class Req:
    request: Request
    ctx: object
    body: bytes = b""
    session: sessions.Session | None = None
    addr: str = ""
    _json: object = field(default=None, repr=False)

    @property
    def member(self) -> Member:
        return self.session.member

    @property
    def actor(self) -> Actor:
        if self.session is None:
            return Actor(None, "anonymous", self.addr)
        return Actor(self.session.member.id, self.session.member.email, self.addr)

    @property
    def path(self) -> dict:
        return self.request.path_params

    @property
    def query(self):
        return self.request.query_params

    def json(self) -> dict:
        if self._json is None:
            try:
                self._json = json.loads(self.body.decode("utf-8")) if self.body else {}
            except (ValueError, UnicodeDecodeError):
                raise ApiError(400, "invalid_request", "the request body is not valid JSON") from None
            if not isinstance(self._json, dict):
                raise ApiError(400, "invalid_request", "the request body must be a JSON object")
        return self._json

    def int_path(self, name: str) -> int:
        try:
            return int(self.path[name])
        except (KeyError, ValueError):
            raise not_found() from None


def limited(ctx, limiter, key: str, addr: str, what: str) -> None:
    """Raise 429 when `key` is over its rate; one audit entry per key and minute."""
    wait = limiter.check(key)
    if wait <= 0:
        return
    now = time.monotonic()
    last = ctx.limit_audited.get(key, 0)
    if now - last > 60:
        if len(ctx.limit_audited) > 10_000:
            ctx.limit_audited.clear()
        ctx.limit_audited[key] = now
        try:
            audit.record(ctx.db, "rate_limit", Actor(None, key.split(":", 1)[0], addr), "endpoint", what,
                         outcome="denied")
        except Exception:
            pass
    raise ApiError(429, "rate_limited", "too many requests", {"Retry-After": str(max(1, int(wait + 0.999)))})


async def read_body(request: Request, limit: int) -> bytes:
    declared = request.headers.get("content-length")
    if declared and declared.isdigit() and int(declared) > limit:
        raise ApiError(413, "too_large", "the request body is too large")
    chunks, size = [], 0
    async for chunk in request.stream():
        size += len(chunk)
        if size > limit:
            raise ApiError(413, "too_large", "the request body is too large")
        chunks.append(chunk)
    return b"".join(chunks)


def session_of(ctx, request: Request) -> sessions.Session | None:
    return sessions.get(ctx.db, request.cookies.get(sessions.COOKIE))


def check_csrf(ctx, request: Request, session: sessions.Session) -> None:
    """State-changing cookie requests must come from our own pages: matching Origin and the session's CSRF token."""
    origin = request.headers.get("origin")
    if origin != ctx.settings.public_url:
        raise ApiError(403, "forbidden", "cross-site request refused")
    sent = request.headers.get("x-csrf-token") or ""
    if not tokens.equal(sent, session.csrf_token):
        raise ApiError(403, "forbidden", "missing or wrong CSRF token")


def endpoint(fn=None, *, auth: str = "session", limit: str = "req", max_body: int = MAX_JSON_BODY, raw: bool = False):
    """auth: 'session' (signed-in member), 'admin', or 'public'. limit: 'req' (per session) or 'auth' (per address,
    the strict bucket for sign-in-like endpoints). raw: the handler reads the body itself (uploads)."""
    def wrap(fn):
        async def handler(request: Request) -> Response:
            ctx = request.app.state.ctx
            addr = remote_addr(request, ctx.settings)
            try:
                session = None
                if limit == "auth":
                    limited(ctx, ctx.rl_auth, f"ip:{addr}", addr, request.url.path)
                if auth != "public":
                    session = await anyio.to_thread.run_sync(session_of, ctx, request)
                    if session is None:
                        raise ApiError(401, "unauthenticated", "sign in first")
                    limited(ctx, ctx.rl_req, f"session:{session.id_hash[:16]}", addr, request.url.path)
                    if request.method not in ("GET", "HEAD"):
                        check_csrf(ctx, request, session)
                    if auth == "admin" and not session.member.is_admin:
                        audit.record(ctx.db, "admin.denied", Actor(session.member.id, session.member.email, addr),
                                     "endpoint", request.url.path, outcome="denied")
                        raise ApiError(403, "forbidden", "administrators only")
                body = b"" if raw or request.method in ("GET", "HEAD") else await read_body(request, max_body)
                req = Req(request, ctx, body, session, addr)
                out = await fn(req) if raw else await anyio.to_thread.run_sync(fn, req)
            except ApiError as e:
                return error_response(e)
            except LookupError:
                return error_response(not_found())
            except PermissionError as e:
                return error_response(ApiError(403, "forbidden", str(e) or "not allowed"))
            except ValueError as e:
                return error_response(ApiError(400, "invalid_request", str(e)))
            if isinstance(out, Response):
                return out
            return JSONResponse(out if out is not None else {}, headers={"Cache-Control": "no-store"})
        handler.__name__ = fn.__name__
        return handler
    return wrap(fn) if fn is not None else wrap
