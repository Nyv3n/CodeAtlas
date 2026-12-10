"""The language-neutral facts every extractor produces (codeatlas/extractors.py): types, members, call sites.

Fields keep Java's names (package, javadoc, throws) because Java came first; other languages map onto them:
a C# namespace is the `package`, an XML doc comment the `javadoc`, a `using` directive an import.
"""
from __future__ import annotations

from dataclasses import dataclass, field

# Kinds of type declarations, across languages. Everything else is a member: method, constructor or field.
TYPE_KINDS = ("class", "interface", "enum", "record", "annotation", "struct")
TYPE_KINDS_SQL = "(" + ",".join(f"'{k}'" for k in TYPE_KINDS) + ")"
# Types that can have subtypes and supertypes (an annotation can't).
CLASSLIKE_KINDS_SQL = "('class','interface','enum','record','struct')"
MAX_SOURCE = 6000


@dataclass
class Param:
    type: str
    name: str
    varargs: bool = False


@dataclass
class Symbol:
    kind: str                      # one of TYPE_KINDS, or method|constructor|field
    package: str                   # Java package / C# namespace
    owner: str                     # enclosing type path, e.g. "CommandBuilder" or "Outer.Inner" ("" for types at top level)
    name: str
    modifiers: list[str]
    file: str
    line_start: int
    line_end: int
    javadoc: str = ""              # the documentation comment, cleaned to plain text (Javadoc, C# XML doc, ...)
    annotations: list[str] = field(default_factory=list)   # Java annotations / C# attributes, as written
    type_params: str = ""
    return_type: str = ""          # methods: return type; fields: field type
    params: list[Param] = field(default_factory=list)
    throws: list[str] = field(default_factory=list)
    extends: list[str] = field(default_factory=list)
    source: str = ""
    calls: list[str] = field(default_factory=list)   # names of methods invoked in the body
    accessors: str = ""            # C# properties: "{ get; set; }" (shown in the signature)
    style: str = "java"            # how signature() writes it: "java" or "csharp" (generics, params, const, delegates)

    @property
    def type_path(self) -> str:
        """Dotted path of the type this symbol is or belongs to (without package)."""
        if self.kind in TYPE_KINDS:
            return f"{self.owner}.{self.name}" if self.owner else self.name
        return self.owner

    @property
    def fqn(self) -> str:
        base = f"{self.package}." if self.package else ""
        if self.kind in TYPE_KINDS:
            return base + self.type_path
        return f"{base}{self.owner}#{self.name}"

    @property
    def is_static(self) -> bool:
        return "static" in self.modifiers

    @property
    def visibility(self) -> str:
        for v in ("public", "protected", "private"):
            if v in self.modifiers:
                return v
        return "package"

    def _params_text(self) -> str:
        if self.style == "csharp":
            this = "extension" in self.modifiers   # the first parameter of an extension method is the receiver
            return ", ".join(f"{'this ' if this and i == 0 else ''}{'params ' if p.varargs else ''}{p.type} {p.name}"
                             for i, p in enumerate(self.params))
        return ", ".join(f"{p.type}{'...' if p.varargs else ''} {p.name}" for p in self.params)

    def signature(self) -> str:
        cs = self.style == "csharp"
        if cs and "delegate" in self.modifiers and self.kind in TYPE_KINDS:
            mods = " ".join(m for m in self.modifiers if m in ("public", "protected", "private", "internal"))
            return (f"{mods + ' ' if mods else ''}delegate {self.return_type} {self.name}{self.type_params}"
                    f"({self._params_text()})")
        if self.kind in ("method", "constructor"):
            ps = self._params_text()
            keep = ("public", "protected", "private", "static", "abstract", "default") + (
                ("internal", "virtual", "override", "async") if cs else ())
            mods = " ".join(m for m in self.modifiers if m in keep)
            ret = "" if self.kind == "constructor" else f"{self.return_type} "
            thr = f" throws {', '.join(self.throws)}" if self.throws else ""
            dflt = next((f" {a}" for a in self.annotations if a.startswith("default ")), "")
            if self.annotations == ["required"]:
                dflt = "  // required"
            if cs:   # C# puts type parameters after the name: T Get<T>(string key)
                return f"{mods + ' ' if mods else ''}{ret}{self.name}{self.type_params}({ps}){dflt}"
            tp = f"{self.type_params} " if self.type_params else ""
            return f"{mods + ' ' if mods else ''}{tp}{ret}{self.name}({ps}){thr}{dflt}"
        if self.kind == "field":
            keep = ("public", "protected", "private", "static", "final") + (
                ("internal", "const", "readonly", "event") if cs else ())
            mods = [m for m in self.modifiers if m in keep]
            if "const" in mods and "static" in mods:
                mods.remove("static")   # implied: a C# constant is static (kept in modifiers for is_static)
            acc = f" {self.accessors}" if self.accessors else ""
            return f"{' '.join(mods) + ' ' if mods else ''}{self.return_type} {self.name}{acc}"
        ext = f" {' '.join(self.extends)}" if self.extends else ""
        keep = ("public", "abstract", "final", "static") + (("internal", "sealed", "partial") if cs else ())
        mods = " ".join(m for m in self.modifiers if m in keep)
        return f"{mods + ' ' if mods else ''}{self.kind} {self.name}{self.type_params}{ext}"


@dataclass
class CallSite:
    receiver: str     # text of the receiver expression ("" for unqualified calls)
    name: str
    argc: int
    file: str
    line: int
    package: str
    enclosing: str    # fqn of the enclosing method/constructor/type
    snippet: str


@dataclass
class FileFacts:
    path: str
    package: str
    imports: list[str]   # "pkg.Type", "pkg.*" (a whole package / C# namespace), "static pkg.Type.member"
    symbols: list[Symbol]
    calls: list[CallSite]
