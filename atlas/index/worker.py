"""Worker process for one indexing job: `python -m atlas.index.worker <job id>`.

Reads the same environment as the server, opens its own database connection and embedder, runs the job and exits.
"""
from __future__ import annotations

import sys
from urllib.parse import urlsplit


def main(argv: list[str]) -> int:
    from .. import config
    from ..db.core import Database
    from ..security.egress import GOOGLE_HOSTS, Egress
    from ..security.tokens import Vault
    from .embed import Embedder
    from .jobs import run_job
    from .store import Store
    settings = config.load()
    db = Database(settings.db_path)
    try:
        store = Store(db, Embedder(settings.model_dir, config.MODEL_SHA256))
        egress = Egress(db, set(GOOGLE_HOSTS) | {urlsplit(settings.google_discovery_url).hostname or ""})
        run_job(db, store, settings, int(argv[0]), egress, Vault(settings.secret_key))
    finally:
        db.close()
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
