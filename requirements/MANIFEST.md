# Dependency manifest

Every third-party artefact this project is built from: exact version, official source, why it is trusted, and how
the project owner fetches it. The AI agent never downloads any of these (constitution, principle III).

Vetting date for all rows: **2026-12-10**. Method, findings per package and watch items are in
`specs/001-hosted-multiuser-atlas/research.md` (R12). Re-vet before changing any pin.

## 1. Python packages

Exact pins: `requirements/runtime.lock` (36 packages) and `requirements/dev.lock` (4 more, tests only).
Source for all: the Python Package Index, https://pypi.org/project/<name>/<version>/.

Fetch the Linux wheels for the image into `docker/wheelhouse/` (run from the repository root; needs only `pip`):

```powershell
python -m pip download --dest docker/wheelhouse --only-binary=:all: --platform manylinux_2_28_x86_64 --platform manylinux_2_17_x86_64 --platform manylinux2014_x86_64 --python-version 3.14 --implementation cp --abi cp314 --abi abi3 --abi none --no-deps -r requirements/runtime.lock
```

`--no-deps` makes pip fetch exactly the listed files and nothing else. Afterwards the agent computes each file's
sha256, compares it with the digest PyPI publishes for that file, and writes the hashes into the lock files.

Names that must match exactly (look-alikes exist): `mcp`, `mcp-types`, `httpx2`, `httpcore2`, `onnxruntime`.

## 2. Base image

| Artefact | Pin | Source |
|---|---|---|
| Docker Official Image for Python | `python:3.14.11-slim-trixie@sha256:<digest>` | https://hub.docker.com/_/python |

Read the digest (does not pull the image) and give it to the agent, who writes it into `docker/Dockerfile`:

```powershell
docker buildx imagetools inspect python:3.14.11-slim-trixie
```

No system packages are installed on top of the base image.

## 3. Embedding model

| File | sha256 | Size | Source |
|---|---|---|---|
| `model_optimized.onnx` | `51f1bd0addd6e859e42c2c8021a5e5461385bb676a649f4b269aa445449f2431` | 66,465,124 bytes | https://huggingface.co/Qdrant/bge-small-en-v1.5-onnx-Q at revision `aa8f8b060edb00e03bfdd08813a2949946c8ba55` |
| `tokenizer.json` | recorded at first copy (task T101) | about 0.7 MB | same revision |

Model by BAAI (`bge-small-en-v1.5`, MIT licence), ONNX export by Qdrant; it is the exact file the proof of concept
used, so its calibrated thresholds stay valid. Both files are already on the owner's machine in the fastembed cache.
Copy them (no download) into `docker/models/`:

```powershell
New-Item -ItemType Directory -Force docker/models | Out-Null; Copy-Item "$env:TEMP\fastembed_cache\models--Qdrant--bge-small-en-v1.5-onnx-Q\snapshots\aa8f8b060edb00e03bfdd08813a2949946c8ba55\model_optimized.onnx","$env:TEMP\fastembed_cache\models--Qdrant--bge-small-en-v1.5-onnx-Q\snapshots\aa8f8b060edb00e03bfdd08813a2949946c8ba55\tokenizer.json" docker/models/
```

The service verifies the model's sha256 before loading it and refuses to start on a mismatch.

## 4. Not part of the build

- Google's OpenID Connect endpoints (runtime, outbound): https://accounts.google.com/.well-known/openid-configuration
- Spec Kit `specify` CLI 1.2.3.dev0 (development workflow only), installed by the owner.
