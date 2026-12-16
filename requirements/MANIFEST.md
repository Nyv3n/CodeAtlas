# Dependency manifest

Every third-party artefact this project is built from: exact version, official source, why it is trusted, and how
it is fetched. The image build fetches them itself, each pinned and checked against a recorded hash or digest.
Lockfiles (`go.sum`, `pnpm-lock.yaml`) stay the machine-readable source; this file is the human record.

Re-vet before changing any pin.

## 1. Embedding model (vetted 2026-12-10)

| File | sha256 | Size | Source |
|---|---|---|---|
| `model_optimized.onnx` | `51f1bd0addd6e859e42c2c8021a5e5461385bb676a649f4b269aa445449f2431` | 66,465,124 bytes | https://huggingface.co/Qdrant/bge-small-en-v1.5-onnx-Q at revision `aa8f8b060edb00e03bfdd08813a2949946c8ba55` |
| `tokenizer.json` | `d241a60d5e8f04cc1b2b3e9ef7a4921b27bf526d9f6050ab90f9267a1f9e5c66` | 711,396 bytes | same revision |

Model by BAAI (`bge-small-en-v1.5`, MIT licence), ONNX export by Qdrant; its calibrated thresholds depend on this exact file. The image build fetches both files from that revision
(`https://huggingface.co/Qdrant/bge-small-en-v1.5-onnx-Q/resolve/<revision>/<file>`) with `ADD --checksum`, which
stops the build on a mismatch. Both hashes were checked on 2026-12-10 against the copies in the owner's fastembed
cache and against the file ids Hugging Face lists for the revision.

The service verifies the model's sha256 before loading it and refuses to start on a mismatch.

### 1.1 Code model (approved 2026-12-15, vetted 2026-12-15)

| File | sha256 | Size | Source |
|---|---|---|---|
| `onnx/model.onnx` | `947f31df7effaeec4edb57c50e4ed7e0f2034d9336063f92615b92e3e0d24d78` | 596,392,315 bytes | https://huggingface.co/Alibaba-NLP/gte-modernbert-base at revision `e7f32e3c00f91d699e8c43b53106206bcc72bb22` |
| `tokenizer.json` | `6c8aaa9a542084f2457eab775d4eeb51f92a70c0fd9de28d5edb0ddec3c08d30` | 3,583,228 bytes | same revision (git blob `2f4d8583e507b7466d2490e2d6c045647a822698`) |

`gte-modernbert-base` by Alibaba-NLP (Tongyi Lab, Alibaba Group), Apache-2.0; the ONNX file is the publisher's own
export in the model's repository. 149M parameters, 768 values per vector, [CLS] pooling, no request prefix; reads
source code of several languages and plain-language requests against it (CoIR average 79.31 on the model card). It
embeds method bodies, code sketches and requests against bodies; `bge-small-en-v1.5` above stays the model for
descriptions. Why a second model: an English text model does not place two methods with the same behaviour and
different code near each other. The image build fetches both files with `ADD --checksum` into `/models/code`; the
service verifies both sha256 values before loading. Hugging Face publishes no sha256 for `tokenizer.json`: the file
was fetched on 2026-12-15, its git blob id checked against the revision's file list, and its sha256 recorded then.
The tokenizer is implemented in Go (`internal/embed/bpe.go`, standard library and `golang.org/x/text`) and matches
the official tokenizer id for id on 4,726 reference strings (2.3 million tokens).

Also approved, not in the image: `onnx/model_int8.onnx` of the same revision (sha256
`bae96b276d342bf86eeee07c1bdbc0c75bb82bf4033941aab7fabc1e33ee3b44`, 150,218,016 bytes), measured as an alternative.

Not adopted: `Qwen3-Embedding-0.6B` (Apache-2.0). Qwen publishes no ONNX file; the only export is the third-party
`onnx-community/Qwen3-Embedding-0.6B-ONNX`, without a licence tag.

## 2. Not part of the build

- Google's OpenID Connect endpoints (runtime, outbound): https://accounts.google.com/.well-known/openid-configuration

## 3. Service (approved 2026-12-13, vetting date 2026-12-13)

Pins for the service, approved by the owner. Go modules come from proxy.golang.org and are
checked against sum.golang.org through `go.sum`; native libraries are fetched by the image build with
`ADD --checksum=sha256:`; images are pinned by digest. Shared pins (Go toolchain, SQLite driver, MCP and OAuth
libraries, Svelte, Vite, pnpm, Caddy, formatter) are recorded in the webmcp-kit submodule's `MANIFEST.md`.

The kit itself is the git submodule `webmcp-kit` at tag `v1.2.1` (commit `f77f77c4e48924361f2157dd2bd240c0ab12f778`)
from https://github.com/Nyv3n/webmcp-kit, required in `go.mod` as `github.com/Nyv3n/webmcp-kit v1.2.1` and replaced
by the submodule path; its Go modules (OpenID Connect, JOSE, OAuth 2, MCP SDK, SQLite and their dependencies) are
in `go.sum` at the versions of its `MANIFEST.md`.

| Artefact | Tag | Commit | Why |
|---|---|---|---|
| webmcp-kit | v1.2.1 | f77f77c4e48924361f2157dd2bd240c0ab12f778 | shared foundation |

### 3.0 Web packages taken over from the kit

The web package `web/` pins these kit-approved packages itself (exact versions in `web/package.json`, integrity in
`pnpm-lock.yaml`, fetched from registry.npmjs.org), because the kit's `fmt` and `all` targets run them from the app's
web package. Vetting is the kit's (its `MANIFEST.md`, 2026-12-13); adopted here 2026-12-14 with the owner's approval.
Every other development dependency in `web/package.json` (Svelte, the Vite plugin, svelte-check, TypeScript, Vite,
Vitest, Testing Library, jsdom) has exactly the kit's pin and is recorded in the kit's `MANIFEST.md`.

| Package | Version | Integrity | Why |
|---|---|---|---|
| prettier | 3.10.2 | `sha512-VQGIFOC0JNYLvfT57+Tre9wvgpc1Njx0JcnTDwRD6IFQGPTfPMghvi2A7gSwa/I0emKTK4KpBIN4mWYHyCDNDQ==` | web formatter for the kit's `fmt`; MIT; the advisories GHSA-4cm8-f57v-mqm6 and GHSA-9hxv-gfx2-vh6m do not affect 3.10.2 |
| prettier-plugin-svelte | 4.2.0 | `sha512-VgUFSR6+7/KLloVSIgKMwY/9OFxaixY/xsOBUCP95ZKaxSa6JBtLKzq6L1L/Tw6Jc1C7K+op7D1Yu5qD+YdPHA==` | Svelte 5 support for Prettier; maintained by the Svelte core team; MIT |

### 3.1 Go modules

| Module | Version | `go.sum` hash (module zip / go.mod) | Source | Licence | Why |
|---|---|---|---|---|---|
| `github.com/yalue/onnxruntime_go` | v1.38.0 | `h1:rbEIjA428hAv5QD71NpkH7TT/Sg89cAuj8bRuwt8ZxQ=` / `h1:b4X26A8pekNb1ACJ58wAXgNKeUCGEAQ9dmACut9Sm/4=` | https://github.com/yalue/onnxruntime_go | MIT | Runs the embedding model through the ONNX Runtime C API (built for ORT API 31, so ORT 1.31.1 below) |
| `github.com/tree-sitter/go-tree-sitter` | v0.25.0 | `h1:sx6kcg8raRFCvc9BnXglke6axya12krCJF5xJ2sftRU=` / `h1:r77ig7BikoZhHrrsjAnv8RqGti5rtSyvDHPzgTPsUuU=` | https://github.com/tree-sitter/go-tree-sitter | MIT | Official tree-sitter runtime bindings (core 0.25.1, ABI 13–15) for Java and C# extraction |
| `github.com/mattn/go-pointer` | v0.0.1 | `h1:n+XhsuGeVO6MEAp7xyEukFINEa+Quek5psIR/ylA6o0=` / `h1:2zXcozF6qYGgmsG+SeTZz3oAbFLdD3OWqnUbNvJZAlc=` | https://github.com/mattn/go-pointer | MIT | Transitive dependency of go-tree-sitter |
| `github.com/tree-sitter/tree-sitter-java` | v0.23.5 | `h1:J9YeMGMwXYlKSP3K4Us8CitC6hjtMjqpeOf2GGo6tig=` / `h1:NRKlI8+EznxA7t1Yt3xtraPk1Wzqh3GAIC46wxvc320=` | https://github.com/tree-sitter/tree-sitter-java | MIT | Java grammar 0.23.5, the version the index was built with |
| `github.com/tree-sitter/tree-sitter-c-sharp` | v0.24.0 | `h1:CEIvGTEIojr9yS6Hf7A0NSpMAKrD8DCs1L1O+Przjr8=` / `h1:H7/aFm5vR1A8Yn5VIOfLWPdlKuJsMgZ5eDmaJdv8bY0=` | https://github.com/tree-sitter/tree-sitter-c-sharp | MIT | C# grammar 0.24.0, the version the index was built with |
| `golang.org/x/text` | v0.44.0 | `h1:YItdp/mQNGnsmrgpcdA5yQ3bnRxCfo/Tj/iByGW9GGo=` / `h1:S4FR1waQ9LbjQTls97SyRjDaUUVkaM+cXwwuG/G+MwY=` | https://pkg.go.dev/golang.org/x/text | BSD-3-Clause | NFD decomposition for the tokenizer (the standard library has none); 7-day minimum age applied; GO-2026-5970 and GO-2026-6629 fixed in earlier releases |
| `golang.org/x/sync` | v0.25.0 | `h1:dJnifr0nMV8/SBnBvdo4eSGGnrc3O4FFx6IqvtLcmRs=` / `h1:sUUOizhqBxiL6pEWpqNLUiaJn1ShEbZ6BBqskPbjZm0=` | https://pkg.go.dev/golang.org/x/sync | BSD-3-Clause | Required by `golang.org/x/text` v0.44.0, so version selection raises the kit's v0.24.0; `errgroup` is compiled in through the MCP SDK. Published 2026-10-15; approved 2026-12-13 |

### 3.2 Native libraries

| File | Version | sha256 | Source | Licence | Why |
|---|---|---|---|---|---|
| `onnxruntime-linux-x64-1.31.1.tgz` | 1.31.1 | `c849e36a1ef3e22d4ff217b9d1ce4a3cf5b9467b975610913ae959ad5b16bdc9` | https://github.com/microsoft/onnxruntime/releases/tag/v1.31.1 | MIT | ONNX Runtime shared library for the binding above (exact API match); amd64 image. The extracted `lib/libonnxruntime.so.1.31.1` has sha256 `a96f132e5eb5ca04e23a7d2fc1078fb95aa591e8d71d0f237702ece3a1e0f4ea`, which the embedder checks before loading it |

### 3.3 Images

| Image | Pin | Source | Why |
|---|---|---|---|
| `gcr.io/distroless/cc-debian13:nonroot` | `sha256:147226966a55b5d45e282d5c504872f2b0abcc2ef2a3a7eba44f8e175f872bdd` (multi-arch index) | https://github.com/GoogleContainerTools/distroless | Runtime base with glibc, libstdc++ and libgcc_s for ONNX Runtime and the tree-sitter runtime; non-root uid 65532; verify with cosign (keyless, issuer `https://accounts.google.com`, identity `keyless@distroless.iam.gserviceaccount.com`) |

`go.sum` holds exactly the kit's `go.sum` plus the modules of 3.1 (checked 2026-12-14). `golang.org/x/tools` v0.52.0
comes with the kit's module graph (a test dependency of the MCP SDK); no package of it is compiled in.

The image is built for linux/amd64 only. The build-stage images (`golang`, `node`) and the development provider's base
(`gcr.io/distroless/static-debian13:nonroot`, local-oidc mode only) are pinned by digest in the kit's `MANIFEST.md`.

Rejected: `github.com/shota3506/onnxruntime-purego` (unstable, older runtime).

## 4. Development only (approved 2026-12-15; never in the image, never in the public repository)

| Artefact | Pin | Source | Licence | Why |
|---|---|---|---|---|
| `tokenizers` 0.23.3 (`tokenizers-0.23.3-cp310-abi3-win_amd64.whl`) | sha256 `1f0823bb00c5fdc98e487354d54dd55a03848d61a1a0bf29a68c77f24f3b26c3` | https://pypi.org/project/tokenizers/0.23.3/ | Apache-2.0 | The official Hugging Face tokenizer, to record the reference token ids the Go tokenizer must match exactly; installed with `pip --require-hashes --no-deps` into a throwaway environment |
| `commons-lang3-3.22.0-sources.jar` | sha1 `3cf4ab6da6e2dc2d2fbe48e30b3715460afeba7d` (sha256 `29c4bf0ff125a0d02364527a7f8580137d582fa2e0751395c08e193822057dc6`, computed after the sha1 check) | https://repo1.maven.org/maven2/org/apache/commons/commons-lang3/3.22.0/ | Apache-2.0 | Test library: indexing time, memory, pair check |
| `guava-33.8.0-jre-sources.jar` | sha256 `4f183ff540044f5ce4f9c1084888510632dfac2953ced0da45760bc74d99f4ca` | https://repo1.maven.org/maven2/com/google/guava/guava/33.8.0-jre/ | Apache-2.0 | Test library: indexing time, memory, pair check |
| `HikariCP-7.1.0-sources.jar` | sha1 `0d2f154403e7567d3958e1865014944c0b54080a` (sha256 `b4ebc50e39b1f18f7add905232fd55c564539ed7890d8b20318836be339a4897`, computed after the sha1 check) | https://repo1.maven.org/maven2/com/zaxxer/HikariCP/7.1.0/ | Apache-2.0 | Test library with few doc comments |

The test libraries are well known to language and embedding models: results on them are a functional check, not a
measure of search quality on private code.
