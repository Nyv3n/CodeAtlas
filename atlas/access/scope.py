"""The effective scope of a request (FR-015): the one place that decides which libraries a caller's lookup may touch.

    project's libraries  ∩  libraries the member may read  (+ the member's own working copy of that project)

A `Scope` is resolved on every request (FR-016) and handed to retrieval, which accepts nothing else. A request's own
`libraries` argument can only pick from it: a name outside the scope gets the same answer as a name that exists
nowhere (FR-011).
"""
from __future__ import annotations

from dataclasses import dataclass

from . import policy

WORKSPACE_ALIAS = "workspace"   # how a member's working copy appears in their scope; reserved as a project alias
WORKSPACE_VERSION = "live"


@dataclass(frozen=True)
class Entry:
    alias: str
    library_id: int
    language: str
    pinned_version: str | None = None


@dataclass(frozen=True)
class Scope:
    member_id: int
    project_id: int | None
    entries: tuple[Entry, ...]
    language: str | None = None             # defaults for requests that leave them out (FR-017)
    language_version: str | None = None

    @property
    def aliases(self) -> list[str]:
        return [e.alias for e in self.entries]

    @property
    def library_ids(self) -> list[int]:
        return [e.library_id for e in self.entries]

    def by_alias(self, alias: str) -> Entry | None:
        return next((e for e in self.entries if e.alias == alias), None)

    def alias_of(self, library_id: int) -> str | None:
        return next((e.alias for e in self.entries if e.library_id == library_id), None)

    def narrowed(self, names) -> "Scope":
        """The scope restricted to the named aliases ('alias' or 'alias@version'). Unknown names raise ValueError
        with a message that is identical for "not in your scope" and "does not exist"."""
        if isinstance(names, str):
            names = [x.strip() for x in names.split(",") if x.strip()]
        if not names:
            return self
        picked = []
        for spec in names:
            alias, _, ver = str(spec).partition("@")
            e = self.by_alias(alias)
            if e is None:
                raise ValueError(unknown_library(alias))
            picked.append(Entry(e.alias, e.library_id, e.language, ver or e.pinned_version))
        return Scope(self.member_id, self.project_id, tuple(picked), self.language, self.language_version)


def unknown_library(name: str) -> str:
    return f"unknown library '{name}'"


def resolve(db, member: policy.Member, project_id: int) -> Scope | None:
    """The scope of `member` working in a project; None if the project is not theirs to use (owner or shared)."""
    if not policy.can_see_project(db, member, project_id):
        return None
    p = db.one("SELECT language, language_version FROM projects WHERE id=?", (project_id,))
    readable = policy.readable_library_ids(db, member)
    entries = [Entry(r["alias"], r["library_id"], r["language"], r["pinned_version"]) for r in db.all(
        """SELECT pl.alias, pl.library_id, pl.pinned_version, l.language FROM project_libraries pl
           JOIN libraries l ON l.id=pl.library_id WHERE pl.project_id=? AND l.kind='library' ORDER BY pl.alias""",
        (project_id,)) if r["library_id"] in readable]
    ws = db.one("""SELECT l.id, l.language FROM libraries l WHERE l.kind='workspace' AND l.owner_id=?
                   AND l.workspace_project_id=? AND EXISTS(SELECT 1 FROM versions v WHERE v.lib_id=l.id AND v.status='ready')""",
                (member.id, project_id))
    if ws is not None:
        entries.append(Entry(WORKSPACE_ALIAS, ws["id"], ws["language"], WORKSPACE_VERSION))
    return Scope(member.id, project_id, tuple(entries), p["language"], p["language_version"])


def resolve_all(db, member: policy.Member) -> Scope:
    """Everything a member may read, for the web interface without a project selected. Aliases are the library
    names, made unique with the owner's email where two readable libraries share a name."""
    rows = db.all(f"""SELECT l.id, l.name, l.language, m.email FROM libraries l JOIN members m ON m.id=l.owner_id
                      WHERE l.kind='library' AND l.id IN ({policy._READABLE}) ORDER BY l.name, l.id""", {"m": member.id}) \
        if member.active else []
    seen: dict[str, int] = {}
    for r in rows:
        seen[r["name"]] = seen.get(r["name"], 0) + 1
    entries = tuple(Entry(r["name"] if seen[r["name"]] == 1 else f"{r['name']}~{r['email'].split('@')[0]}-{r['id']}",
                          r["id"], r["language"]) for r in rows)
    return Scope(member.id, None, entries)
