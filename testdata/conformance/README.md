# OpenAPI Specification conformance suite (vendored)

OAI's own conformance fixtures, vendored at a pinned commit. Unlike
`testdata/corpus`, which is downloaded and gitignored, these files are committed:
measuring conformance should need no network, and should not change because an
upstream branch moved.

- **Source**: <https://github.com/OAI/OpenAPI-Specification>
- **License**: Apache-2.0, the upstream project's own
- **Pins**: [sources.txt](sources.txt), one record per version, carrying the
  commit, the fixture counts and a digest over every fixture's name and content
- **Refresh**: `make conformance-vendor` re-materializes the tree at those pins
  and fails if the result does not match them; `make conformance-update` moves
  the pins to each branch's current head

```
3.0/pass/    3.1/pass/  3.1/fail/    3.2/pass/  3.2/fail/    3.3/pass/  3.3/fail/
```

## What the suite is an oracle for

The fixtures assert validity **against the published JSON Schema**, not against
the prose. The upstream directory is `tests/schema`, and the schema's own README
says it validates only the mandatory aspects of the OAS. A document can therefore
be a legitimate `pass` fixture while violating a prose MUST that no schema can
express.

So the suite is sound in the rejection direction and incomplete in the acceptance
one:

| Result | Reading |
|---|---|
| a `fail` fixture that oastools accepts | a gap in oastools |
| a `pass` fixture that oastools rejects | a triage item, which may be correct |

`3.2/pass/operation-object-example.yaml` is the known case of the second kind. It
is schema-valid and specification-invalid, violating both path-template parameter
correspondence and the requirement that a security requirement name a declared
scheme, so oastools is right to reject it.

`3.1/pass/path_item_servers_parameters.yaml` and its 3.2 twin are the same kind. Their callback key
`{$request.query.queryUrl}` sits on a POST that declares no `queryUrl`, and the specification says request
parameters MUST be declared in the parameters of the parent operation. The specification's own Callback Object
example is that key without an operation around it, and its text calls `queryUrl` a user provided query string
parameter. oastools reports the undeclared name, so it rejects both.

The number to watch is not "every pass fixture passes" but "no *unexplained*
rejection".

## Where the fixtures come from

3.1, 3.2 and 3.3 publish `tests/schema/{pass,fail}` on their version branches.
`main` has a `tests/schema` directory but no `pass` or `fail` beneath it; its
only fixtures are the six archived 3.0 documents under
`_archive_/schemas/v3.0/pass`, which are vendored here because they exist.

2.0 publishes no fixtures at all, and none are authored here: a hand-written
suite would measure this project's reading of the specification rather than OAI's.

Only the `pass` and `fail` directories are vendored, so upstream's own JavaScript
harness and 3.3's `minimal-objects.yaml` (a table of object stubs rather than an
OpenAPI document) are left behind by directory scope. Nothing else in those two
directories is filtered out today; the vendor script restricts itself to `.yaml`
so that a future upstream reshuffle cannot quietly widen what lands here.

## Known upstream defect

`tests/schema/failparameter-object-path-allowReserved.yaml` on `v3.1-dev` is a
negative fixture whose path is missing a separator, so it sits beside the `fail`
directory rather than inside it and upstream's own harness never runs it. It is
not a copy of `fail/parameter-object-path-allowReserved.yaml`: the skipped file
sets `required: true`, so `allowReserved` is the only violation it carries, while
the one that does run omits `required` on an `in: path` parameter and can be
rejected for that instead.

It is not vendored here, since vendoring a file upstream does not test would
misrepresent the suite.
