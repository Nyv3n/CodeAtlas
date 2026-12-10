"""Sign-in, sign-out and the current member (US1)."""
from __future__ import annotations

import html
import secrets

from starlette.responses import HTMLResponse, RedirectResponse
from starlette.routing import Route

from ...auth import members, sessions, txn
from ...auth.google import SignInError
from ...security import audit, tokens
from ...security.audit import Actor
from ...security.egress import EgressError
from ..http import ApiError, endpoint

LOGIN_COOKIE = "__Host-atlas_login"
REFUSED = ("Sign-in was not possible. If you expected to have access, ask the administrator of this service. "
           "<a href=\"/\">Back</a>")


def safe_next(value: str | None) -> str:
    """Only paths on this site are accepted as a return target."""
    if not value or not value.startswith("/") or value.startswith("//") or "\\" in value \
            or any(ord(c) < 32 for c in value) or len(value) > 500:
        return "/"
    return value


def _page(text: str, status: int) -> HTMLResponse:
    """A sign-in result page in the look of the sign-in screen (docs/gui-spec.md, Sign-in). `text` is fixed HTML."""
    return HTMLResponse(
        '<!doctype html><html lang="en"><head><meta charset="utf-8">'
        '<meta name="viewport" content="width=device-width, initial-scale=1"><title>Sign in · CodeAtlas</title>'
        '<script src="/static/theme.js"></script><link rel="stylesheet" href="/static/tokens.css">'
        '<link rel="stylesheet" href="/static/style.css"></head><body class="signed-out"><main id="main">'
        '<div class="signin"><div class="signin-card"><div class="brand"><span>CodeAtlas</span></div>'
        f'<h1>Sign in</h1><p>{text}</p></div></div></main></body></html>', status_code=status)


def _refuse(ctx, addr: str, reason: str, audited: bool = False) -> HTMLResponse:
    if not audited:
        audit.record(ctx.db, "signin.refused", Actor(None, "anonymous", addr), outcome="denied", reason=reason)
    r = _page(REFUSED, 403)
    r.delete_cookie(LOGIN_COOKIE, path="/", secure=True, httponly=True, samesite="lax")
    return r


@endpoint(auth="public", limit="auth")
def login(req):
    ctx = req.ctx
    verifier, nonce, binder = secrets.token_urlsafe(48), secrets.token_urlsafe(24), tokens.new_secret("txn")
    state = txn.put(ctx.db, "web", {"nonce": nonce, "verifier": verifier, "next": safe_next(req.query.get("next")),
                                    "binder": tokens.hash_secret(binder)})
    try:
        url = ctx.google.authorization_url(state, nonce, verifier)
    except EgressError:
        return _page("Sign-in is unavailable at the moment: the identity provider cannot be reached.", 503)
    r = RedirectResponse(url, status_code=302)
    r.set_cookie(LOGIN_COOKIE, binder, max_age=txn.TTL, path="/", secure=True, httponly=True, samesite="lax")
    return r


@endpoint(auth="public", limit="auth")
def callback(req):
    ctx = req.ctx
    data = txn.take(ctx.db, req.query.get("state"), "web")
    if data is None:
        return _refuse(ctx, req.addr, "unknown or expired state")
    binder = req.request.cookies.get(LOGIN_COOKIE) or ""
    if not tokens.equal(tokens.hash_secret(binder), data["binder"]):
        return _refuse(ctx, req.addr, "sign-in was started in another browser")
    code = req.query.get("code")
    if req.query.get("error") or not code:
        return _refuse(ctx, req.addr, f"identity provider returned: {str(req.query.get('error'))[:60]}")
    try:
        ident = ctx.google.exchange(code, data["verifier"], data["nonce"])
    except SignInError as e:
        return _refuse(ctx, req.addr, e.reason)
    try:
        member = members.admit(ctx.db, ctx.settings, ident, req.addr)
    except SignInError:
        return _refuse(ctx, req.addr, "", audited=True)
    secret = sessions.create(ctx.db, member.id)
    r = RedirectResponse(data["next"], status_code=303)
    r.set_cookie(sessions.COOKIE, secret, max_age=sessions.MAX_AGE, path="/", secure=True, httponly=True, samesite="lax")
    r.delete_cookie(LOGIN_COOKIE, path="/", secure=True, httponly=True, samesite="lax")
    return r


@endpoint
def logout(req):
    sessions.destroy(req.ctx.db, req.request.cookies.get(sessions.COOKIE) or "")
    audit.record(req.ctx.db, "signout", req.actor, "member", req.member.id)
    from starlette.responses import JSONResponse
    r = JSONResponse({"ok": True})
    r.delete_cookie(sessions.COOKIE, path="/", secure=True, httponly=True, samesite="lax")
    return r


@endpoint
def me(req):
    m = req.member
    return {"member": {"id": m.id, "email": m.email, "name": m.name, "role": m.role},
            "csrf": req.session.csrf_token, "public_url": req.ctx.settings.public_url}


def routes() -> list[Route]:
    return [Route("/auth/login", login), Route("/auth/callback", callback),
            Route("/auth/logout", logout, methods=["POST"]), Route("/api/me", me)]


__all__ = ["routes", "safe_next", "ApiError", "html"]
