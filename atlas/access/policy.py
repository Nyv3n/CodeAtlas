"""Who may do what with a library (data-model.md, "Libraries and access").

read      own it, or it is global, or a grant exists (level read or maintain); a working copy only by its owner
maintain  own it, or a grant with level maintain            (index, re-index, delete releases, descriptions)
manage    own it, or be an administrator                    (grants, deletion, source link)

Administrators get no implicit read access to private content (decision D-021). A removed member may do nothing.
Every function reads current state, so a change takes effect on the next call.
"""
from __future__ import annotations

from dataclasses import dataclass


@dataclass(frozen=True)
class Member:
    id: int
    email: str
    name: str
    role: str
    status: str

    @property
    def is_admin(self) -> bool:
        return self.role == "admin" and self.status == "active"

    @property
    def active(self) -> bool:
        return self.status == "active"


def load_member(db, member_id: int) -> Member | None:
    r = db.one("SELECT id, email, name, role, status FROM members WHERE id=?", (member_id,))
    return Member(r["id"], r["email"], r["name"], r["role"], r["status"]) if r else None


_READABLE = """SELECT l.id FROM libraries l WHERE
    (l.kind='library' AND (l.owner_id=:m OR l.visibility='global'
        OR EXISTS(SELECT 1 FROM grants g WHERE g.library_id=l.id AND g.member_id=:m)))
    OR (l.kind='workspace' AND l.owner_id=:m)"""


def readable_library_ids(db, member: Member) -> set[int]:
    if not member.active:
        return set()
    return {r[0] for r in db.all(_READABLE, {"m": member.id})}


def can_read(db, member: Member, library_id: int) -> bool:
    if not member.active:
        return False
    return db.one(_READABLE.replace("WHERE", "WHERE l.id=:l AND (", 1) + ")", {"m": member.id, "l": library_id}) is not None


def can_maintain(db, member: Member, library_id: int) -> bool:
    if not member.active:
        return False
    return db.one("""SELECT 1 FROM libraries l WHERE l.id=:l AND (l.owner_id=:m OR (l.kind='library' AND EXISTS(
                     SELECT 1 FROM grants g WHERE g.library_id=l.id AND g.member_id=:m AND g.level='maintain')))""",
                  {"m": member.id, "l": library_id}) is not None


def can_manage(db, member: Member, library_id: int) -> bool:
    if not member.active:
        return False
    r = db.one("SELECT owner_id, kind FROM libraries WHERE id=?", (library_id,))
    if r is None:
        return False
    return r["owner_id"] == member.id or (member.is_admin and r["kind"] == "library")


def can_see_project(db, member: Member, project_id: int) -> bool:
    if not member.active:
        return False
    return db.one("""SELECT 1 FROM projects p WHERE p.id=:p AND (p.owner_id=:m OR EXISTS(
                     SELECT 1 FROM project_members pm WHERE pm.project_id=p.id AND pm.member_id=:m))""",
                  {"m": member.id, "p": project_id}) is not None


def owns_project(db, member: Member, project_id: int) -> bool:
    return member.active and db.one("SELECT 1 FROM projects WHERE id=? AND owner_id=?",
                                    (project_id, member.id)) is not None
