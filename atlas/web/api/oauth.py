"""OAuth endpoints for MCP clients, the consent API and the MCP endpoint itself (US2)."""
from __future__ import annotations

import contextlib

from mcp.server.auth.routes import build_metadata, create_auth_routes
from mcp.server.auth.settings import ClientRegistrationOptions, RevocationOptions
from pydantic import AnyHttpUrl
from starlette.responses import JSONResponse
from starlette.routing import Route

from ...auth.oauth_provider import SCOPE, Provider
from ...mcp import server as mcp_server
from ..http import ApiError, endpoint, error_response, limited, remote_addr

LIMITED_PATHS = ("/register", "/token", "/revoke", "/authorize")


class Limited:
    """Per-address rate limit in front of the SDK's public OAuth handlers."""

    def __init__(self, ctx, app):
        self.ctx, self.app = ctx, app

    async def __call__(self, scope, receive, send):
        addr = remote_addr(scope, self.ctx.settings)
        try:
            limited(self.ctx, self.ctx.rl_auth, f"ip:{addr}", addr, scope.get("path", ""))
        except ApiError as e:
            return await error_response(e)(scope, receive, send)
        await self.app(scope, receive, send)


def _asgi(handler):
    async def app(scope, receive, send):
        from starlette.requests import Request
        await (await handler(Request(scope, receive)))(scope, receive, send)
    return app


def routes(ctx) -> list:
    s = ctx.settings
    provider = ctx.oauth = Provider(ctx)
    mcp = ctx.mcp = mcp_server.build(ctx)
    reg = ClientRegistrationOptions(enabled=True, valid_scopes=[SCOPE], default_scopes=[SCOPE])
    rev = RevocationOptions(enabled=True)
    issuer = AnyHttpUrl(s.public_url)

    async def as_metadata(request):
        doc = build_metadata(issuer, None, reg, rev).model_dump(exclude_none=True, mode="json")
        doc["issuer"] = s.public_url   # exact string, no trailing slash (RFC 8414 comparison)
        doc["authorization_response_iss_parameter_supported"] = True
        doc["token_endpoint_auth_methods_supported"] = ["none", "client_secret_post", "client_secret_basic"]
        return JSONResponse(doc, headers={"Cache-Control": "public, max-age=3600"})

    async def resource_metadata(request):
        slug = request.path_params["slug"]
        if not mcp_server.SLUG.match(slug):
            return JSONResponse({"error": "not_found", "message": "not found"}, status_code=404)
        # the same answer for every well-formed slug: this document says nothing about whether a project exists
        return JSONResponse({"resource": mcp_server.resource_url(s, slug), "authorization_servers": [s.public_url],
                             "scopes_supported": [SCOPE], "bearer_methods_supported": ["header"],
                             "resource_name": "CodeAtlas"}, headers={"Cache-Control": "public, max-age=3600"})

    @endpoint
    def consent_get(req):
        info = provider.consent_info(req.member, req.query.get("txn") or "")
        if info is None:
            raise LookupError("request")
        return info

    @endpoint
    def consent_post(req):
        b = req.json()
        if b.get("decision") not in ("approve", "deny"):
            raise ApiError(400, "invalid_request", "decision must be 'approve' or 'deny'")
        url = provider.decide(req.member, str(b.get("txn") or ""), b["decision"] == "approve", b.get("project"), req.addr)
        if url is None:
            raise LookupError("request")
        return {"redirect": url}

    async def revoke(request):
        """RFC 7009. Own handler: the SDK's requires a client_secret field, which public clients do not have."""
        from urllib.parse import parse_qs
        from starlette.responses import Response
        from ...security import tokens
        from ..http import read_body
        try:
            form = {k: v[0] for k, v in parse_qs((await read_body(request, 8192)).decode("utf-8", "replace")).items()}
        except ApiError as e:
            return error_response(e)
        client = await provider.get_client(form.get("client_id", ""))
        if client is None or (client.client_secret and not tokens.equal(client.client_secret, form.get("client_secret", ""))):
            return JSONResponse({"error": "unauthorized_client"}, status_code=401)
        token = form.get("token", "")
        found = await provider.load_access_token(token) or await provider.load_refresh_token(client, token)
        if found is not None and found.client_id == client.client_id:
            await provider.revoke_token(found)
        return Response(status_code=200, headers={"Cache-Control": "no-store"})   # also for unknown tokens

    out: list = [Route("/revoke", Limited(ctx, _asgi(revoke)), methods=["POST"]),
                 Route("/.well-known/oauth-authorization-server", as_metadata),
                 Route("/.well-known/oauth-protected-resource/p/{slug}/mcp", resource_metadata),
                 Route("/api/consent", consent_get), Route("/api/consent", consent_post, methods=["POST"]),
                 Route("/p/{slug}/mcp", mcp_server.McpEndpoint(ctx, mcp))]
    for r in create_auth_routes(provider, issuer, client_registration_options=reg, revocation_options=rev):
        if r.path == "/revoke":
            continue
        if r.path in LIMITED_PATHS:
            r.app = Limited(ctx, r.app)
        out.append(r)
    return out


def lifespan(ctx):
    @contextlib.asynccontextmanager
    async def run():
        async with ctx.mcp.session_manager.run():
            yield
    return run()
