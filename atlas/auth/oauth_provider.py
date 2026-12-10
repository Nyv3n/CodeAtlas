"""The service as OAuth authorization server for MCP clients (research R4, R5).

The MCP SDK's handlers do the protocol work (PKCE verification, exact redirect matching, client authentication); this
provider stores what they need and decides who gets a token. Logging in is delegated to Google, but the service
issues its own opaque tokens: a Google token never reaches an MCP client and none is accepted from one.

A token is bound to the member who consented and to one project. Consent is asked per client and project, on a page
of the web interface, after the member has signed in.
"""
from __future__ import annotations

import json
import time
import uuid
from urllib.parse import urlsplit

from mcp.server.auth.provider import (AccessToken, AuthorizationCode, AuthorizationParams, AuthorizeError,
                                      RefreshToken, RegistrationError, TokenError, construct_redirect_uri)
from mcp.shared.auth import OAuthClientInformationFull, OAuthToken

from ..access import policy
from ..security import audit, tokens
from ..security.audit import Actor
from . import txn
from .credentials import LIFETIME

SCOPE = "atlas"
CODE_TTL = 120
MAX_CLIENTS = 2000
LOOPBACK = {"localhost", "127.0.0.1", "::1"}


class Code(AuthorizationCode):
    member_id: int
    project_id: int


class Refresh(RefreshToken):
    member_id: int
    project_id: int
    family_id: str
    credential_id: int


def redirect_uri_allowed(uri: str) -> bool:
    """https anywhere, plain http only to this machine. No other scheme: the consent page navigates to this URI."""
    u = urlsplit(uri)
    if u.fragment or not u.hostname:
        return False
    return u.scheme == "https" or (u.scheme == "http" and u.hostname in LOOPBACK)


class Provider:
    def __init__(self, ctx):
        self.ctx = ctx
        self.db = ctx.db

    # ------------------------------------------------------------------ clients
    async def get_client(self, client_id: str) -> OAuthClientInformationFull | None:
        r = self.db.one("SELECT metadata_json FROM oauth_clients WHERE client_id=?", (client_id,))
        if r is None:
            return None
        try:
            return OAuthClientInformationFull.model_validate_json(self.ctx.vault.decrypt(r["metadata_json"]))
        except ValueError:
            return None

    async def register_client(self, client_info: OAuthClientInformationFull) -> None:
        uris = [str(u) for u in (client_info.redirect_uris or [])]
        if not uris or len(uris) > 10 or not all(redirect_uri_allowed(u) for u in uris):
            raise RegistrationError("invalid_redirect_uri",
                                    "redirect URIs must be https, or http on localhost, without a fragment")
        if client_info.client_name and len(client_info.client_name) > 100:
            raise RegistrationError("invalid_client_metadata", "client_name is too long")
        now = time.time()
        with self.db.write() as w:
            if w.execute("SELECT COUNT(*) FROM oauth_clients").fetchone()[0] >= MAX_CLIENTS:
                # make room: clients never used and older than a day first, then the longest unused
                w.execute("DELETE FROM oauth_clients WHERE last_used_at IS NULL AND created_at < ?", (now - 86400,))
                w.execute("""DELETE FROM oauth_clients WHERE client_id IN (SELECT client_id FROM oauth_clients
                             ORDER BY COALESCE(last_used_at, created_at) LIMIT 100)""")
            w.execute("INSERT INTO oauth_clients(client_id, metadata_json, created_at) VALUES(?,?,?)",
                      (client_info.client_id, self.ctx.vault.encrypt(client_info.model_dump_json()), now))

    # ------------------------------------------------------------------ authorization
    def slug_of_resource(self, resource: str | None) -> str | None:
        """The project slug a resource indicator names, '' if none was sent. Raises for anything else."""
        if not resource:
            return ""
        base = self.ctx.settings.public_url + "/p/"
        r = resource.rstrip("/")
        if r.startswith(base) and r.endswith("/mcp") and "/" not in r[len(base):-4] and r[len(base):-4]:
            return r[len(base):-4]
        raise AuthorizeError("invalid_target", "unknown resource")

    async def authorize(self, client: OAuthClientInformationFull, params: AuthorizationParams) -> str:
        slug = self.slug_of_resource(params.resource)
        handle = txn.put(self.db, "mcp", {
            "client_id": client.client_id, "client_name": (client.client_name or "")[:100],
            "redirect_uri": str(params.redirect_uri), "explicit": params.redirect_uri_provided_explicitly,
            "state": params.state, "code_challenge": params.code_challenge, "scopes": params.scopes or [SCOPE],
            "resource": params.resource, "slug": slug})
        return self.ctx.settings.url("/#/consent?txn=" + handle)

    def consent_info(self, member: policy.Member, handle: str) -> dict | None:
        """What the consent page shows, or None if the request is unknown, expired or not answerable by this member."""
        data = txn.peek(self.db, handle, "mcp")
        if data is None:
            return None
        out = {"client_name": data["client_name"] or "An MCP client", "redirect_host": urlsplit(data["redirect_uri"]).netloc}
        if data["slug"]:
            p = self.db.one("SELECT id, name FROM projects WHERE slug=?", (data["slug"],))
            if p is None or not policy.can_see_project(self.db, member, p["id"]):
                return None
            out["project"] = {"id": p["id"], "name": p["name"]}
        else:
            from ..access import catalog
            out["projects"] = [{"id": p["id"], "name": p["name"]} for p in catalog.list_projects(self.db, member)]
        return out

    def decide(self, member: policy.Member, handle: str, approve: bool, project_id: int | None, addr: str) -> str | None:
        """Finish an authorization request; returns the URL to send the browser to (the client's redirect URI)."""
        info = self.consent_info(member, handle)
        data = txn.take(self.db, handle, "mcp") if info is not None else None
        if data is None:
            return None
        actor = Actor(member.id, member.email, addr)
        iss = self.ctx.settings.public_url
        if "project" in info:
            project_id = info["project"]["id"]
        elif approve and project_id not in [p["id"] for p in info.get("projects", [])]:
            return None
        if not approve:
            audit.record(self.db, "oauth.consent", actor, "client", data["client_id"], outcome="denied", project=project_id)
            return construct_redirect_uri(data["redirect_uri"], error="access_denied", state=data["state"], iss=iss)
        code = tokens.new_secret("code")
        with self.db.write() as w:
            w.execute("DELETE FROM authorization_codes WHERE expires_at < ?", (time.time() - 3600,))
            w.execute("INSERT INTO authorization_codes(code_hash, client_id, member_id, project_id, data_json, expires_at) "
                      "VALUES(?,?,?,?,?,?)", (tokens.hash_secret(code), data["client_id"], member.id, project_id,
                                              json.dumps(data), time.time() + CODE_TTL))
            w.execute("INSERT OR REPLACE INTO consents(member_id, client_id, project_id, granted_at) VALUES(?,?,?,?)",
                      (member.id, data["client_id"], project_id, time.time()))
            w.execute("UPDATE oauth_clients SET last_used_at=? WHERE client_id=?", (time.time(), data["client_id"]))
            audit.record(self.db, "oauth.consent", actor, "client", data["client_id"], project=project_id,
                         client_name=data["client_name"])
        return construct_redirect_uri(data["redirect_uri"], code=code, state=data["state"], iss=iss)

    # ------------------------------------------------------------------ codes and tokens
    async def load_authorization_code(self, client: OAuthClientInformationFull, authorization_code: str) -> Code | None:
        if not authorization_code or len(authorization_code) > 200:
            return None
        r = self.db.one("SELECT * FROM authorization_codes WHERE code_hash=?", (tokens.hash_secret(authorization_code),))
        if r is None or r["client_id"] != client.client_id or r["used_at"] is not None:
            return None
        d = json.loads(r["data_json"])
        return Code(code=authorization_code, scopes=d["scopes"], expires_at=r["expires_at"], client_id=r["client_id"],
                    code_challenge=d["code_challenge"], redirect_uri=d["redirect_uri"],
                    redirect_uri_provided_explicitly=d["explicit"], resource=d["resource"],
                    subject=str(r["member_id"]), member_id=r["member_id"], project_id=r["project_id"])

    def _pair(self, client_id: str, member_id: int, project_id: int, family_id: str, refresh_ttl: float,
              scopes: list[str]) -> OAuthToken:
        member = policy.load_member(self.db, member_id)
        if member is None or not policy.can_see_project(self.db, member, project_id):
            raise TokenError("invalid_grant", "authorization is no longer valid")
        _, access, _ = self.ctx.creds.issue("access", member_id, project_id=project_id, client_id=client_id, family_id=family_id)
        _, refresh, _ = self.ctx.creds.issue("refresh", member_id, project_id=project_id, client_id=client_id,
                                             family_id=family_id, ttl=max(60.0, refresh_ttl))
        return OAuthToken(access_token=access, token_type="Bearer", expires_in=LIFETIME["access"],
                          refresh_token=refresh, scope=" ".join(scopes or [SCOPE]))

    async def exchange_authorization_code(self, client: OAuthClientInformationFull, authorization_code: Code) -> OAuthToken:
        with self.db.write() as w:
            used = w.execute("UPDATE authorization_codes SET used_at=? WHERE code_hash=? AND used_at IS NULL AND expires_at>?",
                             (time.time(), tokens.hash_secret(authorization_code.code), time.time())).rowcount
        if not used:
            raise TokenError("invalid_grant", "authorization code is invalid or was already used")
        return self._pair(client.client_id, authorization_code.member_id, authorization_code.project_id,
                          uuid.uuid4().hex, LIFETIME["refresh"], authorization_code.scopes)

    async def load_refresh_token(self, client: OAuthClientInformationFull, refresh_token: str) -> Refresh | None:
        if not refresh_token or len(refresh_token) > 200:
            return None
        r = self.db.one("SELECT * FROM credentials WHERE token_hash=? AND kind='refresh'", (tokens.hash_secret(refresh_token),))
        if r is None or r["client_id"] != client.client_id:
            return None
        if r["revoked_at"] is not None:
            # a refresh token presented twice: someone else may hold a copy, end the whole sign-in
            self.ctx.creds.revoke_family(r["family_id"])
            audit.record(self.db, "oauth.refresh_reuse", Actor(r["member_id"], f"member:{r['member_id']}"),
                         "client", client.client_id, outcome="denied")
            return None
        if self.ctx.creds.verify(refresh_token, ("refresh",)) is None:
            return None
        return Refresh(token=refresh_token, client_id=r["client_id"], scopes=[SCOPE], expires_at=int(r["expires_at"]),
                       subject=str(r["member_id"]), member_id=r["member_id"], project_id=r["project_id"],
                       family_id=r["family_id"], credential_id=r["id"])

    async def exchange_refresh_token(self, client: OAuthClientInformationFull, refresh_token: Refresh,
                                     scopes: list[str]) -> OAuthToken:
        with self.db.write() as w:
            n = w.execute("UPDATE credentials SET revoked_at=? WHERE id=? AND revoked_at IS NULL",
                          (time.time(), refresh_token.credential_id)).rowcount
        self.ctx.creds.forget()
        if not n:
            raise TokenError("invalid_grant", "refresh token was already used")
        # renewal never extends the sign-in beyond its original 30 days
        return self._pair(client.client_id, refresh_token.member_id, refresh_token.project_id, refresh_token.family_id,
                          refresh_token.expires_at - time.time(), scopes or [SCOPE])

    async def load_access_token(self, token: str) -> AccessToken | None:
        c = self.ctx.creds.verify(token, ("access",))
        if c is None:
            return None
        return AccessToken(token=token, client_id=c.client_id or "", scopes=[SCOPE], expires_at=int(c.expires_at),
                           subject=str(c.member.id))

    async def revoke_token(self, token: AccessToken | RefreshToken) -> None:
        self.ctx.creds.revoke_hash(tokens.hash_secret(token.token))

    async def exchange_identity_assertion(self, client, params) -> OAuthToken:
        raise TokenError("unsupported_grant_type", "not supported")
