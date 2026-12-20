# Benchmarks

This page says what the oastools benchmarks measure, where their results are kept, which of their numbers to trust, and how to run them. The mechanisms behind the numbers are described in the [white paper's performance section](whitepaper.md#17-performance-analysis).

## What is measured

Each package keeps its benchmarks in `*_bench_test.go` files beside its code. Many of them run on the fixtures in `testdata/bench` (small, medium and large OAS 3 documents, small and medium OAS 2.0 documents, and three documents for joining). The corpus benchmarks run on real public documents and are kept apart, behind a build tag (see [Corpus benchmarks](#corpus-benchmarks)).

Many operations are measured two ways:

- **From a file or from bytes**: the operation reads and parses the document itself (`BenchmarkParse`, `BenchmarkJoin`, the `FilePath` case of `BenchmarkDiff`).
- **Pre-parsed**: the operation is given a `parser.ParseResult` parsed once before the loop (`BenchmarkValidateParsed`, `BenchmarkFixParsed`, `BenchmarkConvertParsedOAS2ToOAS3`, `BenchmarkJoinParsed`, the `Parsed` case of `BenchmarkDiff`, `BenchmarkApplyParsed`).

## Where results live

`benchmarks/benchmark-vX.Y.Z.txt` holds the results for release X.Y.Z, as raw `go test -bench` output.

These files are produced in CI by the `Benchmarks` workflow (`.github/workflows/benchmark.yml`). It is started by hand: `.claude/scripts/prepare-release.sh` triggers it on the release branch with `output_mode=commit`, so the file is committed to that branch before the release is tagged. The workflow runs one job per package, for parser, validator, fixer, httpvalidator, converter, joiner, differ, generator, builder and walker, each with `go test -bench=. -benchmem -benchtime=5s`. A last job joins the ten outputs into one file and compares it with the previous release's file using `benchstat`.

The overlay, `internal/jsonpath`, `internal/docpath` and corpus benchmarks are not in these files.

`benchmarks/local/` holds older results measured on an Apple M4 by hand. They are kept for reference and are not comparable with the CI files.

## Which numbers to trust

**Allocations and bytes per operation are deterministic. Time per operation is not.** Use `allocs/op` and `B/op` to compare two files. Use `ns/op` only between runs made on one machine.

Two things make time unreliable:

- **The CI machines differ.** Each package runs in its own job, and the jobs land on whatever runner is free. One release file can hold several CPU models; the v1.74.1 file holds four:

    ```bash
    grep -h "^cpu:" benchmarks/benchmark-v1.74.1.txt | sort | uniq -c
    ```

    A time difference between two release files may come from the CPU, not the code.

- **File I/O varies.** A benchmark that reads a file on every iteration (`BenchmarkParse`, `BenchmarkJoin`) also measures the filesystem cache and the system load. To detect a regression in the code, use the benchmarks that do no file I/O:

    | Package | Benchmark |
    |---------|-----------|
    | parser | `BenchmarkParseCore`, `BenchmarkParseBytes` |
    | validator | `BenchmarkValidateParsed` |
    | fixer | `BenchmarkFixParsed` |
    | converter | `BenchmarkConvertParsedOAS2ToOAS3`, `BenchmarkConvertParsedOAS3ToOAS2` |
    | joiner | `BenchmarkJoinParsed` |
    | differ | `BenchmarkDiff/Parsed` |
    | overlay | `BenchmarkApplyParsed` |

To compare two revisions for time, run both on one machine, alternate which one runs first over several rounds, and compare the results with `benchstat`.

## How to run them

All targets pass `-benchmem`. `BENCH_TIME` sets the time per benchmark and defaults to `5s` (`make bench BENCH_TIME=1s`).

| Target | What it runs |
|--------|--------------|
| `make bench` | Every benchmark in parser, validator, fixer, httpvalidator, converter, joiner, differ, generator and builder |
| `make bench-parser` (and `-validator`, `-fixer`, `-httpvalidator`, `-converter`, `-joiner`, `-differ`, `-generator`, `-builder`) | One package |
| `make bench-overlay` | The overlay and `internal/jsonpath` benchmarks |
| `make bench-quick` | Only the benchmarks whose names contain `Core`, `Parsed` or `Bytes`, at `2s` each |
| `make bench-fast` | `make bench` with `BENCH_TIME=1s` |
| `make bench-parallel` | The `make bench` packages, all at once; faster, but they compete for the CPU |
| `make bench-save` | `make bench` plus overlay, `internal/jsonpath` and `internal/docpath`, saved to `benchmark-<timestamp>.txt` |
| `make bench-baseline` | The same set, saved to `benchmark-baseline.txt` |
| `make bench-compare OLD=a.txt NEW=b.txt` | `benchstat a.txt b.txt` (a plain `diff` if `benchstat` is not installed) |
| `make bench-cpu`, `make bench-mem`, `make bench-profile` | Benchmarks with a CPU profile, a memory profile, or both, for `go tool pprof` |
| `make bench-corpus` | The corpus benchmarks (below) |

No target covers the walker benchmarks; run them with `go test -bench=. -benchmem ./walker`.

Install `benchstat` with `go install golang.org/x/perf/cmd/benchstat@latest`.

### Corpus benchmarks

The `BenchmarkCorpus_*` benchmarks in parser, validator, fixer, differ, joiner, converter and builder carry `//go:build corpus`, so a plain `go test -bench` skips them without a message. They read real public documents from `testdata/corpus`, which `make corpus-download` fetches. Run them with `make bench-corpus` (or `go test -tags=corpus -bench=BenchmarkCorpus ./parser`). They use a lot of memory: parsing the largest documents allocates gigabytes per operation.

## Measured results

### Pre-parsed workflows

Each row compares an operation reading a file with the same operation given a parse result.

| Operation | From a file | Pre-parsed | Speedup |
|-----------|-------------|------------|---------|
| Validate | 142 μs | 5.6 μs | 25x |
| Convert (2.0 to 3.0) | 140 μs | 6.6 μs | 21x |
| Join (two documents) | 205 μs | 3.8 μs | 54x |
| Diff | 415 μs | 14.6 μs | 28x |
| Fix | 140 μs | 3.9 μs | 36x |
| Overlay apply | 258 μs | 30.5 μs | 8x |

Measured on the small benchmark fixture (Apple M4, Go 1.26). The ratios are the claim; the times depend on the machine. The gain is smaller on a larger document, where the operation itself is a larger share of the work: validation is 17x faster pre-parsed on the large fixture.

### Parsing real documents

Parse cost of real documents (Apple M4, Go 1.26, `BenchmarkCorpus_ParseBytes`, which parses each document from memory):

| Document | Format | Time | Allocations |
|----------|--------|------|-------------|
| GitHub | JSON | 133 ms | 0.91M |
| Stripe | YAML | 174 ms | 1.94M |
| Microsoft Graph | YAML | 1.21 s | 14.7M |

The times depend on the machine; the allocation counts do not.

## Writing a benchmark

Use the `b.Loop()` form and call `b.ReportAllocs()`. `b.Loop()` does not report allocations by itself, and an ad hoc `go test -bench` run without `-benchmem` would show none. Do the setup, such as parsing, before the loop:

```go
func BenchmarkValidateParsedExample(b *testing.B) {
    parsed, err := parser.ParseWithOptions(parser.WithFilePath("api.yaml"))
    if err != nil {
        b.Fatal(err)
    }
    v := validator.New()

    b.ReportAllocs()
    for b.Loop() {
        if _, err := v.ValidateParsed(*parsed); err != nil {
            b.Fatal(err)
        }
    }
}
```

Read the input from memory, or parse it before the loop, unless the file read is what you mean to measure.

A benchmark for a pass that follows references between schemas needs a fixture whose schemas reference each other. On a fixture whose schemas barely do, a cost that grows with the references does not show. `BenchmarkValidateParsedSchemaRing` (`validator/validator_bench_test.go`) builds such a document: every operation reaches a ring of schemas.
