# Corpus records

One text file per corpus document, written by `make corpus-record` and compared
by `make corpus-check` (`integration/corpus/records_test.go`). A change in what
oastools does to a document shows up as a change to its record.

## Sections

The first line is `document <name>  oas <version>  <format>  sha256 <hex>`: the
manifest's entry for the document, where the sha256 is the manifest's checksum
of the source bytes. Each step after it starts from one parse of the document.
A step the code refuses writes `refused: <error>` in place of its result. A
refusal while writing an output, reading it back, or diffing carries that
part's label in front: `output parse: refused: ...`, `changes: refused: ...`
for the diff with itself, `changes from source: refused: ...` after a join.

- `parse`: the parser's errors and warnings, and its path, operation and schema
  counts. `written back sha256` is the parsed document written back in its own
  format the way the CLI writes it. An output with the same sha256 is the parse
  written back unchanged.
- `validate (strict)`: strict validation, warnings included.
- `fix (default fix types)` and `fix (all fix types)`: the fixes, the output's
  sha256, and the output read back from bytes, as for a conversion.
- `convert <version>`: one section for each of 2.0, 3.0.3, 3.1.0 and 3.2.0 that
  has a different minor version from the document. It shows the converter's
  issues, the output's sha256, then the output read back from bytes:
  `output parse` and `output validate (not strict)`.
- `generate (client, server, types)`: the counts, the issues, and one sha256
  over the generated `.go` files (README.md is not hashed).
- `diff with itself`: what differ reports between the document and itself.
- `join with itself (accept-left)`: the join of the document with itself. It
  shows the joined `version`, the collisions, and how many of them a collision
  warning reports, then the warnings, the joined document's `paths`,
  `operations` and `schemas` counts, the output's sha256, and what differ
  reports from the document to the join.

A validation with two or more messages ends with `order sha256`, taken over its
messages in the order the validator returned them. Every list shown in a record
is sorted.

## Message lines and long lists

A message line is `<head> <path>: <text>`, without the path where the message
has none (a parse error or warning). The head is:

| Lines | Head |
|-------|------|
| parse, validate, convert, generate | the severity |
| fix | the fix type |
| diff | the severity, the change type and the category |
| join | the severity and the warning category |

Validator, converter and generator lines add ` (context: ...)` to the text when
the issue carries a context, and `[field ...] [value ...] [op ...] [spec ...]`
when it carries those.

A path to a file is written from `<corpus>/` (`testdata/corpus/`) or `<repo>/`
(the repository root), so a record holds no path to the checkout it
was written in.

A list of up to 40 lines is written in full. Above that, the list becomes a
summary, so a 41st message replaces 40 lines with it:

- `messages N  kinds K`
- one line per kind, `<count> x <kind>`, most frequent first, at most 40 kinds.
  A kind is the line without its bracketed details, with each quoted span
  written `'_'` and the path cut to its first segment (`components`, `paths`,
  `tags[]`). Past 40 kinds, `... and N more kinds` says how many are not shown.
- `sha256 of all N lines <hex>`, over the full sorted list, so any change to any
  line changes the record.

`unstable` marks a value that differs between two runs of the same code (see
`unstableSteps` in the test). No record holds one.

## Every line and every output

`-corpus.full=<absolute dir>` (see `testdata/corpus/README.md`) writes each
record with every list unabridged, and every output document: the written back
document, the fix, convert and join outputs, and the generated `.go` files. The
directory must be new, empty, or one an earlier run marked with a
`.oastools-corpus-full` file, since a run replaces each document's record and
output directory there, and removes those of a document it skips, of one
`-corpus.vendored` leaves out, and of a name no manifest entry has.
