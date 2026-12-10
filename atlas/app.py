"""The application: one Starlette app serving the web interface, its API, the OAuth endpoints, the indexing
interface and the MCP endpoint (plan.md)."""
from __future__ import annotations

import contextlib
from pathlib import Path
from urllib.parse import urlsplit

from starlette.applications import Starlette
from starlette.responses import FileResponse, JSONResponse
from starlette.routing import Mount, Route
from starlette.staticfiles import StaticFiles

from .auth.credentials import Credentials
from .auth.google import Google
from .config import MODEL_SHA256, Settings
from .db.core import Database
from .index.store import Store
from .security.egress import GOOGLE_HOSTS, Egress
from .security.headers import SecurityHeaders
from .security.ratelimit import RateLimiter
from .security.tokens import Vault

STATIC = Path(__file__).parent / "web" / "static"


class Ctx:
    """Everything a request handler needs. Built once per process."""

    def __init__(self, settings: Settings, *, transport=None, resolver=None, embedder=None):
        self.settings = settings
        self.db = Database(settings.db_path)
        self.vault = Vault(settings.secret_key)
        if embedder is None:
            if settings.fake_embedder:
                from .index.embed import FakeEmbedder
                embedder = FakeEmbedder()
            else:
                from .index.embed import Embedder
                embedder = Embedder(settings.model_dir, MODEL_SHA256)
        self.store = Store(self.db, embedder)
        self.creds = Credentials(self.db)
        hosts = set(GOOGLE_HOSTS) | {urlsplit(settings.google_discovery_url).hostname or ""}
        self.egress = Egress(self.db, hosts, transport=transport, **({"resolver": resolver} if resolver else {}))
        self.google = Google(settings, self.egress)
        self.rl_req = RateLimiter(settings.limits.rpm)
        self.rl_auth = RateLimiter(settings.limits.login_rpm)
        self.limit_audited: dict[str, float] = {}

    def close(self) -> None:
        self.egress.close()
        self.db.close()


def cleanup(ctx: Ctx) -> dict:
    """Retention (FR-041): old request history and audit entries, dead credentials, sessions and flow records."""
    import time

    from .retrieval import hints
    from .security import audit
    now = time.time()
    out = {"requests": hints.purge(ctx.db, ctx.settings.retention_requests_days),
           "audit": audit.purge(ctx.db, ctx.settings.retention_audit_days), "credentials": ctx.creds.purge()}
    with ctx.db.write() as w:
        w.execute("DELETE FROM web_sessions WHERE expires_at < ?", (now,))
        w.execute("DELETE FROM auth_transactions WHERE expires_at < ?", (now,))
        w.execute("DELETE FROM authorization_codes WHERE expires_at < ?", (now - 3600,))
        w.execute("DELETE FROM device_authorizations WHERE expires_at < ?", (now - 3600,))
        w.execute("DELETE FROM jobs WHERE finished_at < ?", (now - 30 * 86400,))
    return out


async def _housekeeping(ctx: Ctx) -> None:
    import logging

    import anyio
    while True:
        try:
            await anyio.to_thread.run_sync(cleanup, ctx)
        except Exception:
            logging.getLogger("atlas").exception("housekeeping failed")
        await anyio.sleep(3600)


async def healthz(request):
    return JSONResponse({"status": "ok"})


async def shell(request):
    return FileResponse(STATIC / "index.html", headers={"Cache-Control": "no-store"})


def create_app(settings: Settings, **ctx_args) -> Starlette:
    from .web.api import session as session_api
    ctx = Ctx(settings, **ctx_args)
    routes: list = [Route("/healthz", healthz), Route("/", shell)]
    routes += session_api.routes()
    lifespans = []
    for name in ("libraries", "projects", "credentials", "indexing", "index_v1", "retrieval", "admin", "oauth", "hook"):
        try:
            mod = __import__(f"atlas.web.api.{name}", fromlist=["routes"])
        except ModuleNotFoundError as e:
            if e.name != f"atlas.web.api.{name}":
                raise
            continue
        routes += mod.routes(ctx)
        if hasattr(mod, "lifespan"):
            lifespans.append(mod.lifespan)
    routes.append(Mount("/static", StaticFiles(directory=STATIC), name="static"))

    @contextlib.asynccontextmanager
    async def lifespan(app):
        import anyio
        async with contextlib.AsyncExitStack() as stack:
            for ls in lifespans:
                await stack.enter_async_context(ls(ctx))
            tg = await stack.enter_async_context(anyio.create_task_group())
            tg.start_soon(_housekeeping, ctx)
            yield
            tg.cancel_scope.cancel()
        ctx.close()

    app = Starlette(routes=routes, lifespan=lifespan)
    app.state.ctx = ctx
    app.add_middleware(SecurityHeaders, https=True)
    return app
