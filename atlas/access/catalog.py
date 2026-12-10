"""Libraries and projects as members manage them (US3, US4): creation, naming rules, grants, project contents.

Every function takes the acting member and checks the right itself (access/policy.py); callers get `LookupError`
for anything the member may not see (answered as "not found", FR-011) and `PermissionError` for something they can
see but not change.
"""
from __future__ import annotations

import re
import secrets
import time

from ..index import extractors as X
from ..index import langver as LV
from ..security import audit
from ..security.audit import Actor
from . import policy
from .policy import Member
from .scope import WORKSPACE_ALIAS, WORKSPACE_VERSION

NAME = re.compile(r"^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$")
VERSION = re.compile(r"^[A-Za-z0-9][A-Za-z0-9._+-]{0,62}$")


def check_name(value, what: str = "name") -> str:
    if not isinstance(value, str) or not NAME.match(value):
        raise ValueError(f"{what} must be 1-63 characters: letters, digits, '.', '_' or '-', starting with a letter or digit")
    return value


def check_version(value) -> str:
    if not isinstance(value, str) or not VERSION.match(value):
        raise ValueError("version must be 1-63 characters: letters, digits, '.', '_', '+' or '-'")
    return value


def check_language(value) -> str:
    lang = LV.norm_language(value) if isinstance(value, str) else None
    if not lang:
        raise ValueError("language is required")
    X.get(lang)   # raises ValueError naming the supported languages
    return lang


def _actor(member: Member, addr: str = "") -> Actor:
    return Actor(member.id, member.email, addr)


# ---------------------------------------------------------------------- libraries
def access_level(db, member: Member, lib) -> str | None:
    """'owner', 'maintain', 'read', 'global' or None, for a libraries row."""
    if not member.active:
        return None
    if lib["owner_id"] == member.id:
        return "owner"
    if lib["kind"] != "library":
        return None
    g = db.one("SELECT level FROM grants WHERE library_id=? AND member_id=?", (lib["id"], member.id))
    if g is not None:
        return g["level"]
    return "global" if lib["visibility"] == "global" else None


def library_view(db, store, member: Member, lib) -> dict:
    level = access_level(db, member, lib)
    owner = db.one("SELECT id, email, name FROM members WHERE id=?", (lib["owner_id"],))
    counts = {r[0]: r[1] for r in db.all(
        "SELECT version_id, COUNT(*) FROM symbol_versions WHERE version_id IN (SELECT id FROM versions WHERE lib_id=?) "
        "GROUP BY version_id", (lib["id"],))}
    link = db.one("SELECT url, last_fetch_at, last_fetch_status FROM source_links WHERE library_id=?", (lib["id"],))
    can_manage = policy.can_manage(db, member, lib["id"])
    return {"id": lib["id"], "name": lib["name"], "language": lib["language"], "visibility": lib["visibility"],
            "owner": dict(owner), "access": level, "can_maintain": level in ("owner", "maintain"),
            "can_manage": can_manage, "created_at": lib["created_at"],
            "source_link": dict(link) if link is not None and level in ("owner", "maintain") else None,
            "releases": [{"version": v["version"], "status": v["status"], "entries": counts.get(v["id"], 0),
                          "language_version": v["language_version"],
                          "language_version_source": v["language_version_source"], "channel": v["channel"],
                          "source_ref": v["source_ref"], "indexed_at": v["indexed_at"]}
                         for v in store.versions(lib["id"], ready_only=False)]}


def readable_library(db, member: Member, library_id: int):
    """The libraries row if the member may read it, else LookupError."""
    lib = db.one("SELECT * FROM libraries WHERE id=? AND kind='library'", (library_id,))
    if lib is None or not policy.can_read(db, member, library_id):
        raise LookupError("library")
    return lib


def visible_library(db, member: Member, library_id: int):
    """Readable, or manageable by an administrator (who sees that it exists, not what is in it)."""
    lib = db.one("SELECT * FROM libraries WHERE id=? AND kind='library'", (library_id,))
    if lib is None or not (policy.can_read(db, member, library_id) or policy.can_manage(db, member, library_id)):
        raise LookupError("library")
    return lib


def need_maintain(db, member: Member, library_id: int, addr: str = ""):
    lib = readable_library(db, member, library_id)
    if not policy.can_maintain(db, member, library_id):
        audit.record(db, "library.denied", _actor(member, addr), "library", library_id, outcome="denied", need="maintain")
        raise PermissionError("you may read this library but not change it")
    return lib


def need_manage(db, member: Member, library_id: int, addr: str = ""):
    lib = visible_library(db, member, library_id)
    if not policy.can_manage(db, member, library_id):
        audit.record(db, "library.denied", _actor(member, addr), "library", library_id, outcome="denied", need="manage")
        raise PermissionError("only the owner or an administrator may do this")
    return lib


def list_libraries(db, store, member: Member) -> list[dict]:
    ids = policy.readable_library_ids(db, member)
    rows = db.all("SELECT * FROM libraries WHERE kind='library' ORDER BY name, id")
    return [library_view(db, store, member, r) for r in rows if r["id"] in ids]


def create_library(db, member: Member, name, language, addr: str = "") -> int:
    check_name(name)
    lang = check_language(language)
    with db.write() as w:
        if w.execute("SELECT 1 FROM libraries WHERE owner_id=? AND name=?", (member.id, name)).fetchone():
            raise ValueError(f"you already have a library named {name}")
        lib = w.execute("INSERT INTO libraries(owner_id, name, language, created_at) VALUES(?,?,?,?)",
                        (member.id, name, lang, time.time())).lastrowid
        audit.record(db, "library.create", _actor(member, addr), "library", lib, name=name)
    return lib


def rename_library(db, member: Member, library_id: int, name, addr: str = "") -> None:
    lib = need_manage(db, member, library_id, addr)
    check_name(name)
    with db.write() as w:
        if w.execute("SELECT 1 FROM libraries WHERE owner_id=? AND name=? AND id<>?",
                     (lib["owner_id"], name, library_id)).fetchone():
            raise ValueError(f"the owner already has a library named {name}")
        w.execute("UPDATE libraries SET name=? WHERE id=?", (name, library_id))
        audit.record(db, "library.rename", _actor(member, addr), "library", library_id, name=name, was=lib["name"])


def delete_library(db, store, member: Member, library_id: int, addr: str = "") -> None:
    lib = need_manage(db, member, library_id, addr)
    with db.write():
        store.delete_library(library_id)
        audit.record(db, "library.delete", _actor(member, addr), "library", library_id, name=lib["name"])


def delete_release(db, store, member: Member, library_id: int, version: str, addr: str = "") -> None:
    need_maintain(db, member, library_id, addr)
    with db.write():
        if not store.delete_version(library_id, version):
            raise LookupError("release")
        audit.record(db, "release.delete", _actor(member, addr), "library", library_id, version=version)


def grants(db, member: Member, library_id: int, addr: str = "") -> list[dict]:
    need_manage(db, member, library_id, addr)
    return [dict(r) for r in db.all(
        """SELECT m.id AS member_id, m.email, m.name, g.level, g.granted_at FROM grants g
           JOIN members m ON m.id=g.member_id WHERE g.library_id=? AND m.status='active' ORDER BY m.email_norm""",
        (library_id,))]


def set_grant(db, member: Member, library_id: int, grantee_id: int, level, addr: str = "") -> None:
    lib = need_manage(db, member, library_id, addr)
    if level not in ("read", "maintain"):
        raise ValueError("level must be 'read' or 'maintain'")
    g = policy.load_member(db, grantee_id)
    if g is None or not g.active:
        raise ValueError("no such member")
    if g.id == lib["owner_id"]:
        raise ValueError("the owner needs no grant")
    with db.write() as w:
        w.execute("INSERT OR REPLACE INTO grants(library_id, member_id, level, granted_by, granted_at) VALUES(?,?,?,?,?)",
                  (library_id, g.id, level, member.id, time.time()))
        audit.record(db, "grant.set", _actor(member, addr), "library", library_id, member=g.id, level=level)


def remove_grant(db, member: Member, library_id: int, grantee_id: int, addr: str = "") -> None:
    need_manage(db, member, library_id, addr)
    with db.write() as w:
        n = w.execute("DELETE FROM grants WHERE library_id=? AND member_id=?", (library_id, grantee_id)).rowcount
        if n:
            audit.record(db, "grant.remove", _actor(member, addr), "library", library_id, member=grantee_id)


def set_visibility(db, admin: Member, library_id: int, visibility, addr: str = "") -> None:
    """Administrators only (FR-010)."""
    if not admin.is_admin:
        raise PermissionError("administrators only")
    if visibility not in ("private", "global"):
        raise ValueError("visibility must be 'private' or 'global'")
    with db.write() as w:
        lib = w.execute("SELECT visibility FROM libraries WHERE id=? AND kind='library'", (library_id,)).fetchone()
        if lib is None:
            raise LookupError("library")
        w.execute("UPDATE libraries SET visibility=? WHERE id=?", (visibility, library_id))
        audit.record(db, "library.visibility", _actor(admin, addr), "library", library_id, visibility=visibility,
                     was=lib["visibility"])


def set_owner(db, admin: Member, library_id: int, owner_id: int, addr: str = "") -> None:
    if not admin.is_admin:
        raise PermissionError("administrators only")
    new = policy.load_member(db, owner_id)
    if new is None or not new.active:
        raise ValueError("no such member")
    with db.write() as w:
        lib = w.execute("SELECT owner_id, name FROM libraries WHERE id=? AND kind='library'", (library_id,)).fetchone()
        if lib is None:
            raise LookupError("library")
        if w.execute("SELECT 1 FROM libraries WHERE owner_id=? AND name=? AND id<>?", (new.id, lib["name"], library_id)).fetchone():
            raise ValueError(f"that member already has a library named {lib['name']}")
        w.execute("UPDATE libraries SET owner_id=? WHERE id=?", (new.id, library_id))
        w.execute("DELETE FROM grants WHERE library_id=? AND member_id=?", (library_id, new.id))
        audit.record(db, "library.owner", _actor(admin, addr), "library", library_id, owner=new.id, was=lib["owner_id"])


def workspace_of(db, member: Member, project_id: int, language: str | None = None, create: bool = False) -> int | None:
    """The member's working copy of a project (a private library only they can read)."""
    r = db.one("SELECT id FROM libraries WHERE kind='workspace' AND owner_id=? AND workspace_project_id=?",
               (member.id, project_id))
    if r is not None or not create:
        return r["id"] if r else None
    if not policy.can_see_project(db, member, project_id):
        raise LookupError("project")
    lang = language or db.one("SELECT language FROM projects WHERE id=?", (project_id,))["language"]
    with db.write() as w:
        return w.execute("""INSERT INTO libraries(owner_id, name, language, kind, workspace_project_id, created_at)
                            VALUES(?,?,?,'workspace',?,?)""",
                         (member.id, f"workspace-{project_id}-{member.id}", lang, project_id, time.time())).lastrowid


# ---------------------------------------------------------------------- projects
def slugify(name: str) -> str:
    base = re.sub(r"[^a-z0-9]+", "-", name.lower()).strip("-")[:32] or "project"
    return f"{base}-{secrets.token_hex(4)}"


def project_row(db, member: Member, project_id: int, owner_only: bool = False):
    p = db.one("SELECT * FROM projects WHERE id=?", (project_id,))
    if p is None or not policy.can_see_project(db, member, project_id):
        raise LookupError("project")
    if owner_only and p["owner_id"] != member.id:
        raise PermissionError("only the project's owner may change it")
    return p


def project_view(db, member: Member, p) -> dict:
    mine = p["owner_id"] == member.id
    readable = policy.readable_library_ids(db, member)
    libs = []
    for r in db.all("""SELECT pl.alias, pl.pinned_version, pl.library_id, l.name, l.language FROM project_libraries pl
                       JOIN libraries l ON l.id=pl.library_id WHERE pl.project_id=? ORDER BY pl.alias""", (p["id"],)):
        ok = r["library_id"] in readable
        libs.append({"alias": r["alias"], "pinned_version": r["pinned_version"], "available": ok,
                     **({"library_id": r["library_id"], "name": r["name"], "language": r["language"]} if ok else {})})
    owner = db.one("SELECT id, email, name FROM members WHERE id=?", (p["owner_id"],))
    out = {"id": p["id"], "name": p["name"], "slug": p["slug"], "language": p["language"],
           "language_version": p["language_version"], "owner": dict(owner), "mine": mine, "libraries": libs,
           "has_workspace": workspace_of(db, member, p["id"]) is not None, "created_at": p["created_at"]}
    if mine:
        out["members"] = [dict(r) for r in db.all(
            """SELECT m.id, m.email, m.name FROM project_members pm JOIN members m ON m.id=pm.member_id
               WHERE pm.project_id=? AND m.status='active' ORDER BY m.email_norm""", (p["id"],))]
    return out


def list_projects(db, member: Member) -> list[dict]:
    rows = db.all("""SELECT p.* FROM projects p WHERE p.owner_id=:m OR EXISTS(
                     SELECT 1 FROM project_members pm WHERE pm.project_id=p.id AND pm.member_id=:m) ORDER BY p.name, p.id""",
                  {"m": member.id}) if member.active else []
    return [project_view(db, member, p) for p in rows]


def _language_fields(language, language_version) -> tuple[str, str | None]:
    lang = check_language(language or "java")
    lv = None
    if language_version not in (None, ""):
        lv = LV.canonical(lang, language_version)
        if lv is None:
            raise ValueError(f"not a language version: {language_version!r}")
    return lang, lv


def create_project(db, member: Member, name, language=None, language_version=None, addr: str = "") -> int:
    if not isinstance(name, str) or not 1 <= len(name.strip()) <= 80:
        raise ValueError("name must be 1-80 characters")
    name = name.strip()
    lang, lv = _language_fields(language, language_version)
    with db.write() as w:
        if w.execute("SELECT 1 FROM projects WHERE owner_id=? AND name=?", (member.id, name)).fetchone():
            raise ValueError(f"you already have a project named {name}")
        pid = w.execute("INSERT INTO projects(owner_id, name, slug, language, language_version, created_at) VALUES(?,?,?,?,?,?)",
                        (member.id, name, slugify(name), lang, lv, time.time())).lastrowid
        audit.record(db, "project.create", _actor(member, addr), "project", pid, name=name)
    return pid


def update_project(db, member: Member, project_id: int, fields: dict, addr: str = "") -> None:
    p = project_row(db, member, project_id, owner_only=True)
    name = fields.get("name", p["name"])
    if not isinstance(name, str) or not 1 <= len(name.strip()) <= 80:
        raise ValueError("name must be 1-80 characters")
    lang, lv = _language_fields(fields.get("language", p["language"]),
                                fields["language_version"] if "language_version" in fields else p["language_version"])
    with db.write() as w:
        if w.execute("SELECT 1 FROM projects WHERE owner_id=? AND name=? AND id<>?", (member.id, name.strip(), project_id)).fetchone():
            raise ValueError(f"you already have a project named {name.strip()}")
        w.execute("UPDATE projects SET name=?, language=?, language_version=? WHERE id=?", (name.strip(), lang, lv, project_id))
        audit.record(db, "project.update", _actor(member, addr), "project", project_id)


def delete_project(db, store, member: Member, project_id: int, addr: str = "") -> None:
    project_row(db, member, project_id, owner_only=True)
    with db.write() as w:
        for r in w.execute("SELECT id FROM libraries WHERE kind='workspace' AND workspace_project_id=?", (project_id,)).fetchall():
            store.delete_library(r["id"])
        w.execute("DELETE FROM projects WHERE id=?", (project_id,))
        audit.record(db, "project.delete", _actor(member, addr), "project", project_id)


def put_project_library(db, store, member: Member, project_id: int, library_id: int, alias=None, pinned_version=None,
                        addr: str = "") -> None:
    """Add a library to a project or change its alias and pin. Only libraries the owner can read (FR-013)."""
    project_row(db, member, project_id, owner_only=True)
    lib = readable_library(db, member, library_id)
    existing = db.one("SELECT alias FROM project_libraries WHERE project_id=? AND library_id=?", (project_id, library_id))
    alias = check_name(alias if alias not in (None, "") else (existing["alias"] if existing else lib["name"]), "alias")
    if alias == WORKSPACE_ALIAS:
        raise ValueError(f"'{WORKSPACE_ALIAS}' is reserved for your working copy")
    if pinned_version in ("", None):
        pinned_version = None
    elif pinned_version not in [v["version"] for v in store.versions(library_id)] or pinned_version == WORKSPACE_VERSION:
        raise ValueError(f"{lib['name']} has no indexed version '{pinned_version}'")
    with db.write() as w:
        if w.execute("SELECT 1 FROM project_libraries WHERE project_id=? AND alias=? AND library_id<>?",
                     (project_id, alias, library_id)).fetchone():
            raise ValueError(f"the project already uses the alias {alias}")
        w.execute("INSERT OR REPLACE INTO project_libraries(project_id, library_id, alias, pinned_version) VALUES(?,?,?,?)",
                  (project_id, library_id, alias, pinned_version))
        audit.record(db, "project.library", _actor(member, addr), "project", project_id, library=library_id, alias=alias)


def remove_project_library(db, member: Member, project_id: int, library_id: int, addr: str = "") -> None:
    project_row(db, member, project_id, owner_only=True)
    with db.write() as w:
        if w.execute("DELETE FROM project_libraries WHERE project_id=? AND library_id=?", (project_id, library_id)).rowcount:
            audit.record(db, "project.library_remove", _actor(member, addr), "project", project_id, library=library_id)


def share_project(db, member: Member, project_id: int, other_id: int, addr: str = "") -> None:
    """Let another member use the project's definition. Grants no library access (FR-018)."""
    p = project_row(db, member, project_id, owner_only=True)
    o = policy.load_member(db, other_id)
    if o is None or not o.active:
        raise ValueError("no such member")
    if o.id == p["owner_id"]:
        raise ValueError("the owner is already a member")
    with db.write() as w:
        w.execute("INSERT OR IGNORE INTO project_members(project_id, member_id, added_at) VALUES(?,?,?)",
                  (project_id, o.id, time.time()))
        audit.record(db, "project.share", _actor(member, addr), "project", project_id, member=o.id)


def unshare_project(db, store, member: Member, project_id: int, other_id: int, addr: str = "") -> None:
    p = project_row(db, member, project_id)
    if p["owner_id"] != member.id and other_id != member.id:   # a member may leave; only the owner removes others
        raise PermissionError("only the project's owner may change it")
    with db.write() as w:
        if w.execute("DELETE FROM project_members WHERE project_id=? AND member_id=?", (project_id, other_id)).rowcount:
            w.execute("DELETE FROM credentials WHERE project_id=? AND member_id=?", (project_id, other_id))
            for r in w.execute("SELECT id FROM libraries WHERE kind='workspace' AND workspace_project_id=? AND owner_id=?",
                               (project_id, other_id)).fetchall():
                store.delete_library(r["id"])
            audit.record(db, "project.unshare", _actor(member, addr), "project", project_id, member=other_id)
