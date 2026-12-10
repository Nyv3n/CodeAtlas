"""Operator commands (contracts/configuration.md): python -m atlas serve | backup | restore | import-poc | check-config"""
from __future__ import annotations

import argparse
import sys
from pathlib import Path

from . import config


def _settings() -> config.Settings:
    try:
        return config.load()
    except config.ConfigError as e:
        sys.exit(f"configuration error: {e}")


def check_model(settings) -> None:
    from .index.embed import Embedder
    Embedder(settings.model_dir, config.MODEL_SHA256).embed(["check"])


def cmd_serve(args) -> int:
    import uvicorn

    from . import logs
    from .app import create_app
    from .db.core import tune_sqlite
    settings = _settings()
    logs.setup(settings.log_level)
    if not tune_sqlite():   # before the first connection
        import logging
        logging.getLogger("atlas").warning("SQLite memory statistics could not be turned off: "
                                           "concurrent keyword searches will be slower")
    app = create_app(settings)
    uvicorn.run(app, host=settings.listen_host, port=settings.listen_port, log_config=None, access_log=False,
                server_header=False, date_header=True, proxy_headers=False,
                ssl_certfile=settings.tls_cert_file, ssl_keyfile=settings.tls_key_file,
                timeout_keep_alive=15, limit_concurrency=200)
    return 0


def cmd_check_config(args) -> int:
    settings = _settings()
    try:
        check_model(settings)
    except Exception as e:
        sys.exit(f"model error: {e}")
    settings.data_dir.mkdir(parents=True, exist_ok=True)
    probe = settings.data_dir / ".write-test"
    try:
        probe.write_text("ok")
        probe.unlink()
    except OSError as e:
        sys.exit(f"data directory {settings.data_dir} is not writable: {e.strerror}")
    print(f"configuration ok: {settings.public_url}, administrators: {', '.join(settings.admin_emails)}, "
          f"{'built-in TLS' if settings.tls_cert_file else 'behind a proxy' if settings.trusted_proxies else 'local, no TLS'}")
    return 0


def cmd_health(args) -> int:
    """Container health probe: asks the local listener for /healthz. Over built-in TLS the certificate is not
    verified, because the probe talks to the loopback address, not to the public name."""
    import ssl
    import urllib.request
    settings = _settings()
    scheme = "https" if settings.tls_cert_file else "http"
    ctx = ssl._create_unverified_context() if scheme == "https" else None
    try:
        with urllib.request.urlopen(f"{scheme}://127.0.0.1:{settings.listen_port}/healthz", timeout=4, context=ctx) as r:
            return 0 if r.status == 200 else 1
    except Exception:
        return 1


def cmd_backup(args) -> int:
    from .db.core import Database
    settings = _settings()
    target = Path(args.file)
    if target.exists():
        sys.exit(f"{target} exists already")
    db = Database(settings.db_path)
    try:
        db.backup(target)
    finally:
        db.close()
    print(f"backup written: {target} ({target.stat().st_size} bytes)")
    return 0


def cmd_restore(args) -> int:
    import sqlite3

    from .db.core import Database
    settings = _settings()
    source = Path(args.file)
    if not source.is_file():
        sys.exit(f"no such file: {source}")
    if settings.db_path.exists():
        sys.exit(f"{settings.db_path} exists: restore only into an empty data directory")
    try:
        src = sqlite3.connect(f"{source.resolve().as_uri()}?mode=ro", uri=True)
        if src.execute("PRAGMA integrity_check").fetchone()[0] != "ok" or not src.execute(
                "SELECT 1 FROM sqlite_master WHERE name='schema_migrations'").fetchone():
            sys.exit("not a CodeAtlas backup")
    except sqlite3.Error:
        sys.exit("not a CodeAtlas backup")
    settings.data_dir.mkdir(parents=True, exist_ok=True)
    dst = sqlite3.connect(str(settings.db_path))
    try:
        src.backup(dst)
    finally:
        dst.close()
        src.close()
    Database(settings.db_path).close()   # applies migrations a newer version may bring
    print(f"restored into {settings.db_path}")
    return 0


def cmd_import_poc(args) -> int:
    from .auth import members
    from .db.core import Database
    from .index.embed import Embedder
    from .index.importer import import_poc
    from .index.store import Store
    settings = _settings()
    db = Database(settings.db_path)
    try:
        owner = members.by_email(db, args.owner)
        if owner is None:
            sys.exit(f"{args.owner} has not signed in yet: the owner of imported libraries must be a member")
        counts = import_poc(db, Store(db, Embedder(settings.model_dir, config.MODEL_SHA256)), args.file, owner.id,
                            progress=lambda text: print(text, flush=True))
    except ValueError as e:
        sys.exit(str(e))
    finally:
        db.close()
    print(counts)
    return 0


def main(argv=None) -> int:
    ap = argparse.ArgumentParser(prog="atlas", description="CodeAtlas service")
    sub = ap.add_subparsers(dest="command", required=True)
    sub.add_parser("serve", help="start the service").set_defaults(fn=cmd_serve)
    sub.add_parser("check-config", help="validate configuration and model files").set_defaults(fn=cmd_check_config)
    sub.add_parser("health", help="probe the running service (container healthcheck)").set_defaults(fn=cmd_health)
    p = sub.add_parser("backup", help="write a consistent snapshot of the whole state")
    p.add_argument("file")
    p.set_defaults(fn=cmd_backup)
    p = sub.add_parser("restore", help="restore a snapshot into an empty data directory")
    p.add_argument("file")
    p.set_defaults(fn=cmd_restore)
    p = sub.add_parser("import-poc", help="import a proof-of-concept index")
    p.add_argument("file")
    p.add_argument("--owner", required=True, help="email of the member who will own the imported libraries")
    p.set_defaults(fn=cmd_import_poc)
    args = ap.parse_args(argv)
    return args.fn(args)


if __name__ == "__main__":
    sys.exit(main())
