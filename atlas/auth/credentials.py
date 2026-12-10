"""Credentials the service issues (data-model.md): `access` and `refresh` from interactive agent sign-in,
`connection` for clients without a browser, `indexing` for scripts. Only hashes are stored; a secret is shown once.

Every credential belongs to one member; access, refresh and connection credentials also to exactly one project
(FR-014). Verification reads current state (with a cache of a few seconds), so revocation, expiry and member removal
take effect at once.
"""
from __future__ import annotations

import threading
import time
from dataclasses import dataclass

from ..access.policy import Member, load_member
from ..security import audit, tokens
from ..security.audit import Actor

DAY = 86400
LIFETIME = {"access": 3600, "refresh": 30 * DAY, "connection": 90 * DAY, "indexing": 30 * DAY}
MAX_LIFETIME = {"access": 3600, "refresh": 30 * DAY, "connection": 365 * DAY, "indexing": 90 * DAY}
CACHE_SECONDS = 5
TOUCH_EVERY = 60


@dataclass(frozen=True)
class Credential:
    id: int
    kind: str
    member: Member
    project_id: int | None
    library_id: int | None
    client_id: str | None
    family_id: str | None
    expires_at: float


class Credentials:
    def __init__(self, db):
        self.db = db
        self._cache: dict[str, tuple[float, Credential | None]] = {}
        self._touched: dict[int, float] = {}
        self._lock = threading.Lock()

    def issue(self, kind: str, member_id: int, *, project_id: int | None = None, library_id: int | None = None,
              client_id: str | None = None, family_id: str | None = None, label: str = "",
              ttl: float | None = None, actor: Actor | None = None) -> tuple[int, str, float]:
        """(id, secret, expires_at). The secret is not recoverable afterwards."""
        if kind not in LIFETIME:
            raise ValueError("unknown credential kind")
        ttl = LIFETIME[kind] if ttl is None else ttl
        if not 60 <= ttl <= MAX_LIFETIME[kind]:
            raise ValueError(f"lifetime must be between 1 minute and {MAX_LIFETIME[kind] // DAY or 1} "
                             f"{'days' if MAX_LIFETIME[kind] >= DAY else 'hour'}")
        if kind != "indexing" and project_id is None:
            raise ValueError("this credential needs a project")
        secret = tokens.new_secret(kind)
        now = time.time()
        with self.db.write() as w:
            cid = w.execute("""INSERT INTO credentials(token_hash, kind, member_id, project_id, library_id, client_id,
                               family_id, label, created_at, expires_at) VALUES(?,?,?,?,?,?,?,?,?,?)""",
                            (tokens.hash_secret(secret), kind, member_id, project_id, library_id, client_id, family_id,
                             label[:100], now, now + ttl)).lastrowid
            if kind in ("connection", "indexing"):
                audit.record(self.db, "credential.create", actor or Actor(member_id, f"member:{member_id}"),
                             "credential", cid, kind=kind, project=project_id, library=library_id)
        return cid, secret, now + ttl

    def verify(self, secret: str | None, kinds: tuple[str, ...]) -> Credential | None:
        """The credential behind a presented secret if it is of an accepted kind, unexpired, unrevoked and its member
        is active; else None. Callers must not tell the caller which of these failed."""
        if not secret or len(secret) > 200 or not any(secret.startswith(tokens.PREFIX[k]) for k in kinds):
            return None
        h = tokens.hash_secret(secret)
        now = time.time()
        with self._lock:
            hit = self._cache.get(h)
        if hit is not None and now - hit[0] < CACHE_SECONDS:
            cred = hit[1]
        else:
            cred = self._load(h)
            with self._lock:
                if len(self._cache) > 10_000:
                    self._cache.clear()
                self._cache[h] = (now, cred)
        if cred is None or cred.kind not in kinds or now >= cred.expires_at:
            return None
        self._touch(cred.id, now)
        return cred

    def _load(self, token_hash: str) -> Credential | None:
        r = self.db.one("SELECT * FROM credentials WHERE token_hash=?", (token_hash,))
        if r is None or r["revoked_at"] is not None:
            return None
        member = load_member(self.db, r["member_id"])
        if member is None or not member.active:
            return None
        return Credential(r["id"], r["kind"], member, r["project_id"], r["library_id"], r["client_id"],
                          r["family_id"], r["expires_at"])

    def _touch(self, cred_id: int, now: float) -> None:
        with self._lock:
            if now - self._touched.get(cred_id, 0) < TOUCH_EVERY:
                return
            self._touched[cred_id] = now
        try:
            with self.db.write() as w:
                w.execute("UPDATE credentials SET last_used_at=? WHERE id=?", (now, cred_id))
        except Exception:
            pass   # bookkeeping must never fail a request

    def forget(self) -> None:
        """Drop the verification cache (after revocation or member removal in this process)."""
        with self._lock:
            self._cache.clear()

    def revoke(self, cred_id: int, actor: Actor) -> bool:
        with self.db.write() as w:
            n = w.execute("UPDATE credentials SET revoked_at=? WHERE id=? AND revoked_at IS NULL",
                          (time.time(), cred_id)).rowcount
            if n:
                audit.record(self.db, "credential.revoke", actor, "credential", cred_id)
        self.forget()
        return bool(n)

    def revoke_family(self, family_id: str) -> None:
        with self.db.write() as w:
            w.execute("UPDATE credentials SET revoked_at=? WHERE family_id=? AND revoked_at IS NULL",
                      (time.time(), family_id))
        self.forget()

    def revoke_hash(self, token_hash: str) -> None:
        r = self.db.one("SELECT id, family_id FROM credentials WHERE token_hash=?", (token_hash,))
        if r is None:
            return
        if r["family_id"]:
            self.revoke_family(r["family_id"])
        else:
            with self.db.write() as w:
                w.execute("UPDATE credentials SET revoked_at=? WHERE id=? AND revoked_at IS NULL", (time.time(), r["id"]))
            self.forget()

    def listing(self, member_id: int, kind: str, project_id: int | None = None) -> list[dict]:
        """A member's own credentials of one kind. Never contains the secret or its hash."""
        rows = self.db.all(
            """SELECT c.id, c.kind, c.label, c.project_id, c.library_id, l.name AS library, c.created_at, c.expires_at,
                      c.last_used_at, c.revoked_at FROM credentials c LEFT JOIN libraries l ON l.id=c.library_id
               WHERE c.member_id=? AND c.kind=? AND (? IS NULL OR c.project_id=?) ORDER BY c.created_at DESC""",
            (member_id, kind, project_id, project_id))
        now = time.time()
        return [{**dict(r), "active": r["revoked_at"] is None and r["expires_at"] > now} for r in rows]

    def purge(self) -> int:
        """Delete credentials that expired or were revoked more than a week ago."""
        cut = time.time() - 7 * DAY
        with self.db.write() as w:
            return w.execute("DELETE FROM credentials WHERE expires_at < ? OR revoked_at < ?", (cut, cut)).rowcount
