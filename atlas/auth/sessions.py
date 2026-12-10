"""Web sessions (FR-006): an opaque cookie value whose hash is stored; 8 hours idle, 7 days at most."""
from __future__ import annotations

import time
from dataclasses import dataclass

from ..access.policy import Member, load_member
from ..security import tokens

COOKIE = "__Host-atlas_session"
IDLE = 8 * 3600
MAX_AGE = 7 * 86400
TOUCH_EVERY = 60   # seconds between writes of last_seen_at


@dataclass(frozen=True)
class Session:
    id_hash: str
    member: Member
    csrf_token: str


def create(db, member_id: int) -> str:
    secret = tokens.new_secret("session")
    now = time.time()
    with db.write() as w:
        w.execute("DELETE FROM web_sessions WHERE expires_at < ?", (now,))
        w.execute("""INSERT INTO web_sessions(id_hash, member_id, csrf_token, created_at, last_seen_at, expires_at)
                     VALUES(?,?,?,?,?,?)""",
                  (tokens.hash_secret(secret), member_id, tokens.new_secret("txn"), now, now, now + MAX_AGE))
    return secret


def get(db, secret: str | None, now: float | None = None) -> Session | None:
    """The session for a cookie value, or None if unknown, idle too long, too old, or the member is gone."""
    if not secret or not secret.startswith(tokens.PREFIX["session"]):
        return None
    now = time.time() if now is None else now
    h = tokens.hash_secret(secret)
    r = db.one("SELECT * FROM web_sessions WHERE id_hash=?", (h,))
    if r is None:
        return None
    if now >= r["expires_at"] or now - r["last_seen_at"] >= IDLE:
        destroy(db, secret)
        return None
    member = load_member(db, r["member_id"])
    if member is None or not member.active:
        return None
    if now - r["last_seen_at"] > TOUCH_EVERY:
        try:
            with db.write() as w:
                w.execute("UPDATE web_sessions SET last_seen_at=? WHERE id_hash=?", (now, h))
        except Exception:
            pass
    return Session(h, member, r["csrf_token"])


def destroy(db, secret: str) -> None:
    with db.write() as w:
        w.execute("DELETE FROM web_sessions WHERE id_hash=?", (tokens.hash_secret(secret),))
