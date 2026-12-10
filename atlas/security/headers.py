"""Response headers every answer carries (contracts/http-api.md)."""
from __future__ import annotations

CSP = "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; object-src 'none'"
BASE = [(b"content-security-policy", CSP.encode()), (b"x-content-type-options", b"nosniff"),
        (b"referrer-policy", b"no-referrer"), (b"x-frame-options", b"DENY"),
        (b"cross-origin-opener-policy", b"same-origin"), (b"permissions-policy", b"geolocation=(), camera=(), microphone=()")]
HSTS = (b"strict-transport-security", b"max-age=31536000; includeSubDomains")


class SecurityHeaders:
    """ASGI middleware. Static files are revalidated on every use (ETag), so an upgrade shows at once; everything else is `no-store` unless it says otherwise."""

    def __init__(self, app, https: bool = True):
        self.app = app
        self.extra = BASE + ([HSTS] if https else [])

    async def __call__(self, scope, receive, send):
        if scope["type"] != "http":
            return await self.app(scope, receive, send)
        static = scope.get("path", "").startswith("/static/")

        async def send_with_headers(message):
            if message["type"] == "http.response.start":
                headers = [(k, v) for k, v in message.get("headers", []) if k.lower() != b"server"]
                names = {k.lower() for k, _ in headers}
                headers += [(k, v) for k, v in self.extra if k not in names]
                if b"cache-control" not in names:
                    headers.append((b"cache-control", b"no-cache" if static else b"no-store"))
                message = {**message, "headers": headers}
            await send(message)
        await self.app(scope, receive, send_with_headers)
