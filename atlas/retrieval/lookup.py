"""Lookups and the code check, inside a resolved scope.

Carried over from the proof of concept's `api.py`. An `Atlas` is created per request for one `Scope`
(access/scope.py): every query reads the temp view `scoped`, which holds only entries of the in-scope releases, and
shows each library under the alias it has in the caller's project. Nothing here can name or count a library outside
the scope: history, suggestions, notes and "exists in other versions" hints are limited to in-scope libraries.
"""
from __future__ import annotations

import json
import re
from difflib import SequenceMatcher

from ..access.scope import Scope, unknown_library
from ..index import extractors as X
from ..index import langver as LV
from ..index.extract_java import _PARSER, _norm_ws, _text
from ..index.linking import strip_generics, version_key
from ..index.model import CLASSLIKE_KINDS_SQL, TYPE_KINDS, TYPE_KINDS_SQL
from ..index.store import Store
from . import search as S


class Atlas:
    def __init__(self, store: Store, scope: Scope, embedder=None):
        self.store = store
        self.scope = scope
        self.embedder = embedder if embedder is not None else store.embedder
        self._lines_cache: dict = {}
        self._vin = "(-1)"
        self._lv = None     # the caller's target language version for the current call (see _scope)
        self._lang = None   # the language of the current call: given, else that of the scoped releases
        self._aliases = {e.library_id: e.alias for e in scope.entries}
        self._libs = "(" + (",".join(str(int(i)) for i in scope.library_ids) or "-1") + ")"

    # ---------------------------------------------------------------- scope
    def _scope(self, libraries=None, language=None, language_version=None) -> list[int]:
        """Resolve the request's releases inside the caller's scope and expose them as the temp view `scoped`
        (one row per entry, newest scoped release). `libraries` can only narrow the scope; left-out language and
        language version default to the project's."""
        language = language or self.scope.language
        language_version = language_version or self.scope.language_version
        if language_version not in (None, "") and LV.parse_version(language, language_version) is None:
            raise ValueError(f"not a language version: {language_version!r}")
        named = bool(libraries)
        sc = self.scope.narrowed(libraries)
        lang = LV.norm_language(language)
        if lang and not any(e.language == lang for e in self.scope.entries):
            known = sorted({e.language for e in self.scope.entries})
            raise ValueError(f"no indexed {LV.display(lang)} libraries (indexed languages: {', '.join(known) or 'none'})")
        ids = []
        for e in sc.entries:
            if lang and e.language != lang:
                if named:
                    raise ValueError(f"{e.alias} is a {LV.display(e.language)} library, not {LV.display(lang)}")
                continue
            if e.pinned_version:
                vs = self.store.versions(e.library_id)
                hit = next((v for v in vs if v["version"] == e.pinned_version), None)
                if hit is None:
                    raise ValueError(f"{e.alias} has no indexed version '{e.pinned_version}' "
                                     f"(indexed: {', '.join(v['version'] for v in vs)})")
            else:
                hit = self.store.pick_version(e.library_id, e.language, language_version or None)
            if hit is not None:
                ids.append(hit["id"])
        self._lv = language_version or None
        vin = "(" + ",".join(str(int(i)) for i in ids) + ")" if ids else "(-1)"
        langs = {r[0] for r in self.store.db.execute(
            f"SELECT DISTINCT l.language FROM versions v JOIN libraries l ON l.id=v.lib_id WHERE v.id IN {vin}")}
        self._lang = lang or (langs.pop() if len(langs) == 1 else None)
        self._vin = vin
        db = self.store.db
        db.execute("DROP VIEW IF EXISTS temp.scoped")
        db.execute(f"""CREATE TEMP VIEW scoped AS
            SELECT s.*, sv.file, sv.line_start, sv.line_end, sv.usage_count, sv.version_id,
                   v.version AS lib_version, {S.alias_sql(self._aliases)} AS lib, l.language AS lib_language,
                   v.language_version AS lib_language_version
            FROM symbol_versions sv JOIN symbols s ON s.id=sv.symbol_id
            JOIN versions v ON v.id=sv.version_id JOIN libraries l ON l.id=v.lib_id
            WHERE sv.version_id IN {vin}
              AND sv.version_id=(SELECT MAX(x.version_id) FROM symbol_versions x
                                 WHERE x.symbol_id=s.id AND x.version_id IN {vin})""")
        return ids

    def _guard(fn):
        """Turn scope errors (unknown library/version) into a tool-friendly error object."""
        def wrapped(self, *a, **kw):
            try:
                return fn(self, *a, **kw)
            except ValueError as e:
                return {"error": str(e)}
        wrapped.__name__, wrapped.__doc__ = fn.__name__, fn.__doc__
        return wrapped

    # ---------------------------------------------------------------- read
    def libraries(self) -> list[dict]:
        """The libraries of the caller's scope, by alias, with their indexed releases."""
        out = []
        for e in self.scope.entries:
            vs = self.store.versions(e.library_id)
            counts = {v["id"]: self.store.release_size(v["id"]) for v in vs}
            out.append({"name": e.alias, "language": e.language, "latest": vs[-1]["version"] if vs else None,
                        **({"pinned": e.pinned_version} if e.pinned_version else {}),
                        "versions": [{"version": v["version"], "symbols": counts.get(v["id"], 0),
                                      "language_version": v["language_version"],
                                      "language_version_source": v["language_version_source"]} for v in vs]})
        return out

    @_guard
    def search(self, libraries=None, language=None, language_version=None, **kw):
        scope = self._scope(libraries, language, language_version)
        return S.search(self.store, self.embedder, scope=scope, aliases=self._aliases,
                        language_version=self._lv, language=self._lang, **kw)

    def _rows_for(self, fqn: str):
        db = self.store.db
        q = "SELECT * FROM scoped "
        rows = db.execute(q + "WHERE fqn=?", (fqn,)).fetchall()
        if not rows and "#" not in fqn:
            if "." in fqn:   # "Owner.method" / "pkg.Owner.method"
                owner, name = fqn.rsplit(".", 1)
                rows = db.execute(q + "WHERE (package || '.' || owner)=? AND name=?", (owner, name)).fetchall()
                if not rows:
                    rows = db.execute(q + "WHERE owner=? AND name=? AND kind IN ('method','constructor','field')",
                                      (owner.split(".")[-1], name)).fetchall()
            if not rows:
                rows = db.execute(q + f"WHERE name=? AND kind IN {TYPE_KINDS_SQL}", (fqn.split(".")[-1],)).fetchall()
        return rows

    @_guard
    def symbol(self, fqn: str, examples: int = 3, include_source: bool = True, libraries=None,
               language=None, language_version=None) -> dict:
        self._scope(libraries, language, language_version)
        rows = self._rows_for(fqn)
        if not rows:
            return {"error": f"no symbol '{fqn}' in scope", "scope": self._scope_label(),
                    "hint": "use search; or the symbol may only exist in another version (see history)",
                    "history": self.history(fqn)}
        if rows[0]["kind"] in TYPE_KINDS:
            return self.type_outline(rows[0]["fqn"], libraries=libraries, language=language,
                                     language_version=language_version)
        out = {"fqn": rows[0]["fqn"], "overloads": []}
        for r in rows:
            o = S.summarize(r, versions=self.store.versions_of(r["id"]), language_version=self._lv)
            o.update({"modifiers": r["modifiers"], "throws": json.loads(r["throws"]),
                      "location": f"{r['file']}:{r['line_start']}"})
            if include_source:
                o["source"] = r["source"]
            ex = self.store.db.execute(
                f"SELECT file, line, enclosing, snippet FROM callsites WHERE symbol_id=? AND version_id IN {self._vin} "
                "ORDER BY length(snippet) LIMIT ?", (r["id"], examples)).fetchall()
            o["usage_examples"] = [dict(e) for e in ex]
            notes = self.store.notes_for(r["lib_id"], r["fqn"])
            if notes:
                o["notes"] = [{"text": n["text"], "author": n["author"], "kind": n["kind"],
                               "versions": n["version_range"]} for n in notes]
            d = self.store.summary(r["id"])
            if d:
                o["summary"] = d   # written by an agent: a hint, the source is the truth
            out["overloads"].append(o)
        return out

    @_guard
    def type_outline(self, fqn: str, include_private: bool = False, libraries=None, language=None,
                     language_version=None) -> dict:
        self._scope(libraries, language, language_version)
        rows = self._rows_for(fqn)
        t = next((r for r in rows if r["kind"] in TYPE_KINDS), None)
        if t is None:
            return {"error": f"no type '{fqn}' in scope", "scope": self._scope_label(), "history": self.history(fqn)}
        db = self.store.db
        path = t["owner"] + "." + t["name"] if t["owner"] else t["name"]
        vis = "" if include_private else "AND visibility IN ('public','protected')"
        # the members are found by owner first (index sym_owner); asking the view directly lets the ORDER BY talk
        # the planner into walking every entry of the library
        members = db.execute(
            f"SELECT * FROM scoped WHERE id IN (SELECT id FROM symbols WHERE lib_id=? AND package=? AND owner=? {vis}) "
            "ORDER BY kind, line_start", (t["lib_id"], t["package"], path)).fetchall()
        subtypes = [r for r in db.execute(
            # candidates by name from the library's types first (index sym_kind), scope membership only for those
            f"SELECT fqn, extends FROM scoped WHERE id IN (SELECT id FROM symbols WHERE lib_id=? "
            f"AND kind IN {CLASSLIKE_KINDS_SQL} AND extends LIKE ?)", (t["lib_id"], f"%{t['name']}%")).fetchall()
            if re.search(r"(?<![\w.])" + re.escape(t["name"]) + r"(?!\w)", strip_generics(" ".join(json.loads(r["extends"]))))]
        out = {
            "fqn": t["fqn"], "kind": t["kind"], "declaration": t["signature"],
            "library": f"{t['lib']}@{t['lib_version']}",
            **S.language_fields(t, self._lv),
            "in_versions": S.compact_versions(self.store.versions_of(t["id"])),
            **({"deprecated": t["deprecated"] or True} if t["deprecated"] is not None else {}),
            "import": S.import_line(t["lib_language"], t["package"], t["owner"], t["name"])
                      + ("" if "." not in path else f"  // nested: {path}"),
            "doc": t["javadoc"], "location": f"{t['file']}:{t['line_start']}",
            "constructors": [_sig(m) for m in members if m["kind"] == "constructor"],
            "static_methods": [_sig(m) for m in members if m["kind"] == "method" and m["is_static"]],
            "instance_methods": [_sig(m) for m in members if m["kind"] == "method" and not m["is_static"]],
            "fields": [_sig(m) for m in members if m["kind"] == "field"],
            "nested_types": [m["fqn"] for m in members if m["kind"] in TYPE_KINDS],
            "known_subtypes": [s["fqn"] for s in subtypes][:15],
        }
        if t["kind"] == "annotation":
            out["annotated_declarations"] = self._annotated_with(t["lib_id"], t["name"])[:10]
        if out["known_subtypes"] or t["kind"] == "annotation":
            ex = (out.get("annotated_declarations") or [{"fqn": s} for s in out["known_subtypes"]])[:1]
            if ex:
                src = self._type_head(ex[0]["fqn"])
                if src:
                    out["example_declaration"] = src
        notes = self.store.notes_for(t["lib_id"], t["fqn"])
        if notes:
            out["notes"] = [{"text": n["text"], "author": n["author"], "kind": n["kind"],
                             "versions": n["version_range"]} for n in notes]
        return out

    def _scope_label(self) -> list[str]:
        return sorted(f"{self._aliases.get(r['lib_id'], '')}@{r['version']}" for r in self.store.db.execute(
            f"SELECT v.lib_id, v.version FROM versions v WHERE v.id IN {self._vin}"))

    def _annotated_with(self, lib_id: int, anno: str) -> list[dict]:
        rows = self.store.db.execute(
            "SELECT fqn, kind, file, line_start, version_id FROM scoped WHERE lib_id=? AND kind IN "
            "('class','interface','enum','record','struct','method','field') ORDER BY file", (lib_id,)).fetchall()
        out = []
        for r in rows:
            head = self._decl_annotations(r["version_id"], r["file"], r["line_start"])
            if re.search(r"@" + re.escape(anno) + r"\b", head):
                out.append({"fqn": r["fqn"], "kind": r["kind"], "location": f"{r['file']}:{r['line_start']}"})
        return out

    def _decl_annotations(self, version_id: int, file: str, line: int) -> str:
        lines = self._file_lines(version_id, file)
        chunk = []
        for i in range(max(0, line - 1), min(len(lines), line + 7)):
            chunk.append(lines[i])
            if "{" in lines[i] or ";" in lines[i]:
                break
        return "\n".join(chunk)

    def _type_head(self, fqn: str, max_lines: int = 40) -> str:
        """Declaration + first lines of a type's source (shows how it implements/annotates)."""
        r = self.store.db.execute("SELECT file, line_start, line_end, version_id FROM scoped WHERE fqn=?", (fqn,)).fetchone()
        if not r:
            return ""
        lines = self._file_lines(r["version_id"], r["file"])
        a = r["line_start"] - 1
        return "\n".join(lines[a:min(r["line_end"], a + max_lines)])

    def _file_lines(self, version_id: int, file: str) -> list[str]:
        """File text comes from the index itself: the source tree need not be present at query time."""
        key = (version_id, file)
        if key not in self._lines_cache:
            r = self.store.db.execute("SELECT content FROM files WHERE version_id=? AND path=?", (version_id, file)).fetchone()
            self._lines_cache[key] = (r["content"] if r else "").splitlines()
        return self._lines_cache[key]

    @_guard
    def usages(self, fqn: str, limit: int = 8, libraries=None, language=None, language_version=None) -> list[dict]:
        self._scope(libraries, language, language_version)
        rows = self._rows_for(fqn)
        if not rows:
            return []
        db = self.store.db
        if rows[0]["kind"] in TYPE_KINDS:
            t = rows[0]
            path = t["owner"] + "." + t["name"] if t["owner"] else t["name"]
            q = f"""SELECT c.file, c.line, c.enclosing, c.snippet FROM callsites c JOIN symbols s ON s.id=c.symbol_id
                    WHERE c.version_id IN {self._vin} AND s.lib_id=? AND s.package=? AND s.owner=? AND c.enclosing NOT LIKE ?
                    ORDER BY c.file LIMIT ?"""
            return [dict(r) for r in db.execute(q, (t["lib_id"], t["package"], path, t["fqn"] + "%", limit))]
        ids = [r["id"] for r in rows]
        q = (f"SELECT file, line, enclosing, snippet FROM callsites WHERE version_id IN {self._vin} "
             f"AND symbol_id IN ({','.join('?' * len(ids))}) LIMIT ?")
        return [dict(r) for r in db.execute(q, (*ids, limit))]

    # ---------------------------------------------------------------- versions
    def history(self, fqn: str, libraries=None) -> list[dict]:
        """Every indexed entry for a symbol name across all releases of the libraries in the caller's scope."""
        db = self.store.db
        libs = self._libs
        if libraries:
            libs = "(" + ",".join(str(int(i)) for i in self.scope.narrowed(libraries).library_ids) + ")"
        rows = db.execute(f"SELECT * FROM symbols WHERE fqn=? AND lib_id IN {libs}", (fqn,)).fetchall()
        if not rows and "." in fqn and "#" not in fqn:
            owner, name = fqn.rsplit(".", 1)
            rows = db.execute(f"SELECT * FROM symbols WHERE lib_id IN {libs} AND (owner=? OR (package || '.' || owner)=?) "
                              "AND name=?", (owner.split(".")[-1], owner, name)).fetchall()
        lib_names = self._aliases
        rows = [r for r in rows if self.store.versions_of(r["id"])]
        out = [{"library": lib_names.get(r["lib_id"]), "signature": r["signature"],
                "in_versions": S.compact_versions(self.store.versions_of(r["id"])),
                **({"deprecated": r["deprecated"] or True} if r["deprecated"] is not None else {})} for r in rows]
        return sorted(out, key=lambda o: o["in_versions"])

    @_guard
    def diff_versions(self, library: str, from_version: str, to_version: str, limit: int = 200) -> dict:
        """Public API changes between two indexed versions: added, removed, changed, newly deprecated."""
        e = self.scope.by_alias(library)
        if e is None:
            raise ValueError(unknown_library(library))
        vs = {v["version"]: v["id"] for v in self.store.versions(e.library_id)}
        for v in (from_version, to_version):
            if v not in vs:
                raise ValueError(f"{library} has no indexed version '{v}' (indexed: {', '.join(sorted(vs, key=version_key))})")
        a_id, b_id = vs[from_version], vs[to_version]
        db = self.store.db
        langs = self.store.release_language([a_id, b_id])

        def api(vid):
            return {r["key"]: r for r in db.execute(
                """SELECT s.* FROM symbol_versions sv JOIN symbols s ON s.id=sv.symbol_id WHERE sv.version_id=?
                   AND s.visibility IN ('public','protected')""", (vid,))}
        a, b = api(a_id), api(b_id)
        added = [b[k]["fqn"] + "  " + b[k]["signature"] for k in b.keys() - a.keys()]
        removed = [a[k]["fqn"] + "  " + a[k]["signature"] for k in a.keys() - b.keys()]
        changed, deprecated = [], []
        for k in a.keys() & b.keys():
            x, y = a[k], b[k]
            if x["id"] == y["id"]:
                continue
            if x["deprecated"] is None and y["deprecated"] is not None:
                deprecated.append({"fqn": y["fqn"], "reason": y["deprecated"]})
            what = [f for f in ("signature", "modifiers", "throws", "javadoc", "source", "annotations", "deprecated",
                               "extends") if x[f] != y[f]] or ["members/context"]
            entry = {"fqn": y["fqn"], "changed": what}
            if "signature" in what or "modifiers" in what:
                entry.update({"from": x["signature"], "to": y["signature"]})
            changed.append(entry)
        # a removed overload often reappears with other parameter types: pair them up by fqn
        moved = sorted({r.split("  ")[0] for r in removed} & {r.split("  ")[0] for r in added})
        lang_change = ({"language_version": {"from": langs[a_id][1], "to": langs[b_id][1]}}
                       if langs[a_id][1] != langs[b_id][1] else {})
        return {"library": library, "from": from_version, "to": to_version, **lang_change,
                "summary": {"added": len(added), "removed": len(removed), "changed": len(changed),
                            "newly_deprecated": len(deprecated)},
                "removed": sorted(removed)[:limit], "added": sorted(added)[:limit],
                "signature_changed_same_name": moved[:limit],
                "newly_deprecated": deprecated[:limit],
                "changed": sorted(changed, key=lambda e: e["fqn"])[:limit]}

    # ---------------------------------------------------------------- verify
    @_guard
    def check_code(self, code: str, libraries=None, language=None, language_version=None) -> dict:
        """Static check of a Java snippet/file against the scoped versions: unknown classes, members and arity.

        Only references that resolve to an indexed package are judged; everything else is ignored.
        language_version: the Java version the code is built with; using a library release built for a newer one is
        a warning.
        Other languages (the given one, else that of the scoped libraries) are not checked yet: the answer then says
        `checked: false` and has no problems, rather than judging their code by Java's rules.
        """
        self._scope(libraries, language, language_version)
        lang = self._lang or "java"
        if not X.get(lang).checks:
            return {"scope": self._scope_label(), "checked": False, "language": LV.display(lang),
                    "note": f"check_code supports {', '.join(LV.display(e) for e in X.supported() if X.get(e).checks)} "
                            f"only so far; this {LV.display(lang)} code was not checked",
                    "checked_references": 0, "indexed_imports": [], "problems": [], "warnings": [], "references": [],
                    "verdict": "not checked"}
        src = code.encode()
        tree = _PARSER.parse(src)
        db = self.store.db
        pkgs = {r[0] for r in db.execute("SELECT DISTINCT package FROM scoped")}
        # packages of every release of the in-scope libraries (never of a library outside the scope)
        all_pkgs = {r[0] for r in db.execute(f"SELECT DISTINCT package FROM symbols WHERE lib_id IN {self._libs}")}
        roots = {".".join(p.split(".")[:2]) for p in all_pkgs if p.count(".") >= 1}
        imported: dict[str, tuple[str, str]] = {}   # simple -> (package, type path)
        problems, ok = [], []
        refs: set[str] = set()   # indexed types and methods the code uses (feedback.py links them to searches)
        newer: dict[str, dict] = {}   # library@version built for a newer language than the target -> warning
        if code.startswith("﻿"):
            problems.append({"line": 1, "problem": "file starts with a UTF-8 BOM; javac rejects it "
                             "(PowerShell 5 Set-Content/Out-File -Encoding utf8 adds one)"})

        def find_type(pkg: str, name: str):
            return db.execute(f"SELECT * FROM scoped WHERE package=? AND name=? AND kind IN {TYPE_KINDS_SQL}",
                              (pkg, name)).fetchone()

        def other_versions(fqn_like: str) -> dict:
            h = self.history(fqn_like)
            return {"exists_in_other_versions": [x["in_versions"] for x in h]} if h else {}

        for node in tree.root_node.children:
            if node.type != "import_declaration":
                continue
            line = node.start_point[0] + 1
            imp = _norm_ws(_text(node, src))[len("import"):].strip(" ;")
            static = imp.startswith("static ")
            imp = imp.replace("static ", "").strip()
            if not any(imp.startswith(r) for r in roots):
                continue
            if imp.endswith(".*"):
                if imp[:-2] not in pkgs:
                    problems.append({"line": line, "problem": f"package {imp[:-2]} not in scope"})
                continue
            parts = imp.split(".")
            found = None
            for i in range(len(parts) - 1, 0, -1):
                pkg, rest = ".".join(parts[:i]), parts[i:]
                if pkg in pkgs:
                    found = (pkg, rest)
                    break
            if not found:
                problems.append({"line": line, "problem": f"import {imp}: package not in scope",
                                 "suggest": self._suggest_type(parts[-1]), **other_versions(imp)})
                continue
            pkg, rest = found
            if rest[0][:1].islower():   # e.g. com.demo.util.permission.X: sub-package does not exist
                problems.append({"line": line, "problem": f"import {imp}: package {'.'.join(parts[:-1])} not in scope",
                                 "suggest": self._suggest_type(parts[-1])})
                continue
            trow = find_type(pkg, rest[0])
            if trow is None:
                problems.append({"line": line, "problem": f"import {imp}: no type {rest[0]} in {pkg}",
                                 "suggest": self._suggest_type(rest[0]), **other_versions(f"{pkg}.{rest[0]}")})
                continue
            req = S.language_fields(trow, self._lv).get("requires_newer_language")
            label = f"{trow['lib']}@{trow['lib_version']}"
            if req and label not in newer:
                newer[label] = {"line": line, "severity": "warning", "problem": f"{label} is {req}"}
            if static:
                member = rest[-1]
                exists = db.execute("SELECT 1 FROM scoped WHERE package=? AND owner=? AND name=?",
                                    (pkg, ".".join(rest[:-1]), member)).fetchone()
                if not exists and member != "*":
                    problems.append({"line": line, "problem": f"static import {imp}: no member {member}"})
            else:
                imported[rest[-1]] = (pkg, ".".join(rest))
                ok.append(imp)
                refs.add(f"{pkg}.{'.'.join(rest)}")

        checked = 0
        stack = [tree.root_node]
        while stack:
            n = stack.pop()
            stack.extend(n.children)
            if n.type == "method_invocation":
                obj = n.child_by_field_name("object")
                if obj is None:
                    continue
                recv = _text(obj, src)
                tname = recv if recv in imported else (
                    _var_type(n, recv, src) if re.fullmatch(r"[A-Za-z_$][\w$]*", recv) else None)
                if not tname or tname not in imported:
                    continue
                pkg, path = imported[tname]
                name = _text(n.child_by_field_name("name"), src)
                argc = len(n.child_by_field_name("arguments").named_children)
                checked += 1
                found = self._check_member(pkg, path, name, argc, recv in imported, n.start_point[0] + 1)
                problems.extend(found)
                if not any(p.get("severity") != "warning" for p in found):
                    refs.add(f"{pkg}.{path}#{name}")
            elif n.type == "object_creation_expression":
                tname = re.sub(r"<.*", "", _text(n.child_by_field_name("type"), src)).split(".")[-1]
                if tname not in imported:
                    continue
                pkg, path = imported[tname]
                argc = len(n.child_by_field_name("arguments").named_children)
                checked += 1
                problems.extend(self._check_member(pkg, path, "<init>", argc, False, n.start_point[0] + 1))
        problems = list(newer.values()) + problems
        warnings = [p for p in problems if p.get("severity") == "warning"]
        errors = [p for p in problems if p.get("severity") != "warning"]
        return {"scope": self._scope_label(), "checked": True, "checked_references": checked, "indexed_imports": ok,
                "problems": errors, "warnings": warnings, "references": sorted(refs),
                "verdict": "ok" if not errors else f"{len(errors)} problem(s)"}

    def _supertypes(self, pkg: str, path: str, depth: int = 0, external: list | None = None) -> list[tuple[str, str]]:
        """(package, path) of indexed supertypes, resolved by simple name within the scope.
        external: if a list is passed, it receives the names of supertypes that are NOT indexed (e.g. a Forge or JDK
        class): their members are unknown, so a member missing from the indexed part cannot be called an error."""
        if depth > 5:
            if external is not None:
                external.append("...")   # hierarchy not followed to the end: unknown
            return []
        row = self.store.db.execute(
            "SELECT extends FROM scoped WHERE package=? AND (owner || CASE WHEN owner='' THEN '' ELSE '.' END || name)=? "
            f"AND kind IN {CLASSLIKE_KINDS_SQL}", (pkg, path)).fetchone()
        if not row:
            return []
        out = []
        for clause in json.loads(row["extends"]):
            # last segment of each (possibly qualified) type name: 'extends a.b.Event implements Foo.Bar<T>'
            for nm in re.findall(r"(?<![\w.])(?:\w+\.)*([A-Z]\w*)", strip_generics(clause)):
                t = self.store.db.execute("SELECT package, owner, name FROM scoped WHERE name=? AND kind IN "
                                          "('class','interface','enum','record')", (nm,)).fetchone()
                if t:
                    tp = (t["package"], f"{t['owner']}.{t['name']}" if t["owner"] else t["name"])
                    out.append(tp)
                    out.extend(self._supertypes(*tp, depth + 1, external))
                elif external is not None:
                    external.append(nm)
        return out

    # members every type has without declaring them
    OBJECT_METHODS = {"toString", "equals", "hashCode", "getClass", "notify", "notifyAll", "wait"}
    ENUM_METHODS = {"values", "valueOf", "name", "ordinal", "compareTo", "getDeclaringClass", "describeConstable"}

    def _check_member(self, pkg, path, name, argc, static_call, line) -> list[dict]:
        db = self.store.db
        external: list[str] = []
        owners = [(pkg, path)] + ([] if name == "<init>" else self._supertypes(pkg, path, external=external))
        if name != "<init>":
            if name in self.OBJECT_METHODS:
                return []
            kinds = {r[0] for p, o in owners for r in db.execute(
                "SELECT kind FROM scoped WHERE package=? AND (owner || CASE WHEN owner='' THEN '' ELSE '.' END || name)=? "
                f"AND kind IN {TYPE_KINDS_SQL}", (p, o))}
            if "enum" in kinds and name in self.ENUM_METHODS:
                return []
        cands = []
        for p, o in owners:
            if name == "<init>":
                cands += db.execute("SELECT * FROM scoped WHERE package=? AND owner=? AND kind='constructor'", (p, o)).fetchall()
            else:
                cands += db.execute("SELECT * FROM scoped WHERE package=? AND owner=? AND name=? AND kind='method'",
                                    (p, o, name)).fetchall()
        label = f"{path}.{name}"
        if not cands:
            if name == "<init>" or external:
                return []   # implicit default constructor / may be inherited from a supertype that is not indexed
            similar = db.execute("SELECT name FROM scoped WHERE package=? AND owner=? AND kind='method'", (pkg, path)).fetchall()
            sugg = sorted({r[0] for r in similar}, key=lambda x: -_similar(x, name))[:5]
            issue = {"line": line, "problem": f"{label}: no such method in scope", "did_you_mean": sugg}
            hist = self.history(f"{pkg}.{path}.{name}")
            if hist:
                issue["exists_in_other_versions"] = [f"{h['signature']}  [{h['in_versions']}]" for h in hist]
            return [issue]
        params = [json.loads(c["params"]) for c in cands]
        fits = [c for c, ps in zip(cands, params)
                if len(ps) == argc or (ps and ps[-1].get("varargs") and argc >= len(ps) - 1)]
        if not fits:
            if external and name != "<init>":
                return []   # a non-indexed supertype may declare the overload with this arity
            return [{"line": line, "problem": f"{label}: no overload takes {argc} argument(s)",
                     "overloads": [c["signature"] for c in cands]}]
        if all(c["visibility"] == "private" for c in fits):
            return [{"line": line, "problem": f"{label} is private"}]
        if static_call and not any(c["is_static"] for c in fits) and name != "<init>":
            return [{"line": line, "problem": f"{label} is an instance method, called statically",
                     "overloads": [c["signature"] for c in fits]}]
        dep = [c for c in fits if c["deprecated"] is not None]
        if dep and len(dep) == len(fits):
            return [{"line": line, "severity": "warning",
                     "problem": f"{label} is deprecated" + (f": {dep[0]['deprecated']}" if dep[0]["deprecated"] else "")}]
        return []

    def _suggest_type(self, name: str) -> list[str]:
        rows = self.store.db.execute(f"SELECT fqn, name FROM scoped WHERE kind IN {TYPE_KINDS_SQL}").fetchall()
        return [r["fqn"] for r in sorted(rows, key=lambda r: -_similar(r["name"], name))[:3]]

    del _guard


def _var_type(node, name: str, src: bytes) -> str | None:
    """Simple type name of the variable `name` as it is visible at `node`, following Java scoping: locals declared
    earlier in an enclosing block, for/try-with-resources/catch variables, parameters of the enclosing method or
    lambda, then fields of the enclosing classes. '' = declared but its type is not written (lambda parameter,
    multi-catch); None = not declared in this file (e.g. an inherited field). Arrays come back as 'T[]'."""
    def tname(t) -> str:
        return re.sub(r"<.*", "", _norm_ws(_text(t, src))).split(".")[-1] if t is not None else ""

    def from_decl(d) -> str | None:
        for v in d.named_children:
            if v.type == "variable_declarator" and _text(v.child_by_field_name("name"), src) == name:
                return tname(d.child_by_field_name("type")) + ("[]" if v.child_by_field_name("dimensions") else "")
        return None

    def named(n) -> bool:
        nm = n.child_by_field_name("name")
        return nm is not None and _text(nm, src) == name

    pos = node.start_byte
    n = node.parent
    while n is not None:
        kids = list(n.named_children)
        if n.type == "switch_block":   # a local of an earlier case group is still in scope
            kids = [c for g in kids for c in ([g] + list(g.named_children))]
        for c in kids:
            if c.type == "field_declaration" or (c.type == "local_variable_declaration" and c.start_byte < pos):
                r = from_decl(c)
                if r is not None:
                    return r
        if n.type in ("method_declaration", "constructor_declaration", "compact_constructor_declaration",
                      "lambda_expression", "record_declaration"):
            ps = n.child_by_field_name("parameters")
            if ps is not None:
                if ps.type == "identifier":
                    if _text(ps, src) == name:
                        return ""
                else:
                    for p in ps.named_children:
                        if p.type == "identifier" and _text(p, src) == name:
                            return ""
                        if p.type == "formal_parameter" and named(p):
                            return tname(p.child_by_field_name("type")) + ("[]" if p.child_by_field_name("dimensions") else "")
                        if p.type == "spread_parameter":
                            d = next((x for x in p.named_children if x.type == "variable_declarator"), None)
                            if d is not None and named(d):
                                t = next((x for x in p.named_children if x.type not in ("modifiers", "variable_declarator")), None)
                                return tname(t) + "[]"
        elif n.type == "enhanced_for_statement" and named(n):
            return tname(n.child_by_field_name("type"))
        elif n.type == "catch_clause":
            for p in n.named_children:
                if p.type == "catch_formal_parameter" and named(p):
                    ct = next((x for x in p.named_children if x.type == "catch_type"), None)
                    return tname(ct) if ct is not None and len(ct.named_children) == 1 else ""
        elif n.type == "try_with_resources_statement":
            rs = n.child_by_field_name("resources")
            for r in (rs.named_children if rs is not None else []):
                if r.type == "resource" and named(r):
                    return tname(r.child_by_field_name("type"))
        n = n.parent
    return None


def _sig(m) -> str:
    return ("[DEPRECATED] " if m["deprecated"] is not None else "") + m["signature"]


def _similar(a: str, b: str) -> float:
    return SequenceMatcher(None, a.lower(), b.lower()).ratio()
