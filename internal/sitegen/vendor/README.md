# Vendored browser assets

Third-party browser code shipped with the generated site so it stays
self-contained and works with a strict `Content-Security-Policy`
(`script-src 'self'`), without third-party CDN requests.

- `mermaid.min.js` — mermaid 11.17.2 UMD build (MIT, see
  `LICENSE-mermaid.txt`). The UMD build is a single self-contained file;
  the ESM build (`mermaid.esm.min.mjs`) lazy-loads `chunks/` and cannot be
  vendored as one file.
- `LICENSE-mermaid.txt` — the mermaid MIT license, copied into
  `site/vendor/` with the bundle so the generated site carries the
  attribution.

Both files are embedded into the binary via `go:embed` (`vendor.go`) and
written into `site/vendor/` on every sitegen run. The map sub-page
template loads them via the `Root` path prefix, like `style.css`.

Update deliberately: `make vendor-mermaid` re-downloads the pinned version
and verifies its SHA256 (both pinned in the Makefile). Review the diff,
commit, and regenerate the golden site if templates changed.
