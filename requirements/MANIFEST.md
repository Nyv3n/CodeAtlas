# Dependency manifest

Every third-party artefact this project is built from: exact version, official source, why it is trusted, and how
it is fetched. The image build fetches them itself, each pinned and checked against a recorded hash;
the AI agent never downloads any of these.

Vetting date for all rows: **2026-12-10**. Re-vet before changing any pin.

## 1. Python packages

Exact pins: `requirements/runtime.lock` (36 packages). Pins used only for development are kept privately.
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

## 5. Go rewrite (approved 2026-12-13, vetting date 2026-12-13)

Pins for the Go version of the service, approved by the owner. Go modules come from proxy.golang.org and are
checked against sum.golang.org through `go.sum`; native libraries are fetched by the image build with
`ADD --checksum=sha256:`; images are pinned by digest. Shared pins (Go toolchain, SQLite driver, MCP and OAuth
libraries, Svelte, Vite, pnpm, Caddy, formatter) are recorded in the webmcp-kit submodule's `MANIFEST.md`.

The kit itself is the git submodule `webmcp-kit` at tag `v0.3.1` (commit `1f3c702f67562fe101d48c763d93765a3b46debd`)
from https://github.com/Nyv3n/webmcp-kit, required in `go.mod` as `github.com/Nyv3n/webmcp-kit v0.3.1` and replaced
by the submodule path; its Go modules (OpenID Connect, JOSE, OAuth 2, MCP SDK, SQLite and their dependencies) are
in `go.sum` at the versions of its `MANIFEST.md`.

| Artefact | Tag | Commit | Why |
|---|---|---|---|
| webmcp-kit | v0.3.1 | 1f3c702f67562fe101d48c763d93765a3b46debd | shared foundation |

### 5.0 Web packages taken over from the kit

The web package `web/` pins these kit-approved packages itself (exact versions in `web/package.json`, integrity in
`pnpm-lock.yaml`, fetched from registry.npmjs.org), because the kit's `fmt` and `all` targets run them from the app's
web package. Vetting is the kit's (its `MANIFEST.md`, 2026-12-13); adopted here 2026-12-14 with the owner's approval.

| Package | Version | Integrity | Why |
|---|---|---|---|
| prettier | 3.10.2 | `sha512-VQGIFOC0JNYLvfT57+Tre9wvgpc1Njx0JcnTDwRD6IFQGPTfPMghvi2A7gSwa/I0emKTK4KpBIN4mWYHyCDNDQ==` | web formatter for the kit's `fmt`; MIT; the advisories GHSA-4cm8-f57v-mqm6 and GHSA-9hxv-gfx2-vh6m do not affect 3.10.2 |
| prettier-plugin-svelte | 4.2.0 | `sha512-VgUFSR6+7/KLloVSIgKMwY/9OFxaixY/xsOBUCP95ZKaxSa6JBtLKzq6L1L/Tw6Jc1C7K+op7D1Yu5qD+YdPHA==` | Svelte 5 support for Prettier; maintained by the Svelte core team; MIT |

### 5.1 Go modules

| Module | Version | `go.sum` hash (module zip / go.mod) | Source | Licence | Why |
|---|---|---|---|---|---|
| `github.com/yalue/onnxruntime_go` | v1.38.0 | `h1:rbEIjA428hAv5QD71NpkH7TT/Sg89cAuj8bRuwt8ZxQ=` / `h1:b4X26A8pekNb1ACJ58wAXgNKeUCGEAQ9dmACut9Sm/4=` | https://github.com/yalue/onnxruntime_go | MIT | Runs the embedding model through the ONNX Runtime C API (built for ORT API 31, so ORT 1.31.1 below) |
| `github.com/tree-sitter/go-tree-sitter` | v0.25.0 | `h1:sx6kcg8raRFCvc9BnXglke6axya12krCJF5xJ2sftRU=` / `h1:r77ig7BikoZhHrrsjAnv8RqGti5rtSyvDHPzgTPsUuU=` | https://github.com/tree-sitter/go-tree-sitter | MIT | Official tree-sitter runtime bindings (core 0.25.1, ABI 13–15) for Java and C# extraction |
| `github.com/mattn/go-pointer` | v0.0.1 | `h1:n+XhsuGeVO6MEAp7xyEukFINEa+Quek5psIR/ylA6o0=` / `h1:2zXcozF6qYGgmsG+SeTZz3oAbFLdD3OWqnUbNvJZAlc=` | https://github.com/mattn/go-pointer | MIT | Transitive dependency of go-tree-sitter |
| `github.com/tree-sitter/tree-sitter-java` | v0.23.5 | `h1:J9YeMGMwXYlKSP3K4Us8CitC6hjtMjqpeOf2GGo6tig=` / `h1:NRKlI8+EznxA7t1Yt3xtraPk1Wzqh3GAIC46wxvc320=` | https://github.com/tree-sitter/tree-sitter-java | MIT | Java grammar 0.23.5, the version the index was built with |
| `github.com/tree-sitter/tree-sitter-c-sharp` | v0.24.0 | `h1:CEIvGTEIojr9yS6Hf7A0NSpMAKrD8DCs1L1O+Przjr8=` / `h1:H7/aFm5vR1A8Yn5VIOfLWPdlKuJsMgZ5eDmaJdv8bY0=` | https://github.com/tree-sitter/tree-sitter-c-sharp | MIT | C# grammar 0.24.0, the version the index was built with |
| `golang.org/x/text` | v0.44.0 | `h1:YItdp/mQNGnsmrgpcdA5yQ3bnRxCfo/Tj/iByGW9GGo=` / `h1:S4FR1waQ9LbjQTls97SyRjDaUUVkaM+cXwwuG/G+MwY=` | https://pkg.go.dev/golang.org/x/text | BSD-3-Clause | NFD decomposition for the tokenizer (the standard library has none); 7-day minimum age applied; GO-2026-5970 and GO-2026-6629 fixed in earlier releases |
| `golang.org/x/sync` | v0.25.0 | `h1:dJnifr0nMV8/SBnBvdo4eSGGnrc3O4FFx6IqvtLcmRs=` / `h1:sUUOizhqBxiL6pEWpqNLUiaJn1ShEbZ6BBqskPbjZm0=` | https://pkg.go.dev/golang.org/x/sync | BSD-3-Clause | Required by `golang.org/x/text` v0.44.0, so version selection raises the kit's v0.24.0; `errgroup` is compiled in through the MCP SDK. Published 2026-10-15; approved 2026-12-13 |

### 5.2 Native libraries

| File | Version | sha256 | Source | Licence | Why |
|---|---|---|---|---|---|
| `onnxruntime-linux-x64-1.31.1.tgz` | 1.31.1 | `c849e36a1ef3e22d4ff217b9d1ce4a3cf5b9467b975610913ae959ad5b16bdc9` | https://github.com/microsoft/onnxruntime/releases/tag/v1.31.1 | MIT | ONNX Runtime shared library for the binding above (exact API match); amd64 image. The extracted `lib/libonnxruntime.so.1.31.1` has sha256 `a96f132e5eb5ca04e23a7d2fc1078fb95aa591e8d71d0f237702ece3a1e0f4ea`, which the embedder checks before loading it |
| `onnxruntime-linux-aarch64-1.31.1.tgz` | 1.31.1 | `5317505e2da99be65f8e2775ba3c2afd6d2961fd78aba1bd8f56159f48820c78` | same release | MIT | arm64 image |

### 5.3 Images

| Image | Pin | Source | Why |
|---|---|---|---|
| `gcr.io/distroless/cc-debian13:nonroot` | `sha256:147226966a55b5d45e282d5c504872f2b0abcc2ef2a3a7eba44f8e175f872bdd` (multi-arch index) | https://github.com/GoogleContainerTools/distroless | Runtime base with glibc, libstdc++ and libgcc_s for ONNX Runtime and the tree-sitter runtime; non-root uid 65532; verify with cosign (keyless, issuer `https://accounts.google.com`, identity `keyless@distroless.iam.gserviceaccount.com`) |

`golang.org/x/tools` v0.52.0 appears in `go.sum` only with its `go.mod` hash (module graph of `golang.org/x/text`); no
package of it is compiled in.

Rejected: `github.com/shota3506/onnxruntime-purego` (unstable, older runtime). Not yet pinned: the
`golang:1.27.4-trixie` build-stage digest (needed with the container recipe).
