"""Secrets the service issues: generation, hashing, comparison, and encryption of stored Git access tokens.

Issued secrets are 256 bits of randomness, so a plain SHA-256 is a safe stored form (no password stretching needed):
the database never holds anything that can be turned back into a credential.
"""
from __future__ import annotations

import base64
import hashlib
import hmac
import secrets

from cryptography.fernet import Fernet, InvalidToken

# a prefix per kind makes a leaked secret recognisable (and greppable) without revealing anything
PREFIX = {"access": "cat_a_", "refresh": "cat_r_", "connection": "cat_c_", "indexing": "cat_i_",
          "session": "cat_s_", "code": "cat_o_", "device": "cat_d_", "txn": "cat_t_", "client": "cat_k_"}


def new_secret(kind: str) -> str:
    return PREFIX[kind] + secrets.token_urlsafe(32)


def hash_secret(secret: str) -> str:
    return hashlib.sha256(secret.encode("utf-8")).hexdigest()


def equal(a: str, b: str) -> bool:
    return hmac.compare_digest(a.encode("utf-8"), b.encode("utf-8"))


def user_code() -> str:
    """Eight characters a person can read off a terminal and type: no vowels (no words), no look-alikes."""
    alphabet = "BCDFGHJKLMNPQRSTVWXZ23456789"
    raw = "".join(secrets.choice(alphabet) for _ in range(8))
    return raw[:4] + "-" + raw[4:]


class Vault:
    """Encrypts values at rest with a key derived from ATLAS_SECRET_KEY (Fernet: AES-128-CBC + HMAC-SHA256)."""

    def __init__(self, secret_key: bytes):
        derived = hashlib.sha256(b"atlas/vault/v1\0" + secret_key).digest()
        self._fernet = Fernet(base64.urlsafe_b64encode(derived))

    def encrypt(self, value: str) -> str:
        return self._fernet.encrypt(value.encode("utf-8")).decode("ascii")

    def decrypt(self, token: str) -> str:
        try:
            return self._fernet.decrypt(token.encode("ascii")).decode("utf-8")
        except InvalidToken:
            raise ValueError("stored secret cannot be decrypted (was ATLAS_SECRET_KEY changed?)") from None
