#!/usr/bin/env python3
"""CodeAtlas editor hook for Claude Code (PostToolUse on Write|Edit|MultiEdit). Standard library only.

Sends the file the agent just wrote to the CodeAtlas server, which indexes it into your private working copy of the
project and checks its calls against the project's libraries. The server's answer is printed as the hook's output.

Environment (set in your own shell, never in a file that is committed):
  CODEATLAS_HOOK_URL   https://<server>/hook/v1/p/<project slug>/file   (shown on the project page)
  CODEATLAS_TOKEN      a connection credential of that project

Register in .claude/settings.json:
  {"hooks": {"PostToolUse": [{"matcher": "Write|Edit|MultiEdit",
     "hooks": [{"type": "command", "command": "python .claude/codeatlas_hook.py"}]}]}}

The hook never blocks your work on its own failure: any error ends silently with exit code 0.
"""
import json
import os
import sys
import urllib.parse
import urllib.request

EXTENSIONS = (".java", ".cs")
MAX_BYTES = 2 * 1024 * 1024


def main() -> int:
    url, token = os.environ.get("CODEATLAS_HOOK_URL", ""), os.environ.get("CODEATLAS_TOKEN", "")
    if not url.startswith("https://") and not url.startswith("http://localhost"):
        return 0
    if not token:
        return 0
    try:
        event = json.load(sys.stdin)
        path = (event.get("tool_input") or {}).get("file_path") or ""
        if not path.lower().endswith(EXTENSIONS):
            return 0
        root = event.get("cwd") or os.getcwd()
        rel = os.path.relpath(os.path.abspath(path), root).replace(os.sep, "/")
        if rel.startswith(".."):
            return 0
        query = {"path": rel}
        body = b""
        if os.path.isfile(path):
            if os.path.getsize(path) > MAX_BYTES:
                return 0
            with open(path, "rb") as f:
                body = f.read()
        else:
            query["deleted"] = "1"
        req = urllib.request.Request(url + "?" + urllib.parse.urlencode(query), data=body, method="POST", headers={
            "Authorization": "Bearer " + token, "Content-Type": "text/plain; charset=utf-8"})
        with urllib.request.urlopen(req, timeout=20) as r:
            out = json.loads(r.read().decode("utf-8") or "{}")
        if out:
            print(json.dumps(out))
    except Exception:
        return 0
    return 0


if __name__ == "__main__":
    sys.exit(main())
