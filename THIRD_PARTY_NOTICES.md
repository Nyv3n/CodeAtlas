# Third-party notices

Material from other projects that is part of this repository or of the image built from it. Every pinned artefact,
with its version, hash and source, is listed in `requirements/MANIFEST.md`; this file names what is redistributed and
under which licence.

## In the Go service and its image

| What | Licence | Where |
|---|---|---|
| webmcp-kit (sign-in, OAuth, MCP plumbing, UI components, icons) | see the kit's own notices, `webmcp-kit/docs/third-party-notices.md` (the icon set is drawn from Lucide, ISC licence) | git submodule, built into the binary |
| ONNX Runtime 1.31.1 (`libonnxruntime.so`) | MIT, Microsoft | copied into the image at `/usr/lib/codeatlas/` |
| `bge-small-en-v1.5` embedding model, ONNX export by Qdrant | MIT, BAAI | copied into the image at `/models/` |
| tree-sitter runtime and the Java and C# grammars | MIT | compiled into the binary |
| `onnxruntime_go`, `go-pointer` and the other Go modules in `go.sum` | as listed in `requirements/MANIFEST.md` (MIT, BSD-3-Clause, Apache-2.0) | compiled into the binary |
| Svelte and the other packages of `pnpm-lock.yaml` that end up in the built web interface | MIT | bundled into `web/dist`, embedded in the binary |
