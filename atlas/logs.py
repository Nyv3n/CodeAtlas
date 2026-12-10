"""Structured logs on stdout: one JSON object per line, with secrets removed before anything is written.

The service's secrets all carry the `cat_` prefix (security/tokens.py); Google's codes and tokens, bearer headers
and cookies are matched by shape. Redaction is applied to the final text of every record, whichever library
produced it.
"""
from __future__ import annotations

import json
import logging
import re
import sys
import time

_PATTERNS = [
    (re.compile(r"cat_[a-z]_[A-Za-z0-9_-]{20,}"), "cat_***"),
    (re.compile(r"(?i)(bearer|token|basic)\s+[A-Za-z0-9._~+/=-]{8,}"), r"\1 ***"),
    (re.compile(r"(?i)((?:code|state|token|client_secret|id_token|access_token|refresh_token|device_code|code_verifier|"
                r"txn|password|secret)=)[^&\s\"']+"), r"\1***"),
    (re.compile(r"eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]*"), "jwt.***"),
    (re.compile(r"(?i)(__Host-atlas_[a-z]+=)[^;\s]+"), r"\1***"),
]


def redact(text: str) -> str:
    for pattern, repl in _PATTERNS:
        text = pattern.sub(repl, text)
    return text


class JsonFormatter(logging.Formatter):
    def format(self, record: logging.LogRecord) -> str:
        out = {"ts": time.strftime("%Y-%m-%dT%H:%M:%S", time.gmtime(record.created)) + f".{int(record.msecs):03d}Z",
               "level": record.levelname, "logger": record.name, "msg": redact(record.getMessage())}
        if record.exc_info:
            out["exc"] = redact(self.formatException(record.exc_info))[-4000:]
        return json.dumps(out, ensure_ascii=False)


def setup(level: str = "INFO", stream=None) -> logging.Handler:
    """Route every logger (ours, uvicorn's, the MCP SDK's, the HTTP client's) through the redacting JSON formatter."""
    handler = logging.StreamHandler(stream or sys.stdout)
    handler.setFormatter(JsonFormatter())
    root = logging.getLogger()
    root.handlers[:] = [handler]
    root.setLevel(level)
    for name in ("uvicorn", "uvicorn.error", "uvicorn.access", "mcp", "httpx2", "httpx", "httpcore2"):
        lg = logging.getLogger(name)
        lg.handlers[:] = []
        lg.propagate = True
    # request lines of the outbound HTTP client carry full URLs: keep them out unless debugging
    for name in ("httpx2", "httpx", "httpcore2"):
        logging.getLogger(name).setLevel(max(logging.WARNING, root.level))
    return handler
