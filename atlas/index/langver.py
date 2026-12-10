"""Languages and language versions: names, parsing, detection and "version distance".

Every indexed release of a library records the language it is written in (on the library) and the language version
it targets (on the release), e.g. demolib 1.1.0 = java 8. A query can name the language and version the caller
builds against (`language='java', language_version='11'`). Then:
  - the language is a hard filter: a Java query never sees C# entries;
  - for a library given without a version (or no scope at all), the release whose language version is closest to the
    target WITHOUT being newer is used (ties: the newest release); only if every release needs a newer language is
    the nearest newer one used, and its results are flagged;
  - results are ranked by version distance as a prior: an entry built for the target version counts in full, older
    ones a little less, and entries that need a newer language than the target count far less and carry
    `requires_newer_language`.
Which languages can be indexed is up to codeatlas/extractors.py; everything here is language-neutral except the
version detection at the end (Java: build files and syntax; C#: .csproj).
"""
from __future__ import annotations

import re
from pathlib import Path

ALIASES = {"c#": "csharp", "cs": "csharp", "c-sharp": "csharp", "c sharp": "csharp", "kt": "kotlin", "kts": "kotlin",
           "js": "javascript", "ts": "typescript", "py": "python", "c++": "cpp", "golang": "go"}
DISPLAY = {"java": "Java", "csharp": "C#", "kotlin": "Kotlin", "javascript": "JavaScript", "typescript": "TypeScript",
           "python": "Python", "cpp": "C++", "go": "Go", "scala": "Scala"}

# Ranking prior (see the module doc). Distance is measured in language versions, e.g. Java 8 -> 21 = 13.
# Search fuses its rankings as sum(w / (60 + rank)) (codeatlas/search.py), so scores sit close together: an entry
# ranked first scores 1/60 per ranker, one ranked 20th 1/79. A factor f therefore moves an entry about 60/f - 60
# places, and a factor of 0.18 (the old Java 21-for-11 value) moved a top answer below 40 unrelated ones. Every factor
# is kept at or above 60 / (60 + MAX_RANK_SHIFT), so the prior reorders comparable matches and never more.
MAX_RANK_SHIFT = 20                          # places a top-ranked entry can lose to the prior, at most
FLOOR = 60 / (60 + MAX_RANK_SHIFT)           # 0.75
OLDER_PER_VERSION = 0.01   # an entry for an older language version: 1 / (1 + 0.01 * distance) ...
OLDER_FLOOR = 0.9          # ... but at least 0.9 (Java 8 vs 21: 0.9): it is usable, so only a mild preference
NEWER_FACTOR = 0.8         # an entry that needs a newer language: 0.8 / (1 + 0.01 * distance), at least FLOOR
                           # (Java 21 for an 11 target: 0.75): below comparable usable answers, flagged, still found

def norm_language(lang: str | None) -> str | None:
    """'C#' -> 'csharp', 'Java' -> 'java'; None/'' -> None."""
    if not lang or not str(lang).strip():
        return None
    s = str(lang).strip().lower()
    return ALIASES.get(s, s)


def display(lang: str | None, version: str | None = None) -> str:
    name = DISPLAY.get(lang or "", lang or "?")
    return f"{name} {version}" if version else name


def parse_version(lang: str | None, v) -> float | None:
    """'1.8' / '8' / 'JavaVersion.VERSION_1_8' / 17 -> 8.0 / 8.0 / 8.0 / 17.0 for Java; '7.3' -> 7.3 for C#.
    None if there is no number in it."""
    if v is None:
        return None
    s = str(v).strip()
    m = re.search(r"(\d+)(?:[._](\d+))?", s)
    if not m:
        return None
    major, minor = int(m.group(1)), int(m.group(2) or 0)
    if norm_language(lang) in (None, "java", "kotlin", "scala") and major == 1 and minor:
        return float(minor)        # Java's old '1.8' naming
    if norm_language(lang) in (None, "java"):
        return float(major)        # '17.0.2' is Java 17
    return major + (minor / 10 if minor < 10 else minor / 100)


def canonical(lang: str | None, v) -> str | None:
    """The stored form: '1.8' -> '8' for Java, '7.3' stays '7.3'."""
    p = parse_version(lang, v)
    if p is None:
        return None
    return str(int(p)) if p == int(p) else str(p)


def distance(target: float | None, lib: float | None) -> float | None:
    """target - lib: >= 0 means the library is built for the target or an older version, < 0 that it needs a newer
    language. None if either is unknown."""
    if target is None or lib is None:
        return None
    return round(target - lib, 3)


def rank_factor(target: float | None, lib: float | None) -> float:
    d = distance(target, lib)
    if d is None:
        return 1.0
    if d >= 0:
        return max(OLDER_FLOOR, 1.0 / (1.0 + OLDER_PER_VERSION * d))
    return max(FLOOR, NEWER_FACTOR / (1.0 + OLDER_PER_VERSION * -d))


def pick_release(rows: list, lang: str | None, target: float | None, key):
    """The release of one library to use for a target language version. rows: version rows (with 'language_version'),
    `key` sorts them by release (oldest first). Without a target: the newest release."""
    rows = sorted(rows, key=key)
    if target is None or not rows:
        return rows[-1] if rows else None
    lv = {id(r): parse_version(lang, r["language_version"]) for r in rows}
    fits = [r for r in rows if lv[id(r)] is not None and lv[id(r)] <= target]
    if fits:   # closest version that the target can use; among equals the newest release
        best = max(lv[id(r)] for r in fits)
        return [r for r in fits if lv[id(r)] == best][-1]
    unknown = [r for r in rows if lv[id(r)] is None]
    if unknown:
        return unknown[-1]
    best = min(lv[id(r)] for r in rows)   # all need a newer language: the nearest one
    return [r for r in rows if lv[id(r)] == best][-1]


# ------------------------------------------------------------------ detection (Java)
_GRADLE = [
    r"languageVersion\s*(?:=|\.set\()\s*JavaLanguageVersion\.of\(\s*['\"]?(\d+)",
    r"(?:options\.)?release\s*(?:=|\.set\()\s*['\"]?(\d+)",
    r"sourceCompatibility\s*=\s*(?:JavaVersion\.VERSION_)?['\"]?([\d._]+)",
    r"targetCompatibility\s*=\s*(?:JavaVersion\.VERSION_)?['\"]?([\d._]+)",
    r"jvmToolchain\(\s*(\d+)",
]
_MAVEN = [
    r"<maven\.compiler\.release>\s*([\d.]+)",
    r"<release>\s*([\d.]+)\s*</release>",
    r"<maven\.compiler\.source>\s*([\d.]+)",
    r"<source>\s*([\d.]+)\s*</source>",
    r"<java\.version>\s*([\d.]+)",
]


def detect_from_build(root: str | Path, levels: int = 4) -> tuple[str, str] | None:
    """Java version declared in the nearest Gradle or Maven build file at or above a source root:
    (version, 'build.gradle') etc. None if none says."""
    p = Path(root).resolve()
    for d in [p] + list(p.parents)[:levels]:
        for name, pats in (("build.gradle", _GRADLE), ("build.gradle.kts", _GRADLE), ("pom.xml", _MAVEN)):
            f = d / name
            if not f.is_file():
                continue
            text = f.read_text(encoding="utf-8", errors="replace")
            text = re.sub(r"(?m)//.*$", "", text)
            for pat in pats:
                for m in re.finditer(pat, text):
                    v = parse_version("java", m.group(1))
                    if v is not None and 5 <= v <= 40:   # not e.g. a 'release = "1.0.3"' of something else
                        return canonical("java", m.group(1)), name
    return None


def _java_feature_level(node, src: bytes) -> int:
    t = node.type
    if t == "record_pattern" or t == "guard":
        return 21
    if t in ("type_pattern", "pattern") and node.parent is not None and node.parent.type == "switch_label":
        return 21
    if t in ("sealed", "non-sealed", "permits"):
        return 17
    if t == "record_declaration":
        return 16
    if t == "instanceof_expression" and (node.child_by_field_name("name") is not None
                                         or any(c.type in ("type_pattern", "record_pattern") for c in node.children)):
        return 16
    if t == "multiline_string_fragment" or (t == "string_literal" and src[node.start_byte:node.start_byte + 3] == b'"""'):
        return 15
    if t in ("switch_rule", "yield_statement"):
        return 14
    if t == "local_variable_declaration":
        ty = node.child_by_field_name("type")
        if ty is not None and src[ty.start_byte:ty.end_byte] == b"var":
            return 10
    if t == "module_declaration":
        return 9
    if t in ("lambda_expression", "method_reference"):
        return 8
    return 0


def detect_from_syntax(sources: dict[str, str]) -> tuple[str, str] | None:
    """The lowest Java version the code can be compiled with, judged by the newest syntax it uses (lambdas 8,
    `var` 10, switch rules 14, text blocks 15, records 16, sealed 17, record/switch patterns 21). A lower bound:
    code that uses none of it reports 8 only if it has lambdas, else None."""
    from .extract_java import _PARSER
    level = 0
    for text in sources.values():
        src = text.encode("utf-8")
        stack = [_PARSER.parse(src).root_node]
        while stack and level < 21:
            n = stack.pop()
            level = max(level, _java_feature_level(n, src))
            stack.extend(n.children)
    return (str(level), "syntax") if level else None


def detect(language: str, root: str | Path | None, sources: dict[str, str]) -> tuple[str | None, str | None]:
    """(language version, where it came from) for a source tree: its build file, else the syntax it uses."""
    lang = norm_language(language)
    if lang == "csharp":
        from .extract_csharp import detect_from_build as detect_csharp
        found = detect_csharp(root) if root else None
        return found if found else (None, None)
    if lang != "java":
        return None, None
    found = (detect_from_build(root) if root else None) or detect_from_syntax(sources)
    return found if found else (None, None)
