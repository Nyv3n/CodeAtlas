# Third-party notices

Material from other projects that is part of this repository or of the image built from it. Every pinned artefact,
with its version, hash and source, is listed in `requirements/MANIFEST.md`; this file names what is redistributed and
under which licence.

## In the Go service and its image

| What | Licence | Where |
|---|---|---|
| webmcp-kit (sign-in, OAuth, MCP plumbing, UI components, icons) | see the kit's own notices in `webmcp-kit/` | git submodule, built into the binary |
| ONNX Runtime 1.31.1 (`libonnxruntime.so`) | MIT, Microsoft | copied into the image at `/usr/lib/codeatlas/` |
| `bge-small-en-v1.5` embedding model, ONNX export by Qdrant | MIT, BAAI | copied into the image at `/models/` |
| tree-sitter runtime and the Java and C# grammars | MIT | compiled into the binary |
| `onnxruntime_go`, `go-pointer` and the other Go modules in `go.sum` | as listed in `requirements/MANIFEST.md` (MIT, BSD-3-Clause, Apache-2.0) | compiled into the binary |
| Svelte and the other packages of `pnpm-lock.yaml` that end up in the built web interface | MIT | bundled into `web/dist`, embedded in the binary |

## In the Python-era code (removed once the Go service has replaced it)

## Lucide icons

- **What**: the drawing data of 41 icons in `atlas/web/static/icons.js` (shape elements and geometry attributes only).
- **Source**: https://github.com/lucide-icons/lucide, release `1.89.0`, files `icons/<name>.svg`, fetched 2026-12-10.
- **Why**: one consistent outline icon set; fetched by the product owner, the agent downloads nothing.
- **Nothing is loaded from Lucide** at build or run time, and no Lucide package is installed.
- Icon names are the ones the web interface uses. Four of them are aliases in this release; the table gives the file
  each one was taken from. `menu` and `logo` in `icons.js` are not from Lucide (drawn for this project).

| Icon name here | File in the release | SHA-256 of the fetched file |
|---|---|---|
| `ban` | `icons/ban.svg` | `2eba67f86d70bbd5d22e4211d44d7dda86c3397410f714765a12c3cd3ca0ebe3` |
| `book-open` | `icons/book-open.svg` | `b9098657785d03b85d2b51edbd373ba63c8326551fc9677014562ec5bb1de2ae` |
| `bot` | `icons/bot.svg` | `e46fe72fc5b33d7a17b0112df85da9ded851860312e8353f4fe23d87a4ce77f5` |
| `boxes` | `icons/boxes.svg` | `89bfb37efe6fb50b35f3c5da15c5727873b8626a4dfb76584ad382bd550c0b19` |
| `chart-column` | `icons/chart-column.svg` | `80664a4c5ca1bca10bcb88c1a99f62593c94d61d72d3a4bbf577eb3f3ea4da57` |
| `check` | `icons/check.svg` | `7f33acc9a77a61659531044525fc008edebe215bf4dcf1c789c8674ad3277db0` |
| `chevron-down` | `icons/chevron-down.svg` | `66ea878e72ed3488bb3b464c39dfdccee8d1f78e560dccea40e5e12da0e87e87` |
| `circle-alert` | `icons/circle-exclamation-point.svg` | `ce3e98b7a03b78c0071131df42466e4e1ff5187fccad30e739ec9ce951cf685a` |
| `circle-check` | `icons/circle-check.svg` | `9711e045a5999f8a3b0782eb88e09b04e0559bc7b379dcc0a4ae645223e10345` |
| `circle-user` | `icons/circle-user.svg` | `1c17197a4cffb212f146911176d08f402ddcb2bbda0066b432e41c15faa53eb0` |
| `code` | `icons/code.svg` | `83235d4a0352d74234f949c9fc23f89c65ff165f1b6d54a90e5f0ea5bfc2c3d7` |
| `copy` | `icons/copy.svg` | `ea80e566c7a12628a447cb53179b19aea4f60b9143e2becd0d0f20bf260e5718` |
| `download` | `icons/download.svg` | `3daeee13ded5a3afa2198b1bb4e2262d163922f97d96ac6ff9953e8ed4fe039d` |
| `ellipsis` | `icons/ellipsis.svg` | `4f495cc72013ffdfec677f03b33a150f7b4dd741979283fd6853a09024bca112` |
| `external-link` | `icons/external-link.svg` | `3891241b8c3bfc3a8a930078f26ffc5a7e9763da6d0162ace2050b28d4c1d1fe` |
| `folder-tree` | `icons/folder-tree.svg` | `5ae312d0220f67ddfba08d34920574199ad6193e9aaabe277d7c4ba373d7a2ab` |
| `git-commit-horizontal` | `icons/git-commit-horizontal.svg` | `ca299006eb3a4f6f0d1852212370a8125ba8194429e15c5b571c7f4edabcd49c` |
| `git-compare` | `icons/git-compare.svg` | `de8b659f5abc7f2ea88a4569744a788fe085ddc407cf3235a15d261e1dda4647` |
| `history` | `icons/rotate-ccw-clock.svg` | `a98ff758157910b9fc9d42d5d5dc80c2f4e037afa5f8ea4dee5f5649f03d438d` |
| `inbox` | `icons/inbox.svg` | `6f13ba2ff2ce58d4c3751c8a6fa98bce8d85267b494485e2e7a1227ae6c9dc87` |
| `info` | `icons/info.svg` | `bc977a64eb96f3e9c1041ffd09a3fceb70e3e65c02b571f76064062ed31f3cb9` |
| `key-round` | `icons/key-round.svg` | `f8cdea843754ed360e36b04bf6aa2c2b3610935dd39ffc685a36c4d0a05be248` |
| `library` | `icons/library.svg` | `892ba1bd1ee2e5bba320eea1c30c83ed83055ded5a0a0c0e7e4ee5fb06c307a5` |
| `link` | `icons/link.svg` | `604dce535fd3ee991fbb0444c22f9c0ae7f41b8b035c83cc34455fd3894f7198` |
| `list-filter` | `icons/list-filter.svg` | `36b94082bd7f161244c06a27cdeea647cb99ee5b805183cbeaf7ac3155a7103b` |
| `lock` | `icons/lock.svg` | `d2cfe60cac8deaef36442b5c8218c1e61abe18222784b2a370ea090d13fca840` |
| `log-out` | `icons/log-out.svg` | `f24b5b45c05a3acc346af8095408f6ba197ff58ea1641a4f2cb25a9702d2c0ac` |
| `pencil` | `icons/pencil.svg` | `7e1ca7a6f5c1eb949671df762f2baadd32f5bd841d43153c3a15279af7d78d0c` |
| `plus` | `icons/plus.svg` | `7f6af73bf1ff6c4bca3f18351c8d1bdec6749c0c2530c4de5da85d520c21df17` |
| `refresh-cw` | `icons/refresh-cw.svg` | `2e10dd403c85a24f163d59fc6151aa21147fe9402e1305dfc8979208caee8944` |
| `scan-search` | `icons/scan-search.svg` | `a2919e740bb122bb737542119c1d3c1042bcd62c79d702804553cc95ac768e1e` |
| `search` | `icons/search.svg` | `283d371c2e433817bb9c0c8310caa6c77fa4177c0f4f1168d9c83b97af7389dc` |
| `server` | `icons/server.svg` | `f7bea54b609dc488f3b848995014041846b2443fd2a880653e9e583d7a034f61` |
| `settings` | `icons/settings.svg` | `0ae27fd0f81999229e3127ac96c5b32edfea448e291d509e76212b917551d66b` |
| `shield` | `icons/shield.svg` | `be32f6a86df7cbe43a83c439dd8849e5bcf5145e484d23420c20d8b98a78e82b` |
| `tag` | `icons/tag.svg` | `85e11c07b29f5b67410e0f14c84799d9406320cd4575b7c8322f31910e0582cc` |
| `trash-2` | `icons/trash.svg` | `27299f69ad7c6272be64b1b8e2d48cbd6dcf0ef0d4f92827a1affa945c91700e` |
| `triangle-alert` | `icons/triangle-exclamation-point.svg` | `4866f38b8560d410f21e3226413e0b77997b6dfbb6931fadfe0a0d5aef9ffeb4` |
| `upload` | `icons/upload.svg` | `42816ee1fa0e9d3b82272a97615c1e562b0e9de64780ebf21963bc1db0ceffd1` |
| `users` | `icons/users.svg` | `eeed488a1ec95ba730dd69996536fb65061d6ea273afb2429ae47e65eebf401c` |
| `x` | `icons/x.svg` | `4a9cdab38fbb96162e7dace28e33f4ca0e49d8963a6162abc3d4691b7d675117` |

### Licence (file `LICENSE` of the release, unchanged)

```text
ISC License

Copyright (c) 2026 Lucide Icons and Contributors

Permission to use, copy, modify, and/or distribute this software for any
purpose with or without fee is hereby granted, provided that the above
copyright notice and this permission notice appear in all copies.

THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES
WITH REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF
MERCHANTABILITY AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR
ANY SPECIAL, DIRECT, INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES
WHATSOEVER RESULTING FROM LOSS OF USE, DATA OR PROFITS, WHETHER IN AN
ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING OUT OF
OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THIS SOFTWARE.

---

The following Lucide icons are derived from the Feather project:

airplay, alert-circle, alert-octagon, alert-triangle, aperture, arrow-down-circle, arrow-down-left, arrow-down-right, arrow-down, arrow-left-circle, arrow-left, arrow-right-circle, arrow-right, arrow-up-circle, arrow-up-left, arrow-up-right, arrow-up, at-sign, calendar, cast, check, chevron-down, chevron-left, chevron-right, chevron-up, chevrons-down, chevrons-left, chevrons-right, chevrons-up, circle, clipboard, clock, code, columns, command, compass, corner-down-left, corner-down-right, corner-left-down, corner-left-up, corner-right-down, corner-right-up, corner-up-left, corner-up-right, crosshair, database, divide-circle, divide-square, dollar-sign, download, external-link, feather, frown, hash, headphones, help-circle, info, italic, key, layout, life-buoy, link-2, link, loader, lock, log-in, log-out, maximize, meh, minimize, minimize-2, minus-circle, minus-square, minus, monitor, moon, more-horizontal, more-vertical, move, music, navigation-2, navigation, octagon, pause-circle, percent, plus-circle, plus-square, plus, power, radio, rss, search, server, share, shopping-bag, sidebar, smartphone, smile, square, table-2, tablet, target, terminal, trash-2, trash, triangle, tv, type, upload, x-circle, x-octagon, x-square, x, zoom-in, zoom-out

The MIT License (MIT) (for the icons listed above)

Copyright (c) 2013-present Cole Bemis

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```
