# Dependency manifest

Every third-party artefact this project is built from: exact version, official source, why it is trusted, and how
it is fetched. The image build fetches them itself, each pinned and checked against a recorded hash (decision D-041);
the AI agent never downloads any of these (constitution, principle III).

Vetting date for all rows: **2026-12-10**. Method, findings per package and watch items are in
`specs/001-hosted-multiuser-atlas/research.md` (R12). Re-vet before changing any pin.

## 1. Python packages

Exact pins: `requirements/runtime.lock` (36 packages) and `requirements/dev.lock` (4 more, tests only).
Source for all: the Python Package Index, https://pypi.org/project/<name>/<version>/.

Each pin in the lock files carries the sha256 of every wheel PyPI published for it on 2026-12-10 that fits
CPython 3.14 (or abi3, or pure Python) on Linux x86_64 and aarch64, Windows x86_64 and macOS arm64. The hashes were
read from PyPI's release metadata (`https://pypi.org/pypi/<name>/<version>/json`); no pin was yanked and none had a
listed vulnerability on that date.

The image build installs straight from PyPI with `--require-hashes --no-deps --only-binary=:all:`: pip fetches
exactly the listed packages and refuses any file whose hash is not in the lock. Nothing has to be fetched by hand.
After changing a pin, read the new hashes the same way and replace that pin's `--hash` lines.

Names that must match exactly (look-alikes exist): `mcp`, `mcp-types`, `httpx2`, `httpcore2`, `onnxruntime`.

## 2. Base image

| Artefact | Pin | Source |
|---|---|---|
| Docker Official Image for Python | `python:3.14.11-slim-trixie@sha256:4f5e968fa5626f4e8cd05b669f930d985d25643c98017d71e4a013f42c5debe0` | https://hub.docker.com/_/python |

The digest is the multi-platform index of that tag as read on 2026-12-10 (image created 2026-12-08); it is written
into `docker/Dockerfile`, and Docker pulls exactly that content. To read the current digest of a tag without pulling:

```powershell
docker buildx imagetools inspect python:3.14.11-slim-trixie
```

No system packages are installed on top of the base image.

## 3. Embedding model

| File | sha256 | Size | Source |
|---|---|---|---|
| `model_optimized.onnx` | `51f1bd0addd6e859e42c2c8021a5e5461385bb676a649f4b269aa445449f2431` | 66,465,124 bytes | https://huggingface.co/Qdrant/bge-small-en-v1.5-onnx-Q at revision `aa8f8b060edb00e03bfdd08813a2949946c8ba55` |
| `tokenizer.json` | `d241a60d5e8f04cc1b2b3e9ef7a4921b27bf526d9f6050ab90f9267a1f9e5c66` | 711,396 bytes | same revision |

Model by BAAI (`bge-small-en-v1.5`, MIT licence), ONNX export by Qdrant; it is the exact file the proof of concept
used, so its calibrated thresholds stay valid. The image build fetches both files from that revision
(`https://huggingface.co/Qdrant/bge-small-en-v1.5-onnx-Q/resolve/<revision>/<file>`) with `ADD --checksum`, which
stops the build on a mismatch. Both hashes were checked on 2026-12-10 against the copies in the owner's fastembed
cache and against the file ids Hugging Face lists for the revision.

The service verifies the model's sha256 before loading it and refuses to start on a mismatch.

## 4. Not part of the build

- Google's OpenID Connect endpoints (runtime, outbound): https://accounts.google.com/.well-known/openid-configuration
- Spec Kit `specify` CLI 1.2.3.dev0 (development workflow only), installed by the owner.
