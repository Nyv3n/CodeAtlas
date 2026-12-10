"""Deployment configuration (contracts/configuration.md).

Everything comes from environment variables; `<NAME>_FILE` reads the value from a file. `load()` refuses to return a
configuration that would be insecure on an exposed port and names the offending variable.
"""
from __future__ import annotations

import base64
import os
from dataclasses import dataclass, field
from pathlib import Path
from urllib.parse import urlsplit

LOCAL_HOSTS = {"localhost", "127.0.0.1", "::1"}
# sha256 of the embedding model the thresholds were calibrated with (requirements/MANIFEST.md)
MODEL_SHA256 = "51f1bd0addd6e859e42c2c8021a5e5461385bb676a649f4b269aa445449f2431"


class ConfigError(ValueError):
    """A setting is missing or insecure. The message names the variable."""


@dataclass(frozen=True)
class Limits:
    archive_mb: int = 200
    archive_files: int = 20_000
    file_mb: int = 2
    batch_mb: int = 5
    rpm: int = 300
    login_rpm: int = 10


@dataclass(frozen=True)
class Settings:
    public_url: str
    google_client_id: str
    google_client_secret: str
    secret_key: bytes
    admin_emails: tuple[str, ...]
    data_dir: Path = Path("/data")
    model_dir: Path = Path("/models")
    tls_cert_file: str | None = None
    tls_key_file: str | None = None
    trusted_proxies: tuple[str, ...] = ()
    listen_host: str = "0.0.0.0"
    listen_port: int = 8443
    limits: Limits = field(default_factory=Limits)
    retention_requests_days: int = 90
    retention_audit_days: int = 365
    log_level: str = "INFO"
    strict_google_emails: bool = False
    google_discovery_url: str = "https://accounts.google.com/.well-known/openid-configuration"
    jobs_inline: bool = False       # tests: run indexing jobs in-process
    fake_embedder: bool = False     # tests: deterministic embedder, no model file

    @property
    def host(self) -> str:
        return urlsplit(self.public_url).hostname or ""

    @property
    def netloc(self) -> str:
        return urlsplit(self.public_url).netloc

    @property
    def is_local(self) -> bool:
        return self.host in LOCAL_HOSTS

    @property
    def db_path(self) -> Path:
        return self.data_dir / "atlas.db"

    def url(self, path: str) -> str:
        return self.public_url + path


def _get(env: dict, name: str) -> str | None:
    """Value of NAME, or the content of the file named by NAME_FILE."""
    f = env.get(name + "_FILE")
    if f:
        try:
            return Path(f).read_text(encoding="utf-8").strip()
        except OSError as e:
            raise ConfigError(f"{name}_FILE: cannot read {f}: {e.strerror}") from None
    v = env.get(name)
    return v.strip() if v is not None and v.strip() else None


def _int(env: dict, name: str, default: int, lo: int = 1) -> int:
    v = env.get(name)
    if v is None or not v.strip():
        return default
    try:
        n = int(v)
    except ValueError:
        raise ConfigError(f"{name}: not a number: {v!r}") from None
    if n < lo:
        raise ConfigError(f"{name}: must be at least {lo}")
    return n


def load(env: dict | None = None) -> Settings:
    env = dict(os.environ if env is None else env)

    public_url = (_get(env, "ATLAS_PUBLIC_URL") or "").rstrip("/")
    if not public_url:
        raise ConfigError("ATLAS_PUBLIC_URL is required, e.g. https://atlas.example.org")
    u = urlsplit(public_url)
    if u.scheme not in ("http", "https") or not u.hostname or u.path not in ("", "/") or u.query or u.fragment:
        raise ConfigError("ATLAS_PUBLIC_URL must be an origin like https://atlas.example.org (no path or query)")
    local = u.hostname in LOCAL_HOSTS
    if u.scheme != "https" and not local:
        raise ConfigError("ATLAS_PUBLIC_URL must use https (plain http is only accepted for localhost)")

    client_id = _get(env, "ATLAS_GOOGLE_CLIENT_ID")
    if not client_id:
        raise ConfigError("ATLAS_GOOGLE_CLIENT_ID is required")
    client_secret = _get(env, "ATLAS_GOOGLE_CLIENT_SECRET")
    if not client_secret:
        raise ConfigError("ATLAS_GOOGLE_CLIENT_SECRET (or ATLAS_GOOGLE_CLIENT_SECRET_FILE) is required")

    raw_key = _get(env, "ATLAS_SECRET_KEY")
    if not raw_key:
        raise ConfigError("ATLAS_SECRET_KEY (or ATLAS_SECRET_KEY_FILE) is required: 32 random bytes, base64")
    try:
        key = base64.b64decode(raw_key + "=" * (-len(raw_key) % 4), altchars=b"-_", validate=True)
    except Exception:
        raise ConfigError("ATLAS_SECRET_KEY must be base64") from None
    if len(key) < 32:
        raise ConfigError("ATLAS_SECRET_KEY must decode to at least 32 bytes")

    admins = tuple(dict.fromkeys(e.strip().lower() for e in (_get(env, "ATLAS_ADMIN_EMAILS") or "").split(",")
                                 if e.strip()))
    if not admins:
        raise ConfigError("ATLAS_ADMIN_EMAILS is required: at least one administrator email")
    for e in admins:
        if e.count("@") != 1 or " " in e:
            raise ConfigError(f"ATLAS_ADMIN_EMAILS: not an email address: {e!r}")

    cert, keyf = _get(env, "ATLAS_TLS_CERT_FILE"), _get(env, "ATLAS_TLS_KEY_FILE")
    proxies = tuple(p.strip() for p in (_get(env, "ATLAS_TRUSTED_PROXIES") or "").split(",") if p.strip())
    if bool(cert) != bool(keyf):
        raise ConfigError("ATLAS_TLS_CERT_FILE and ATLAS_TLS_KEY_FILE must be set together")
    if cert and proxies:
        raise ConfigError("set either ATLAS_TLS_CERT_FILE/ATLAS_TLS_KEY_FILE or ATLAS_TRUSTED_PROXIES, not both")
    if not cert and not proxies and not local:
        raise ConfigError("no TLS configured: set ATLAS_TLS_CERT_FILE and ATLAS_TLS_KEY_FILE, "
                          "or ATLAS_TRUSTED_PROXIES when a reverse proxy terminates HTTPS")
    for f, n in ((cert, "ATLAS_TLS_CERT_FILE"), (keyf, "ATLAS_TLS_KEY_FILE")):
        if f and not Path(f).is_file():
            raise ConfigError(f"{n}: no such file: {f}")
    if "*" in proxies:
        raise ConfigError("ATLAS_TRUSTED_PROXIES: list the proxy's addresses; '*' would trust every client")

    listen = _get(env, "ATLAS_LISTEN") or "0.0.0.0:8443"
    host, _, port = listen.rpartition(":")
    if not host or not port.isdigit():
        raise ConfigError("ATLAS_LISTEN must be host:port")

    limits = Limits(archive_mb=_int(env, "ATLAS_LIMIT_ARCHIVE_MB", 200),
                    archive_files=_int(env, "ATLAS_LIMIT_ARCHIVE_FILES", 20_000),
                    file_mb=_int(env, "ATLAS_LIMIT_FILE_MB", 2), batch_mb=_int(env, "ATLAS_LIMIT_BATCH_MB", 5),
                    rpm=_int(env, "ATLAS_LIMIT_RPM", 300), login_rpm=_int(env, "ATLAS_LIMIT_LOGIN_RPM", 10))
    level = (_get(env, "ATLAS_LOG_LEVEL") or "INFO").upper()
    if level not in ("DEBUG", "INFO", "WARNING", "ERROR"):
        raise ConfigError("ATLAS_LOG_LEVEL must be DEBUG, INFO, WARNING or ERROR")
    return Settings(
        public_url=public_url, google_client_id=client_id, google_client_secret=client_secret, secret_key=key,
        admin_emails=admins, data_dir=Path(_get(env, "ATLAS_DATA_DIR") or "/data"),
        model_dir=Path(_get(env, "ATLAS_MODEL_DIR") or "/models"), tls_cert_file=cert, tls_key_file=keyf,
        trusted_proxies=proxies, listen_host=host.strip("[]"), listen_port=int(port), limits=limits,
        retention_requests_days=_int(env, "ATLAS_RETENTION_REQUESTS_DAYS", 90),
        retention_audit_days=_int(env, "ATLAS_RETENTION_AUDIT_DAYS", 365), log_level=level,
        strict_google_emails=(_get(env, "ATLAS_STRICT_GOOGLE_EMAILS") or "").lower() in ("1", "true", "yes"),
    )
