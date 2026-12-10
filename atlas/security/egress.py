"""The only way out (constitution III, FR-043): every outbound HTTP request of the service goes through `Egress`,
which refuses any host that is not Google's OpenID endpoints or a source host an administrator permitted.

Redirects are never followed automatically: a caller that wants to follow one calls again, so every hop is checked.
Hosts that resolve to private, loopback or link-local addresses are refused unless the administrator marked the
source host as internal.
"""
from __future__ import annotations

import ipaddress
import socket
from dataclasses import dataclass
from urllib.parse import urlsplit

import httpx2

GOOGLE_HOSTS = frozenset({"accounts.google.com", "oauth2.googleapis.com", "www.googleapis.com",
                          "openidconnect.googleapis.com"})


# hosts a permitted source host hands archive requests to
COMPANION_OF = {"api.github.com": "github.com", "codeload.github.com": "github.com"}


class EgressError(Exception):
    """The request was refused or failed. The message never contains credentials."""


@dataclass
class Reply:
    status: int
    headers: dict
    content: bytes

    def json(self):
        import json
        return json.loads(self.content.decode("utf-8"))


def _resolve(host: str) -> list[str]:
    return sorted({ai[4][0] for ai in socket.getaddrinfo(host, None, type=socket.SOCK_STREAM)})


def is_public_address(addr: str) -> bool:
    ip = ipaddress.ip_address(addr.split("%")[0])
    return ip.is_global and not ip.is_multicast


class Egress:
    def __init__(self, db, identity_hosts=GOOGLE_HOSTS, transport=None, resolver=_resolve, timeout: float = 20.0):
        self.db = db
        self.identity_hosts = frozenset(h.lower() for h in identity_hosts)
        self._resolver = resolver
        self._client = httpx2.Client(transport=transport, follow_redirects=False, timeout=timeout, trust_env=False)

    def source_host(self, host: str):
        """The administrator's entry that permits `host`: its own, or the one of the site it serves archives for."""
        host = host.lower()
        return self.db.one("SELECT host, platform, internal FROM source_hosts WHERE host=?",
                           (COMPANION_OF.get(host, host),))

    def check(self, url: str) -> None:
        """Raise EgressError unless `url` may be requested."""
        u = urlsplit(url)
        host = (u.hostname or "").lower()
        if u.scheme != "https" or not host or u.username or u.password:
            raise EgressError("only https URLs without credentials are requested")
        if host in self.identity_hosts:
            return
        row = self.source_host(host)
        if row is None:
            raise EgressError(f"host not permitted: {host}")
        if row["internal"]:
            return
        try:
            addrs = self._resolver(host)
        except OSError:
            raise EgressError(f"cannot resolve {host}") from None
        if not addrs or not all(is_public_address(a) for a in addrs):
            raise EgressError(f"{host} resolves to a non-public address; an administrator must mark it as internal")

    def request(self, method: str, url: str, *, headers: dict | None = None, data: dict | None = None,
                max_bytes: int = 4 << 20) -> Reply:
        """One request, no redirect following, response body capped at `max_bytes`."""
        self.check(url)
        try:
            with self._client.stream(method, url, headers=headers or {}, data=data) as r:
                body = bytearray()
                for chunk in r.iter_bytes():
                    body += chunk
                    if len(body) > max_bytes:
                        raise EgressError("response is larger than the configured limit")
                return Reply(r.status_code, {k.lower(): v for k, v in r.headers.items()}, bytes(body))
        except httpx2.HTTPError as e:
            raise EgressError(f"request to {urlsplit(url).hostname} failed: {type(e).__name__}") from None

    def close(self) -> None:
        self._client.close()
