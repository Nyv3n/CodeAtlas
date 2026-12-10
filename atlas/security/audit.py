"""Audit log (FR-040): security-relevant events, append-only from the application's point of view."""
from __future__ import annotations

import json
import time
from dataclasses import dataclass


@dataclass(frozen=True)
class Actor:
    """Who did something: a member, or an anonymous caller identified only by address."""
    member_id: int | None = None
    label: str = "anonymous"
    remote_addr: str = ""


ANONYMOUS = Actor()


def record(db, action: str, actor: Actor = ANONYMOUS, target_type: str = "", target: str | int = "",
           outcome: str = "ok", **detail) -> None:
    """Write one event. Joins the caller's write transaction if there is one, so a change and its audit entry
    commit together. Never include secrets in `detail`."""
    with db.write() as w:
        w.execute("""INSERT INTO audit_events(ts, actor_member_id, actor_label, action, target_type, target, outcome,
                     remote_addr, detail_json) VALUES(?,?,?,?,?,?,?,?,?)""",
                  (time.time(), actor.member_id, actor.label, action, target_type, str(target), outcome,
                   actor.remote_addr, json.dumps(detail, default=str, sort_keys=True)))


def purge(db, older_than_days: int) -> int:
    """Retention only: the single place rows leave the log."""
    with db.write() as w:
        return w.execute("DELETE FROM audit_events WHERE ts < ?", (time.time() - older_than_days * 86400,)).rowcount
