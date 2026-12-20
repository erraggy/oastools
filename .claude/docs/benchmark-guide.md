# Benchmark Guide

## Benchmark Test Requirements

**CRITICAL: Use the Go 1.24+ `for b.Loop()` pattern for all benchmarks.**

### Correct Pattern

```go
func BenchmarkOperation(b *testing.B) {
    // Setup (parsing, creating instances, etc.)
    source, err := parser.ParseWithOptions(
        parser.WithFilePath("file.yaml"),
        parser.WithValidateStructure(true),
    )
    require.NoError(b, err)

    b.ReportAllocs()
    for b.Loop() {  // ✅ Modern Go 1.24+ pattern
        _, err := Operation(source)
        require.NoError(b, err)
    }
}
```

### DO

- Call `b.ReportAllocs()`. `b.Loop()` does not report allocations on its own, so
  without it `go test -bench` shows no B/op or allocs/op unless `-benchmem` is
  passed. `make bench` passes it, an ad hoc run does not.

### DO NOT

- Use `for i := 0; i < b.N; i++` (old pattern)
- Call `b.ResetTimer()` for trivial setup

## Benchmark Reliability

**File-based benchmarks can vary ±50% due to I/O.** Use `*Core` or `*Parsed` benchmarks for reliable regression detection:

| Package | Reliable Benchmark |
|---------|-------------------|
| parser | `BenchmarkParseCore` |
| joiner | `BenchmarkJoinParsed` |
| validator | `BenchmarkValidateParsed` |
| fixer | `BenchmarkFixParsed` |
| converter | `BenchmarkConvertParsed*` |
| differ | `BenchmarkDiff/Parsed` |
| walker | `BenchmarkWalkSmallDocument`, `BenchmarkWalkMediumDocument` |

See [BENCHMARK_UPDATE_PROCESS.md](../../BENCHMARK_UPDATE_PROCESS.md) for detailed guidance.

## Corpus benchmarks need a build tag

The `BenchmarkCorpus_*` benchmarks in parser, validator, fixer, differ, joiner, converter and builder carry `//go:build corpus`, so a plain `go test -bench` never runs them and says nothing about their absence. Run them with `make bench-corpus` (or `-tags=corpus`). They read the real specs from `testdata/corpus` (`make corpus-download`) and are heavy: parsing Microsoft Graph allocates about 2.3 GB per operation.

To compare two revisions, export each with `git archive`, copy `testdata/corpus` into both, and alternate which one runs first over at least six rounds, then compare with `benchstat`. Trust allocations per operation over nanoseconds per operation (see "Benchmark Reliability" in CLAUDE.md).
