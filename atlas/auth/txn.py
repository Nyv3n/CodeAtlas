"""Short-lived, single-use server-side records for flows that leave the service and come back (sign-in at Google,
agent authorization awaiting consent). The browser only ever holds the random handle; the data stays here."""
from __future__ import annotations

import json
import time

from ..security import tokens

TTL = 600


def put(db, purpose: str, data: dict, member_id: int | None = None, ttl: int = TTL) -> str:
    handle = tokens.new_secret("txn")
    now = time.time()
    with db.write() as w:
        w.execute("DELETE FROM auth_transactions WHERE expires_at < ?", (now,))
        w.execute("INSERT INTO auth_transactions(id_hash, purpose, data_json, member_id, created_at, expires_at) "
                  "VALUES(?,?,?,?,?,?)", (tokens.hash_secret(handle), purpose, json.dumps(data), member_id, now, now + ttl))
    return handle


def peek(db, handle: str | None, purpose: str) -> dict | None:
    if not handle or len(handle) > 200:
        return None
    r = db.one("SELECT data_json, expires_at FROM auth_transactions WHERE id_hash=? AND purpose=?",
               (tokens.hash_secret(handle), purpose))
    return json.loads(r["data_json"]) if r is not None and r["expires_at"] > time.time() else None


def take(db, handle: str | None, purpose: str) -> dict | None:
    """Read and delete: a handle works once."""
    if not handle or len(handle) > 200:
        return None
    h = tokens.hash_secret(handle)
    with db.write() as w:
        r = w.execute("SELECT data_json, expires_at FROM auth_transactions WHERE id_hash=? AND purpose=?",
                      (h, purpose)).fetchone()
        if r is None:
            return None
        w.execute("DELETE FROM auth_transactions WHERE id_hash=?", (h,))
    return json.loads(r["data_json"]) if r["expires_at"] > time.time() else None
