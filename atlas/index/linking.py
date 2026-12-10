"""Pure helpers of indexing, carried over unchanged from the proof of concept: identifier splitting, type
normalisation, the identity key of a symbol, the text an entry is searched by, deprecation and call-site resolution."""
from __future__ import annotations

import re

from .model import TYPE_KINDS, FileFacts, Symbol



PRIMS = {"int": "Integer", "long": "Long", "double": "Double", "float": "Float", "boolean": "Boolean",
         "char": "Character", "byte": "Byte", "short": "Short"}


def split_ident(s: str) -> str:
    """CommandBuilder#addSubCommand -> 'command builder add sub command'."""
    s = re.sub(r"[^A-Za-z0-9]+", " ", s)
    s = re.sub(r"([a-z0-9])([A-Z])", r"\1 \2", s)
    s = re.sub(r"([A-Z]+)([A-Z][a-z])", r"\1 \2", s)
    return s.lower().strip()


def strip_generics(t: str) -> str:
    out, depth = [], 0
    for ch in t:
        if ch == "<":
            depth += 1
        elif ch == ">":
            depth -= 1
        elif depth == 0:
            out.append(ch)
    return "".join(out).strip()


def norm_type(t: str) -> str:
    """Comparable type key: erase generics and qualifiers, box primitives, keep arrays."""
    t = strip_generics(t.replace("...", "[]")).replace(" ", "")
    arr = ""
    while t.endswith("[]"):
        arr += "[]"
        t = t[:-2]
    t = t.split(".")[-1]
    t = PRIMS.get(t, t)
    return t + arr


def version_key(v: str):
    """Sortable key for version strings: '6.9.10' > '6.9.3'; '6.9.3+mc1.16.5' works too."""
    return [(0, int(p)) if p.isdigit() else (1, p) for p in re.split(r"[.\-+_]", v) if p]


def symbol_key(s: Symbol) -> str:
    """Identity of a symbol across versions: fqn plus erased parameter types (overloads stay distinct)."""
    if s.kind in ("method", "constructor"):
        return f"{s.fqn}({','.join(norm_type(p.type + ('[]' if p.varargs else '')) for p in s.params)})"
    return f"{s.kind}:{s.fqn}"


def deprecation(ext, s: Symbol, lines: list[str], type_docs) -> str | None:
    """'' / reason if the symbol (or its enclosing type) is deprecated, else None. What counts as marked
    deprecated is the language's (@Deprecated in Java, [Obsolete] in C#)."""
    def own(sym):
        return ext.deprecation(sym, lines)
    r = own(s)
    if r is None and s.owner:
        parts = s.owner.split(".")
        for i in range(len(parts), 0, -1):
            t = type_docs.get((s.package, ".".join(parts[:i])))
            if t is not None:
                r2 = own(t)
                if r2 is not None:
                    return f"(enclosing type {t.name} is deprecated) {r2}".strip()
    return r

def context_text(s: Symbol, owner: Symbol | None) -> str:
    """Text used for keyword + embedding search. Built only from extracted facts."""
    parts = [f"{s.kind} {s.owner + '.' if s.owner else ''}{s.name}", split_ident(s.name)]
    if s.owner:
        parts.append("in " + split_ident(s.owner))
    if s.params:
        parts.append("takes " + ", ".join(f"{p.type} {p.name}" for p in s.params))
    if s.return_type and s.kind == "method":
        parts.append("returns " + s.return_type)
    if s.javadoc:
        parts.append(s.javadoc[:400])
    if owner is not None and owner.javadoc and s is not owner:
        parts.append("class doc: " + owner.javadoc.split("\n")[0][:200])
    if s.calls:
        parts.append("uses " + " ".join(split_ident(c) for c in s.calls[:20]))
    lits = re.findall(r'"([^"\\]{3,60})"', s.source)
    if lits:
        parts.append("strings " + " | ".join(dict.fromkeys(lits[:6])))
    if s.annotations:
        parts.append(" ".join(s.annotations))
    return ". ".join(parts)


def index_callsites(cur, ver_id, facts: list[FileFacts], all_syms, ids):
    # type simple name -> list of (package, type_path)
    types_by_simple: dict[str, list[tuple[str, str]]] = {}
    for s in all_syms:
        if s.kind in TYPE_KINDS:
            types_by_simple.setdefault(s.name, []).append((s.package, s.type_path))
    members: dict[tuple[str, str, str], list[Symbol]] = {}
    by_name: dict[str, list[Symbol]] = {}
    sym_by_fqn = {s.fqn: s for s in all_syms}
    for s in all_syms:
        if s.kind in ("method", "constructor"):
            key_name = "<init>" if s.kind == "constructor" else s.name
            members.setdefault((s.package, s.owner, key_name), []).append(s)
            by_name.setdefault(key_name, []).append(s)

    def arity_ok(s: Symbol, argc: int) -> bool:
        if argc < 0:
            return True
        n = len(s.params)
        return n == argc or (s.params and s.params[-1].varargs and argc >= n - 1)

    def resolve_type(simple: str, f: FileFacts):
        simple = simple.split(".")[0] if simple and simple[0].isupper() else simple
        for imp in f.imports:
            if imp.endswith(".*") and not imp.startswith("static "):   # a whole package / C# namespace
                for p, tp in types_by_simple.get(simple, []):
                    if p == imp[:-2] and tp == simple:
                        return p, tp
            elif imp.endswith("." + simple):
                pkg = imp[: -len(simple) - 1]
                for p, tp in types_by_simple.get(simple, []):
                    if p == pkg or imp == f"{p}.{tp}":
                        return p, tp
        for p, tp in types_by_simple.get(simple, []):
            if p == f.package:
                return p, tp
        cands = types_by_simple.get(simple, [])
        return cands[0] if len(cands) == 1 else None

    resolved = total = 0
    rows = []
    for f in facts:
        for c in f.calls:
            total += 1
            target = None
            owner = None
            recv = c.receiver
            if c.name == "<init>":
                owner = resolve_type(recv.split(".")[-1], f)
            elif recv == "" or recv == "this":
                enc = c.enclosing.split("#")[0]
                owner = (f.package, enc[len(f.package) + 1:] if f.package else enc)
            elif re.fullmatch(r"[A-Z]\w*(\.[A-Z]\w*)*", recv):
                owner = resolve_type(recv.split(".")[-1], f) or resolve_type(recv, f)
            elif re.fullmatch(r"[a-z_]\w*", recv):
                # local variable / parameter / field: look for its declared type in the enclosing source
                enc_sym = sym_by_fqn.get(c.enclosing)
                hay = (enc_sym.source if enc_sym else "")
                m = re.search(r"\b([A-Z]\w*)(?:<[^;=()]*>)?(?:\[\])*\s+" + re.escape(recv) + r"\b", hay)
                if m:
                    owner = resolve_type(m.group(1), f)
                    if owner is None:
                        owner = ("<external>", m.group(1))   # typed, but not an indexed type: never guess by name
            if owner:
                cands = [s for s in members.get((owner[0], owner[1], c.name), []) if arity_ok(s, c.argc)]
                target = cands[0] if cands else None
            if target is None and c.name != "<init>" and recv and (not owner or owner[0] == "<external>"):
                # a C# extension method: text.Colorize() calls static Colorize(this string raw)
                ext_c = [s for s in by_name.get(c.name, []) if "extension" in s.modifiers
                         and arity_ok(s, c.argc + 1 if c.argc >= 0 else -1)]
                if owner:
                    ext_c = [s for s in ext_c if strip_generics(s.params[0].type) == owner[1]]
                if len(ext_c) == 1:
                    target = ext_c[0]
            if target is None and c.name != "<init>" and not owner:
                cands = [s for s in by_name.get(c.name, []) if arity_ok(s, c.argc)]
                if len(cands) == 1:
                    target = cands[0]
            sid = ids.get(id(target)) if target is not None else None
            resolved += sid is not None
            rows.append((ver_id, sid, c.receiver, c.name, c.argc, c.file, c.line, c.enclosing, c.snippet))
    cur.executemany("""INSERT INTO callsites(version_id, symbol_id, receiver, name, argc, file, line, enclosing,
                       snippet) VALUES(?,?,?,?,?,?,?,?,?)""", rows)
    return resolved, total
