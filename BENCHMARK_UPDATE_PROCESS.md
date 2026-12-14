# Benchmark Update Process

How the benchmark file for a release is produced, and how to check a change for a regression. What the benchmarks measure, which of their numbers to trust and every `make bench-*` target are described in [benchmarks.md](benchmarks.md).

## Release benchmarks

Each release has one file, `benchmarks/benchmark-vX.Y.Z.txt`, produced in CI by the `Benchmarks` workflow (`.github/workflows/benchmark.yml`). Nothing is edited by hand: no other file is updated with its figures.

The workflow runs only when it is started (`workflow_dispatch`). Pushing a tag does not start it.

`/prepare-release` starts it for you. `.claude/scripts/prepare-release.sh`:

1. pushes the `chore/vX.Y.Z-release-prep` branch,
2. starts the workflow on that branch with `output_mode=commit`,
3. waits for it, and pulls the commit the workflow pushed to the branch.

The file is then part of the release pull request, so it is in the tagged commit. If the file already exists on the branch the script skips the workflow, and `--skip-benchmarks` skips it as well.

To start the workflow by hand:

```bash
gh workflow run benchmark.yml --ref chore/v1.X.Y-release-prep -f version=v1.X.Y -f ref=chore/v1.X.Y-release-prep -f output_mode=commit
```

### What the workflow does

- One job per package (parser, validator, fixer, httpvalidator, converter, joiner, differ, generator, builder, walker), each running `go test -bench=. -benchmem -benchtime=5s`. The overlay and corpus benchmarks are not included.
- A last job joins the ten outputs into `benchmarks/benchmark-vX.Y.Z.txt` and prints a `benchstat` comparison with the previous release's file in its log.

| `output_mode` | What happens to the file |
|---------------|--------------------------|
| `commit` | Committed and pushed to the branch given as `ref` (the release flow) |
| `pr` (default) | Committed to a new branch and opened as a pull request against main |
| `artifact` | Uploaded as a workflow artifact only |

The jobs run on whichever runner is free, so one file can hold several CPU models. Compare allocations between release files, not times.

### A release that has no file

```bash
gh workflow run benchmark.yml -f version=v1.X.Y -f ref=v1.X.Y -f output_mode=pr
```

This runs the benchmarks at the tag and opens a pull request adding the file. `./scripts/backfill-ci-benchmarks.sh v1.A.B v1.C.D` does the same for several releases and opens one pull request for all of them.

## Checking a change for a regression

Use the benchmarks that do no file I/O in the loop (their names contain `Core`, `Parsed` or `Bytes`), and run both revisions on one machine:

```bash
git switch main
make bench-quick > /tmp/base.txt
```

```bash
git switch my-branch
make bench-quick > /tmp/new.txt
```

```bash
benchstat /tmp/base.txt /tmp/new.txt
```

A change in `allocs/op` or `B/op` is real. A change in `ns/op` needs several alternating rounds before it means anything. Install `benchstat` with `go install golang.org/x/perf/cmd/benchstat@latest`.

`make bench-release VERSION=vX.Y.Z` runs a different set of packages locally (overlay, and no walker) and writes to `benchmarks/benchmark-vX.Y.Z.txt`, the path the CI file uses. It is not part of the release flow; do not commit its output over a CI file.

## Troubleshooting

- **The release script reports "Benchmark workflow run not found".** The run did not appear within its wait. Check the Actions tab, then run the script again: it skips the workflow once the file is on the branch.
- **The workflow failed in one package.** A package's benchmarks that fail still produce output (`|| true`), so read that job's log for the failing benchmark.
- **`benchstat` prints nothing useful.** Both files need the same benchmark names; a file from `make bench-quick` and a release file do not share most of them.
