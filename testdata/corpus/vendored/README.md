# Vendored corpus documents

These five documents are committed so the corpus tests always have something to
run against. Each is unmodified. Its source, pinned commit (or, for a live host,
its sha256) and size are recorded in `internal/corpustest/sources.json`.

`make corpus-download` checks each one against the manifest, fetches one that is
missing, and refuses to replace one that differs: restore it with `git checkout`,
or move the pin with `make corpus-update`, which rewrites them. The repository's
`.gitattributes` marks them `-text`, so a checkout that converts line endings
keeps the bytes the manifest's checksums were taken from.

## Swagger Petstore

Each document states its license in its own `info.license`: Apache 2.0, with
the url `http://www.apache.org/licenses/LICENSE-2.0.html` in
`petstore-swagger.json` and `https://www.apache.org/licenses/LICENSE-2.0.html`
in the other two. They are served by live hosts that cannot be pinned to a
commit.

| File | Source |
|------|--------|
| `petstore-swagger.json` | <https://petstore.swagger.io/v2/swagger.json> |
| `petstore-v30.json` | <https://petstore3.swagger.io/api/v3/openapi.json> |
| `petstore-v31.json` | <https://petstore31.swagger.io/api/v31/openapi.json> |

## OpenAPI Initiative examples

From [OAI/learn.openapis.org](https://github.com/OAI/learn.openapis.org).
Copyright the OpenAPI Initiative, licensed under CC-BY-4.0
(<https://creativecommons.org/licenses/by/4.0/>), unmodified.

| File | Source path |
|------|-------------|
| `flight-query-3.2.json` | `examples/v3.2/3.2-query-example.json` |
| `flight-tags-3.2.json` | `examples/v3.2/3.2-tags-example.json` |
