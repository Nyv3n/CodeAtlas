"""Registry of language extractors: one entry per language CodeAtlas can index.

An extractor turns source files into the shared facts of codeatlas/model.py. Everything downstream (storage,
versioning, search, ranking, notes, descriptions, the request log) works on those facts and does not care which
language they came from. To add a language, write a module like extract_csharp.py with

    EXTENSIONS                      file suffixes, e.g. (".cs",)
    parse_source(src: bytes, rel)   -> FileFacts
    deprecation(sym, lines)         -> None, or "" / the reason when the symbol itself is marked deprecated
    sketch_methods(code: str)       -> the methods of a guessed code sketch (search's `code` parameter)
    detect_from_build(root)         -> (language version, file it came from) or None   (optional)

and register it below. `check_code` (codeatlas/api.py) is Java only so far: it needs the language's name resolution
rules, so other languages get `checked: false` instead of a verdict.
"""
from __future__ import annotations

import importlib
from dataclasses import dataclass
from functools import cache

from . import langver as LV


@dataclass(frozen=True)
class Extractor:
    language: str           # normalised name (langver.norm_language)
    module: str             # codeatlas.<module>
    doc_comment: str        # what the language calls a documentation comment, for messages to the agent
    doc_example: str        # how a one-line one looks, for the hook's reminder
    checks: bool            # check_code supports it

    @property
    def mod(self):
        return _load(self.module)

    @property
    def extensions(self) -> tuple[str, ...]:
        return self.mod.EXTENSIONS

    def parse_source(self, src: bytes, rel: str):
        return self.mod.parse_source(src, rel)

    def deprecation(self, sym, lines: list[str]) -> str | None:
        return self.mod.deprecation(sym, lines)

    def sketch_methods(self, code: str) -> list:
        return self.mod.sketch_methods(code)

    def handles(self, path) -> bool:
        return str(path).lower().endswith(self.extensions)


@cache
def _load(module: str):
    return importlib.import_module(f"atlas.index.{module}")


REGISTRY: dict[str, Extractor] = {
    "java": Extractor("java", "extract_java", "Javadoc",
                      '/** Formats ticks as mm:ss. {@code formatTicks(1200) -> "01:00"} */', checks=True),
    "csharp": Extractor("csharp", "extract_csharp", "XML doc comment",
                        '/// <summary>Formats ticks as mm:ss, e.g. FormatTicks(1200) -> "01:00".</summary>',
                        checks=False),
}


def supported() -> list[str]:
    return sorted(REGISTRY)


def get(language: str | None) -> Extractor:
    """The extractor for a language (any spelling langver knows: 'C#', 'cs', 'Java'). ValueError if there is none."""
    lang = LV.norm_language(language) or "java"
    ext = REGISTRY.get(lang)
    if ext is None:
        raise ValueError(f"no extractor for {LV.display(lang)} yet "
                         f"(supported: {', '.join(LV.display(x) for x in supported())})")
    return ext


def for_path(path) -> Extractor | None:
    """The extractor whose file suffix the path has, if any."""
    return next((e for e in REGISTRY.values() if e.handles(path)), None)
