"""Sign-in with Google (OpenID Connect, authorization code flow with PKCE, state and nonce).

Only what comes out of a validated ID token is trusted: signature (Google's published keys), issuer, audience,
expiry, nonce. `sub` identifies the person; the email counts only when Google says it is verified.
"""
from __future__ import annotations

import base64
import hashlib
import threading
import time
from dataclasses import dataclass
from urllib.parse import urlencode

import jwt

from ..security import tokens
from ..security.egress import Egress, EgressError


class SignInError(Exception):
    """Sign-in could not be completed. `reason` goes to the audit log, never to the browser."""

    def __init__(self, reason: str):
        super().__init__(reason)
        self.reason = reason


@dataclass(frozen=True)
class Identity:
    sub: str
    email: str
    email_verified: bool
    name: str
    hosted_domain: str | None


def pkce_challenge(verifier: str) -> str:
    return base64.urlsafe_b64encode(hashlib.sha256(verifier.encode("ascii")).digest()).rstrip(b"=").decode("ascii")


class Google:
    def __init__(self, settings, egress: Egress):
        self.settings = settings
        self.egress = egress
        self._lock = threading.Lock()
        self._doc: tuple[float, dict] | None = None
        self._keys: tuple[float, dict] | None = None

    @property
    def redirect_uri(self) -> str:
        return self.settings.url("/auth/callback")

    def _get(self, url: str) -> dict:
        r = self.egress.request("GET", url, max_bytes=1 << 20)
        if r.status != 200:
            raise EgressError(f"identity provider answered {r.status}")
        return r.json()

    def discovery(self) -> dict:
        with self._lock:
            if self._doc is None or time.time() - self._doc[0] > 3600:
                doc = self._get(self.settings.google_discovery_url)
                for k in ("issuer", "authorization_endpoint", "token_endpoint", "jwks_uri"):
                    if not isinstance(doc.get(k), str):
                        raise EgressError("identity provider metadata is incomplete")
                self._doc = (time.time(), doc)
            return self._doc[1]

    def _jwks(self, refresh: bool = False) -> dict:
        with self._lock:
            fresh = self._keys is not None and time.time() - self._keys[0] < 3600
            if fresh and not (refresh and time.time() - self._keys[0] > 60):
                return self._keys[1]
        keys = {k["kid"]: k for k in self._get(self.discovery()["jwks_uri"]).get("keys", []) if "kid" in k}
        with self._lock:
            self._keys = (time.time(), keys)
        return keys

    def authorization_url(self, state: str, nonce: str, code_verifier: str) -> str:
        q = {"client_id": self.settings.google_client_id, "response_type": "code", "scope": "openid email profile",
             "redirect_uri": self.redirect_uri, "state": state, "nonce": nonce,
             "code_challenge": pkce_challenge(code_verifier), "code_challenge_method": "S256",
             "prompt": "select_account"}
        return self.discovery()["authorization_endpoint"] + "?" + urlencode(q)

    def exchange(self, code: str, code_verifier: str, nonce: str) -> Identity:
        """Trade the authorization code for an ID token and validate it."""
        doc = self.discovery()
        try:
            r = self.egress.request("POST", doc["token_endpoint"], max_bytes=1 << 20, data={
                "grant_type": "authorization_code", "code": code, "redirect_uri": self.redirect_uri,
                "client_id": self.settings.google_client_id, "client_secret": self.settings.google_client_secret,
                "code_verifier": code_verifier})
        except EgressError as e:
            raise SignInError(f"token request failed: {e}") from None
        if r.status != 200:
            raise SignInError(f"token endpoint answered {r.status}")
        try:
            id_token = r.json()["id_token"]
        except (ValueError, KeyError, TypeError):
            raise SignInError("no id_token in the token response") from None
        return self.validate(id_token, nonce)

    def validate(self, id_token: str, nonce: str) -> Identity:
        doc = self.discovery()
        try:
            kid = jwt.get_unverified_header(id_token).get("kid")
            jwk = self._jwks().get(kid) or self._jwks(refresh=True).get(kid)
            if jwk is None:
                raise SignInError("id_token signed with an unknown key")
            issuers = {doc["issuer"], doc["issuer"].removeprefix("https://")}
            claims = jwt.decode(id_token, key=jwt.PyJWK(jwk).key, algorithms=["RS256"],
                                audience=self.settings.google_client_id, leeway=60,
                                options={"require": ["exp", "iat", "iss", "aud", "sub"]})
        except jwt.PyJWTError as e:
            raise SignInError(f"id_token rejected: {type(e).__name__}") from None
        except EgressError as e:
            raise SignInError(f"key fetch failed: {e}") from None
        if claims.get("iss") not in issuers:
            raise SignInError("id_token has the wrong issuer")
        if not isinstance(claims.get("nonce"), str) or not tokens.equal(claims["nonce"], nonce):
            raise SignInError("id_token nonce does not match")
        email = claims.get("email")
        if not isinstance(email, str) or email.count("@") != 1:
            raise SignInError("id_token carries no email")
        return Identity(sub=str(claims["sub"]), email=email, email_verified=claims.get("email_verified") is True,
                        name=str(claims.get("name") or ""), hosted_domain=claims.get("hd"))
