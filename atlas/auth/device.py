"""Sign-in link for scripts (RFC 8628 device authorization, FR-054): a script without a browser asks for a code,
the member opens the link, signs in and approves, and the script receives an indexing token."""
from __future__ import annotations

import time

from ..access import policy
from ..security import audit, tokens
from ..security.audit import Actor
from .credentials import LIFETIME

EXPIRES = 600
INTERVAL = 5


def start(db, settings, library_name: str | None) -> dict:
    device_code = tokens.new_secret("device")
    now = time.time()
    with db.write() as w:
        w.execute("DELETE FROM device_authorizations WHERE expires_at < ?", (now - 3600,))
        if w.execute("SELECT COUNT(*) FROM device_authorizations WHERE status='pending' AND expires_at>?",
                     (now,)).fetchone()[0] > 500:
            raise ValueError("too many sign-in links are waiting: try again later")
        for _ in range(5):
            code = tokens.user_code()
            if not w.execute("SELECT 1 FROM device_authorizations WHERE user_code=?", (code,)).fetchone():
                break
        w.execute("""INSERT INTO device_authorizations(device_code_hash, user_code, library_name, created_at, expires_at)
                     VALUES(?,?,?,?,?)""", (tokens.hash_secret(device_code), code,
                                            (library_name or None) and library_name[:63], now, now + EXPIRES))
    return {"device_code": device_code, "user_code": code, "verification_uri": settings.url("/#/device"),
            "verification_uri_complete": settings.url(f"/#/device?code={code}"), "expires_in": EXPIRES,
            "interval": INTERVAL}


def _row(db, user_code: str):
    code = (user_code or "").strip().upper()
    r = db.one("SELECT * FROM device_authorizations WHERE user_code=?", (code,))
    return r if r is not None and r["expires_at"] > time.time() and r["status"] == "pending" else None


def _library_for(db, member: policy.Member, name: str | None) -> tuple[int | None, bool]:
    """(library id the token will be bound to, ok). A named library must be one the member may index into."""
    if not name:
        return None, True
    rows = [r for r in db.all("SELECT id, owner_id FROM libraries WHERE kind='library' AND name=?", (name,))
            if policy.can_maintain(db, member, r["id"])]
    own = [r for r in rows if r["owner_id"] == member.id]
    pick = own[0] if own else (rows[0] if len(rows) == 1 else None)
    return (pick["id"], True) if pick is not None else (None, False)


def describe(db, member: policy.Member, user_code: str) -> dict | None:
    r = _row(db, user_code)
    if r is None:
        return None
    _, ok = _library_for(db, member, r["library_name"])
    return {"user_code": r["user_code"], "library": r["library_name"], "library_ok": ok,
            "grants": (f"index into the library {r['library_name']}" if r["library_name"]
                       else "index into every library you may maintain"),
            "lifetime_days": LIFETIME["indexing"] // 86400}


def decide(db, member: policy.Member, user_code: str, approve: bool, addr: str = "") -> bool:
    r = _row(db, user_code)
    if r is None:
        return False
    lib, ok = _library_for(db, member, r["library_name"])
    if approve and not ok:
        raise ValueError(f"you have no library named {r['library_name']} that you may index into")
    with db.write() as w:
        n = w.execute("""UPDATE device_authorizations SET status=?, member_id=?, library_id=? WHERE user_code=?
                         AND status='pending'""",
                      ("approved" if approve else "denied", member.id, lib, r["user_code"])).rowcount
        audit.record(db, "device.approve" if approve else "device.deny", Actor(member.id, member.email, addr),
                     "library", lib or "", outcome="ok" if approve else "denied")
    return bool(n)


def poll(db, creds, device_code: str) -> tuple[int, dict]:
    """(HTTP status, body) for a script's poll."""
    if not device_code or len(device_code) > 200:
        return 400, {"error": "invalid_request"}
    h = tokens.hash_secret(device_code)
    now = time.time()
    with db.write() as w:
        r = w.execute("SELECT * FROM device_authorizations WHERE device_code_hash=?", (h,)).fetchone()
        if r is None or r["status"] == "consumed":
            return 400, {"error": "invalid_grant"}
        if r["expires_at"] <= now:
            return 400, {"error": "expired_token"}
        if r["status"] == "denied":
            return 400, {"error": "access_denied"}
        fast = r["last_polled_at"] is not None and now - r["last_polled_at"] < INTERVAL - 1
        w.execute("UPDATE device_authorizations SET last_polled_at=? WHERE device_code_hash=?", (now, h))
        if r["status"] == "pending":
            return 400, {"error": "slow_down" if fast else "authorization_pending"}
        w.execute("UPDATE device_authorizations SET status='consumed' WHERE device_code_hash=?", (h,))
        _, secret, exp = creds.issue("indexing", r["member_id"], library_id=r["library_id"], label="script sign-in",
                                     actor=Actor(r["member_id"], f"member:{r['member_id']}"))
    return 200, {"access_token": secret, "token_type": "Bearer", "expires_in": int(exp - now)}
