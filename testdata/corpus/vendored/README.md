# Vendored corpus documents

These five documents are committed so the corpus tests always have something to
run against. Each is unmodified, and its sha256 is recorded in
`internal/corpustest/sources.json`. `make corpus-update` rewrites them; `make
corpus-download` only verifies them.

## Swagger Petstore

Each document states its license in its own `info.license`: Apache 2.0
(<https://www.apache.org/licenses/LICENSE-2.0.html>). They are served by live
hosts that cannot be pinned to a commit, so the sha256 identifies the copy.
Retrieved 2026-12-12.

| File | Source | sha256 |
|------|--------|--------|
| `petstore-swagger.json` | <https://petstore.swagger.io/v2/swagger.json> | `bdee61b4e36a7be5ad03ca4bec5bd6feeb6d1b9d304f4d01430ce1b33f71de75` |
| `petstore-v30.json` | <https://petstore3.swagger.io/api/v3/openapi.json> | `00441c05add60f28da55eb4563d3fb6bbda364ba8eb7b381e2e2c98613005c82` |
| `petstore-v31.json` | <https://petstore31.swagger.io/api/v31/openapi.json> | `b493226aa87181e5de361eb453a2daedd869b715b9112a9cd9a73ea362882409` |

## OpenAPI Initiative examples

From [OAI/learn.openapis.org](https://github.com/OAI/learn.openapis.org) at
commit e2a7747e4483544babff9210c1ac98e8ff667fae. Copyright the OpenAPI
Initiative, licensed under CC-BY-4.0
(<https://creativecommons.org/licenses/by/4.0/>), unmodified.

| File | Source path |
|------|-------------|
| `flight-query-3.2.json` | `examples/v3.2/3.2-query-example.json` |
| `flight-tags-3.2.json` | `examples/v3.2/3.2-tags-example.json` |
