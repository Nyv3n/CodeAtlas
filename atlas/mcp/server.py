"""The MCP endpoint: `POST /p/<project-slug>/mcp` (streamable HTTP, stateless, JSON answers).

One server instance serves every project. A request is authenticated first (bearer credential bound to one member
and one project); who is calling travels in a context variable to the tools, and the connection instructions are
generated for that member and project. No tool takes a member, a project or a server-side path as an argument.
"""
from __future__ import annotations

import contextvars
import json
import re

from mcp.server.mcpserver import MCPServer
from mcp.server.transport_security import TransportSecuritySettings

from ..access import catalog
from ..retrieval.tools import NoScope, Toolbox
from ..web.http import ApiError, limited, remote_addr
from . import guide, instructions

SLUG = re.compile(r"^[a-z0-9][a-z0-9-]{0,63}$")
CALLER: contextvars.ContextVar[Toolbox | None] = contextvars.ContextVar("atlas_mcp_caller", default=None)
INSTRUCTIONS: contextvars.ContextVar[str | None] = contextvars.ContextVar("atlas_mcp_instructions", default=None)
GENERIC = "CodeAtlas: connect to a project's address (/p/<project>/mcp) to use it."


def _box() -> Toolbox:
    box = CALLER.get()
    if box is None:
        raise RuntimeError("no authenticated caller")
    return box


def _n(tool: str, out):
    return instructions.with_next(tool, out)


def build(ctx) -> MCPServer:
    mcp = MCPServer("codeatlas", instructions=GENERIC)

    # instructions are per connection: read them from the request's context when the client asks
    low = mcp._lowlevel_server
    low.__class__ = type("ProjectScopedServer", (type(low),), {
        "instructions": property(lambda self: INSTRUCTIONS.get() or GENERIC, lambda self, value: None)})

    @mcp.tool()
    def list_libraries() -> list[dict]:
        """List the libraries this project can search, with their indexed versions and entry counts."""
        return _box().list_libraries()

    @mcp.tool()
    def search(query: str = "", signature: str = "", kind: str = "", static_only: bool = False,
               package: str = "", limit: int = 10, libraries: list[str] | None = None, code: str = "",
               language: str = "", language_version: str = "") -> dict:
        """Hybrid search (keyword + semantic + type signature) over the project's libraries. Call it BEFORE writing a
        helper or guessing an API.

        query: behaviour in plain words, e.g. "send a colored message to a player".
        code: RECOMMENDED for finding a method. Sketch the method you expect to exist, as you would write it, e.g.
          "static ITextComponent parseColors(String text) { return new StringTextComponent(text.replace('&', '§')); }".
          Guessed names and pseudo-code bodies are fine; its parameter and return types are used as the signature.
        signature: optional type shape, e.g. "(String, int) -> Text", "-> boolean". The receiver of an instance
          method counts as an optional first parameter.
        kind: comma list of method, constructor, field, type. package: package prefix filter.
        libraries: narrow to some of the project's libraries, e.g. ["demolib@1.1.0"]; default: all of them.
        language / language_version: default to the project's. A library given without a version resolves to its
          release closest to (and not newer than) that language version.
        Answer: {"results": [...], "next": ...}. Each result has fqn, signature, import line, versions, usage count
        and `match`: strong (very likely it), related (read the source first) or weak (probably not). With a `note`
        ("nothing similar") treat the answer as NO. `summary` is an agent-written hint, not a fact. Results are
        candidates: read the source with get_symbol, then reuse, wrap, or write new code only if nothing fits.
        """
        return _n("search", _box().search(query, signature, kind, static_only, package, limit, libraries, code,
                                          language, language_version))

    @mcp.tool()
    def get_symbol(fqn: str, include_source: bool = True, libraries: list[str] | None = None,
                   language: str = "", language_version: str = "") -> dict:
        """Full detail for a method or field (all overloads): signature, source, real usage examples, notes, versions.
        fqn like 'de.pkg.Class#method', 'Class.method' or a class name (returns the class outline)."""
        return _n("get_symbol", _box().get_symbol(fqn, include_source, libraries, language, language_version))

    @mcp.tool()
    def get_type(fqn: str, libraries: list[str] | None = None, language: str = "", language_version: str = "") -> dict:
        """Class/interface/enum/annotation outline: constructors, static and instance methods, fields, nested types,
        known subtypes, declarations using the annotation, and an example declaration."""
        return _n("get_type", _box().get_type(fqn, libraries, language, language_version))

    @mcp.tool()
    def find_usages(fqn: str, limit: int = 8, libraries: list[str] | None = None, language: str = "",
                    language_version: str = "") -> list[dict] | dict:
        """Real call sites of a method (or of any member of a class) inside the indexed code of the project's libraries."""
        return _box().find_usages(fqn, limit, libraries, language, language_version)

    @mcp.tool()
    def check_code(code: str, libraries: list[str] | None = None, language: str = "", language_version: str = "") -> dict:
        """Check Java source against the project's libraries without indexing it: imports of classes that do not
        exist, calls to methods that do not exist (and in which versions they do), wrong argument counts, instance
        methods called statically; warns about deprecated APIs and libraries built for a newer language version.
        Only references into indexed libraries are judged. Other languages answer `checked: false`."""
        return _n("check_code", _box().check_code(code, libraries, language, language_version))

    @mcp.tool()
    def symbol_history(fqn: str, libraries: list[str] | None = None) -> list[dict] | dict:
        """Every indexed variant of a symbol with the versions it exists in (signature changes, deprecation)."""
        return _box().symbol_history(fqn, libraries)

    @mcp.tool()
    def diff_versions(library: str, from_version: str, to_version: str) -> dict:
        """Public API changes between two indexed versions of one of the project's libraries: added, removed,
        changed, newly deprecated. Use it when upgrading a dependency."""
        return _box().diff_versions(library, from_version, to_version)

    @mcp.tool()
    def add_note(fqn: str, text: str, versions: str = "*", library: str = "") -> dict:
        """Attach a note to a symbol (e.g. a gotcha you discovered). Stored apart from extracted facts under your
        user's name; shown in get_symbol/get_type to everyone who can read that library.
        versions: which versions it applies to, e.g. '>=6.9.3'. library: needed only if the name exists in several."""
        return _box().add_note(fqn, text, versions, library)

    @mcp.tool()
    def reindex(files: list[dict] | None = None, deleted: list[str] | None = None, library: str = "",
                version: str = "") -> dict:
        """Index source files you just wrote or changed, so search finds them and check_code knows them. Call it
        after every write of a source file (.java, .cs).

        files: [{"path": "src/main/java/app/Chat.java", "content": "<the whole file>"}]; path relative to the
          project root, forward slashes. Send the build file (build.gradle, pom.xml, *.csproj) once so the language
          version is known. deleted: paths that no longer exist.
        Without `library`, files go to your private working copy of this project (`workspace`), visible only to you.
        With `library` and `version`, they are added to that release (you need the maintain right).
        Answer: indexed / removed / skipped, `added_entries`, `problems` (calls that do not exist in the indexed
        code: fix them) and `missing_docs` (new public methods without a doc comment)."""
        return _n("reindex", _box().reindex(files, deleted, library, version))

    @mcp.tool()
    def list_undescribed(library: str, limit: int = 20, cursor: int = 0) -> dict:
        """Entries of a library that have no description yet (needs the maintain right). For each, read `source` and
        write one or two factual sentences, then send them with submit_descriptions. Descriptions are hints that
        make entries findable by behaviour; they never replace the source."""
        return _n("list_undescribed", _box().list_undescribed(library, limit, cursor))

    @mcp.tool()
    def submit_descriptions(library: str, items: list[dict]) -> dict:
        """Store descriptions you wrote for entries from list_undescribed.
        items: [{"key", "content_hash", "text"}], at most 100 per call, 600 characters each. Say what the entry
        does and when to use it, from its source only; no guesses."""
        return _box().submit_descriptions(library, items)

    @mcp.tool()
    def indexing_guide() -> str:
        """How to write a small local script that indexes a whole library or release from this machine through the
        indexing interface (for more than a handful of files). Contains no secrets."""
        return guide.indexing_guide(ctx.settings.public_url, ctx.settings.limits)

    @mcp.prompt(name="index-library", description="Write a local script that indexes a library into CodeAtlas")
    def index_library() -> str:
        return guide.indexing_guide(ctx.settings.public_url, ctx.settings.limits)

    mcp.streamable_http_app(stateless_http=True, json_response=True, streamable_http_path="/",
                            transport_security=TransportSecuritySettings(
                                enable_dns_rebinding_protection=True, allowed_hosts=[ctx.settings.netloc],
                                allowed_origins=[ctx.settings.public_url]))
    return mcp


def resource_url(settings, slug: str) -> str:
    return settings.url(f"/p/{slug}/mcp")


def metadata_url(settings, slug: str) -> str:
    return settings.url(f"/.well-known/oauth-protected-resource/p/{slug}/mcp")


class McpEndpoint:
    """ASGI app for `/p/{slug}/mcp`: authenticate, bind member and project, hand over to the MCP server."""

    def __init__(self, ctx, mcp: MCPServer):
        self.ctx, self.mcp = ctx, mcp

    async def _reject(self, send, slug: str, status: int = 401, retry_after: str | None = None):
        """One answer for a missing, wrong, expired, revoked or foreign token and for a project that does not exist."""
        headers = [(b"content-type", b"application/json"), (b"cache-control", b"no-store")]
        if status == 401:
            challenge = 'Bearer realm="codeatlas"'
            if SLUG.match(slug):
                challenge += f', resource_metadata="{metadata_url(self.ctx.settings, slug)}"'
            headers.append((b"www-authenticate", challenge.encode()))
            body = {"error": "invalid_token", "error_description": "authentication required"}
        else:
            headers.append((b"retry-after", (retry_after or "1").encode()))
            body = {"error": "rate_limited", "error_description": "too many requests"}
        await send({"type": "http.response.start", "status": status, "headers": headers})
        await send({"type": "http.response.body", "body": json.dumps(body).encode()})

    def _authenticate(self, slug: str, token: str | None):
        """(Toolbox, instructions text, credential id) or None."""
        ctx = self.ctx
        cred = ctx.creds.verify(token, ("access", "connection"))
        if cred is None or not SLUG.match(slug):
            return None
        p = ctx.db.one("SELECT * FROM projects WHERE slug=?", (slug,))
        if p is None or cred.project_id != p["id"]:
            return None
        box = Toolbox(ctx, cred.member, p["id"], "mcp")
        try:
            sc = box.scope()
        except NoScope:
            return None
        releases = {}
        for e in sc.entries:
            v = ctx.store.pick_version(e.library_id, e.language, sc.language_version) if not e.pinned_version else None
            releases[e.alias] = v["version"] if v is not None else None
        text = instructions.connection_text(catalog.project_view(ctx.db, cred.member, p), sc, releases)
        return box, text, cred.id

    async def __call__(self, scope, receive, send):
        import anyio
        ctx = self.ctx
        slug = scope["path_params"].get("slug", "")
        addr = remote_addr(scope, ctx.settings)
        token = None
        for k, v in scope["headers"]:
            if k == b"authorization":
                kind, _, value = v.decode("latin-1").partition(" ")
                token = value.strip() if kind.lower() == "bearer" else None
        auth = await anyio.to_thread.run_sync(self._authenticate, slug, token)
        try:
            if auth is None:
                limited(ctx, ctx.rl_auth, f"ip:{addr}", addr, "mcp")   # brute-force brake on failed attempts
                return await self._reject(send, slug)
            box, text, cred_id = auth
            limited(ctx, ctx.rl_req, f"cred:{cred_id}", addr, "mcp")
        except ApiError as e:
            return await self._reject(send, slug, 429, e.headers.get("Retry-After"))
        t1, t2 = CALLER.set(box), INSTRUCTIONS.set(text)
        try:
            await self.mcp.session_manager.handle_request(scope, receive, send)
        finally:
            CALLER.reset(t1)
            INSTRUCTIONS.reset(t2)
