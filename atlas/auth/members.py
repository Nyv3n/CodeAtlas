"""Members and admission (FR-001..FR-005, FR-059, decision D-012).

A person gets in when Google says their email is verified and that email is on the allow-list (or named as an
administrator in the configuration). From the first sign-in on, the member is bound to Google's `sub`.
"""
from __future__ import annotations

import time

from ..access.policy import Member, load_member
from ..security import audit
from ..security.audit import Actor
from .google import Identity, SignInError

GOOGLE_MAIL_DOMAINS = ("gmail.com", "googlemail.com")


def norm_email(email: str) -> str:
    return email.strip().lower()


def valid_email(email: str) -> bool:
    e = norm_email(email)
    local, _, domain = e.partition("@")
    return bool(local and "." in domain and e.count("@") == 1 and not any(c.isspace() for c in e) and len(e) <= 254)


def is_admitted_email(db, settings, email_norm: str) -> bool:
    return email_norm in settings.admin_emails or \
        db.one("SELECT 1 FROM allowlist WHERE email_norm=?", (email_norm,)) is not None


def admit(db, settings, ident: Identity, remote_addr: str = "") -> Member:
    """The member for a validated Google identity, created at first sign-in. Raises SignInError (with an audit
    entry) for everyone who is not admitted."""
    email = norm_email(ident.email)
    reason, mid = None, None
    if not ident.email_verified:
        reason = "email not verified by Google"
    elif settings.strict_google_emails and not (ident.hosted_domain or email.rsplit("@", 1)[-1] in GOOGLE_MAIL_DOMAINS):
        reason = "email is not a Gmail or Google Workspace address"
    else:
        with db.write() as w:
            row = w.execute("SELECT id, status FROM members WHERE google_sub=?", (ident.sub,)).fetchone()
            other = w.execute("SELECT google_sub FROM members WHERE email_norm=?", (email,)).fetchone()
            if row is not None and row["status"] != "active":
                reason = "member was removed"
            elif not is_admitted_email(db_reader(w), settings, email):
                reason = "not on the allow-list"
            elif other is not None and other["google_sub"] != ident.sub:
                reason = "email is bound to another Google account"
            else:
                now = time.time()
                role_admin = email in settings.admin_emails
                if row is None:
                    mid = w.execute(
                        """INSERT INTO members(google_sub, email, email_norm, name, role, created_at, last_login_at)
                           VALUES(?,?,?,?,?,?,?)""", (ident.sub, ident.email.strip(), email, ident.name,
                                                      "admin" if role_admin else "member", now, now)).lastrowid
                else:
                    mid = row["id"]
                    w.execute("UPDATE members SET email=?, email_norm=?, name=?, last_login_at=? WHERE id=?",
                              (ident.email.strip(), email, ident.name, now, mid))
                    if role_admin:
                        w.execute("UPDATE members SET role='admin' WHERE id=?", (mid,))
                audit.record(db, "signin.ok", Actor(mid, email, remote_addr), "member", mid)
    if reason is not None:
        audit.record(db, "signin.refused", Actor(None, email, remote_addr), "member", email, outcome="denied",
                     reason=reason)
        raise SignInError(reason)
    return load_member(db, mid)


class db_reader:
    """Lets `is_admitted_email` read through the open write transaction (it sees uncommitted allow-list rows)."""

    def __init__(self, conn):
        self._c = conn

    def one(self, sql, args=()):
        return self._c.execute(sql, args).fetchone()


# ---------------------------------------------------------------------- allow-list
def allowlist(db, settings) -> list[dict]:
    rows = [{"email": r["email_norm"], "note": r["note"], "added_at": r["added_at"],
             "configured": r["email_norm"] in settings.admin_emails}
            for r in db.all("SELECT * FROM allowlist ORDER BY email_norm")]
    listed = {r["email"] for r in rows}
    rows += [{"email": e, "note": "administrator from configuration", "added_at": None, "configured": True}
             for e in settings.admin_emails if e not in listed]
    members = {r["email_norm"]: r for r in db.all("SELECT email_norm, status, last_login_at FROM members")}
    for r in rows:
        m = members.get(r["email"])
        r["signed_in"] = bool(m and m["status"] == "active")
    return sorted(rows, key=lambda r: r["email"])


def allow(db, actor: Actor, email: str, note: str = "") -> str:
    if not valid_email(email):
        raise ValueError("not an email address")
    e = norm_email(email)
    with db.write() as w:
        w.execute("INSERT OR REPLACE INTO allowlist(email_norm, added_by, added_at, note) VALUES(?,?,?,?)",
                  (e, actor.member_id, time.time(), note[:200]))
        # a removed member who is allowed again may sign in again and keeps what they owned
        w.execute("UPDATE members SET status='active' WHERE email_norm=? AND status='removed'", (e,))
        audit.record(db, "allowlist.add", actor, "member", e)
    return e


def disallow(db, settings, actor: Actor, email: str) -> bool:
    """Take an email off the allow-list. A member with that email is removed at once (FR-005)."""
    e = norm_email(email)
    if e in settings.admin_emails:
        raise ValueError("this administrator is set in the configuration and can only be removed there")
    with db.write() as w:
        n = w.execute("DELETE FROM allowlist WHERE email_norm=?", (e,)).rowcount
        m = w.execute("SELECT id FROM members WHERE email_norm=? AND status='active'", (e,)).fetchone()
        if m is not None:
            _guard_last_admin(w, m["id"])
            _remove(db, w, m["id"])
        audit.record(db, "allowlist.remove", actor, "member", e, removed_member=bool(m))
    return bool(n or m)


# ---------------------------------------------------------------------- roles and removal
def _guard_last_admin(w, member_id: int) -> None:
    row = w.execute("SELECT role FROM members WHERE id=? AND status='active'", (member_id,)).fetchone()
    if row is not None and row["role"] == "admin" and w.execute(
            "SELECT COUNT(*) FROM members WHERE role='admin' AND status='active' AND id<>?", (member_id,)).fetchone()[0] == 0:
        raise ValueError("the last administrator cannot be removed or demoted")


def set_role(db, settings, actor: Actor, member_id: int, role: str) -> None:
    if role not in ("member", "admin"):
        raise ValueError("role must be 'member' or 'admin'")
    with db.write() as w:
        m = w.execute("SELECT email_norm, role FROM members WHERE id=? AND status='active'", (member_id,)).fetchone()
        if m is None:
            raise LookupError("no such member")
        if role == "member":
            if m["email_norm"] in settings.admin_emails:
                raise ValueError("this administrator is set in the configuration and can only be changed there")
            _guard_last_admin(w, member_id)
        w.execute("UPDATE members SET role=? WHERE id=?", (role, member_id))
        audit.record(db, "member.role", actor, "member", member_id, role=role, was=m["role"])


def _remove(db, w, member_id: int) -> None:
    """FR-059: sessions, credentials and working copies go; libraries, projects and hints stay for an administrator
    to reassign or delete."""
    w.execute("UPDATE members SET status='removed', role='member' WHERE id=?", (member_id,))
    w.execute("DELETE FROM web_sessions WHERE member_id=?", (member_id,))
    w.execute("DELETE FROM credentials WHERE member_id=?", (member_id,))
    w.execute("DELETE FROM consents WHERE member_id=?", (member_id,))
    w.execute("DELETE FROM authorization_codes WHERE member_id=?", (member_id,))
    w.execute("DELETE FROM project_members WHERE member_id=?", (member_id,))
    w.execute("DELETE FROM grants WHERE member_id=?", (member_id,))
    for r in w.execute("SELECT id FROM libraries WHERE owner_id=? AND kind='workspace'", (member_id,)).fetchall():
        w.execute(f"DROP TABLE IF EXISTS fts_{int(r['id'])}")
        w.execute("DELETE FROM libraries WHERE id=?", (r["id"],))


def remove(db, settings, actor: Actor, member_id: int) -> None:
    with db.write() as w:
        m = w.execute("SELECT email_norm FROM members WHERE id=? AND status='active'", (member_id,)).fetchone()
        if m is None:
            raise LookupError("no such member")
        if m["email_norm"] in settings.admin_emails:
            raise ValueError("this administrator is set in the configuration and can only be removed there")
        _guard_last_admin(w, member_id)
        w.execute("DELETE FROM allowlist WHERE email_norm=?", (m["email_norm"],))
        _remove(db, w, member_id)
        audit.record(db, "member.remove", actor, "member", member_id, email=m["email_norm"])


def list_members(db, include_removed: bool = False) -> list[dict]:
    rows = db.all("SELECT id, email, name, role, status, created_at, last_login_at FROM members"
                  + ("" if include_removed else " WHERE status='active'") + " ORDER BY email_norm")
    return [dict(r) for r in rows]


def find(db, q: str, limit: int = 20) -> list[dict]:
    """Active members by name or email fragment, for granting and sharing."""
    like = "%" + q.strip().lower().replace("%", "").replace("_", "") + "%"
    return [dict(r) for r in db.all(
        """SELECT id, email, name FROM members WHERE status='active' AND (email_norm LIKE ? OR lower(name) LIKE ?)
           ORDER BY email_norm LIMIT ?""", (like, like, limit))]


def by_email(db, email: str) -> Member | None:
    r = db.one("SELECT id FROM members WHERE email_norm=? AND status='active'", (norm_email(email),))
    return load_member(db, r["id"]) if r else None
