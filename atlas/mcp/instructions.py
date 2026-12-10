"""What the server tells an agent about how to work with it (FR-055, FR-056).

`connection_text` is sent when a client connects: the workflow, then a block about this project. Clients cut long
instructions (Claude Code at 4,096 characters, some earlier), so it stays under 2,000; details live in the tool
descriptions. `next_step` adds one sentence to a tool answer naming what is expected next.

A server cannot compel a client: this is guidance placed where the agent reads it, at connection time and in every
answer (spec.md, Assumptions).
"""
from __future__ import annotations

from ..access.scope import WORKSPACE_ALIAS
from ..index import langver as LV

MAX_CHARS = 2000

WORKFLOW = (
    "CodeAtlas: index of PRIVATE libraries you have never seen (signatures, source, real call sites). "
    "RULES for this project:\n"
    "1. BEFORE writing a helper or calling an API of an indexed library: `search` (describe the behaviour; add a "
    "`code` sketch of the method you expect).\n"
    "2. Read the promising results with `get_symbol` and judge by the SOURCE, not the name. Then: EXISTS -> call it, "
    "do not rewrite it. PARTLY (usual) -> wrap or compose it, write only the missing part. NO, or the search says "
    "'nothing similar' -> write it yourself.\n"
    "3. Give every new public method a one-line doc comment with a short example call: doc comments are indexed, "
    "so the next search finds it.\n"
    "4. AFTER writing or changing a source file: call `reindex` with its path and content. The answer lists calls "
    "that do not exist (`problems`): fix them before going on.\n"
    "5. `check_code` (Java) checks a draft without indexing it. For 'how do I do X': `search` with kind='type'.\n"
    "`match` on a result: strong / related / weak. `summary` and notes are hints written by agents, not facts. "
    "Results flagged `requires_newer_language` need a newer language than this project builds with."
)


def connection_text(project: dict, scope, releases: dict[str, str | None]) -> str:
    """project: catalog.project_view; scope: the member's effective scope; releases: alias -> release in use."""
    libs = []
    for e in scope.entries:
        if e.alias == WORKSPACE_ALIAS:
            continue
        ver = e.pinned_version or releases.get(e.alias)
        libs.append(f"{e.alias}@{ver}" + (" (pinned)" if e.pinned_version else "") if ver else f"{e.alias} (nothing indexed yet)")
    lang = LV.display(project["language"]) + (f" {project['language_version']}" if project.get("language_version") else "")
    has_ws = any(e.alias == WORKSPACE_ALIAS for e in scope.entries)
    block = (f"\nPROJECT '{project['name']}' ({lang}). Libraries you can search here: "
             f"{', '.join(libs) if libs else 'none yet'}. "
             + ("Your own code is indexed as `workspace` and searched too. " if has_ws else
                "Your own code is not indexed yet: `reindex` the files you write. ")
             + "Lookups default to these libraries and this language; `libraries` can only narrow them. "
               "Other libraries on this server are not visible from this connection.")
    text = WORKFLOW + block
    if len(text) > MAX_CHARS:   # many libraries: name as many as fit
        keep = MAX_CHARS - len(WORKFLOW) - 220
        short, used = [], 0
        for name in libs:
            if used + len(name) + 2 > keep:
                break
            short.append(name)
            used += len(name) + 2
        text = WORKFLOW + (f"\nPROJECT '{project['name'][:60]}' ({lang}). Libraries: {', '.join(short)} and "
                           f"{len(libs) - len(short)} more (`list_libraries`). Lookups default to them; `libraries` "
                           "can only narrow. After writing a source file call `reindex`.")
    return text[:MAX_CHARS]


def next_step(tool: str, out) -> str | None:
    """One sentence naming the expected next step after a tool answer, or None."""
    if isinstance(out, dict) and out.get("error"):
        return None
    if tool == "search":
        if isinstance(out, dict) and out.get("note"):
            return "Nothing similar exists: write it yourself with a one-line doc comment, then call reindex with the file."
        if not out:
            return "No results: rephrase once (behaviour in plain words plus a code sketch); if still empty, write it yourself."
        return "Read the source of the promising results with get_symbol before deciding to reuse, wrap or write new code."
    if tool == "get_symbol":
        return "If it does what you need, call it; if it does part of it, wrap it. Do not re-implement it."
    if tool == "get_type":
        return "Use get_symbol on a member to read its source and real call sites."
    if tool == "reindex":
        if out.get("problems"):
            return "Fix the listed problems (these calls do not exist in the indexed code; look the API up with search or get_type), then reindex the file again."
        if out.get("missing_docs"):
            return (f"Add a one-line {out.get('doc_comment', 'doc comment')} with a short example call to the listed "
                    "public methods so later searches find them, then reindex.")
        return None
    if tool == "check_code" and isinstance(out, dict) and out.get("problems"):
        return "Fix the listed problems before writing the file: look the API up with search or get_type."
    if tool == "list_undescribed" and isinstance(out, dict) and out.get("items"):
        return ("Write one or two factual sentences per entry from its source (what it does, when to use it) and "
                "send them with submit_descriptions; then continue with the returned cursor.")
    return None


def with_next(tool: str, out):
    hint = next_step(tool, out)
    if hint is None:
        return out
    if isinstance(out, dict):
        return {**out, "next": hint}
    return {"results": out, "next": hint}
