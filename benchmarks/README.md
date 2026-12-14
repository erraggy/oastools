# Benchmark results

This directory holds the benchmark results recorded for each release.

| Path | What it is |
|------|------------|
| `benchmark-vX.Y.Z.txt` | Results for release X.Y.Z, produced in CI on linux/amd64 as raw `go test -bench` output |
| `local/benchmark-vX.Y.Z.txt` | Older results measured by hand on an Apple Silicon Mac (v1.9.10 through v1.33.1). Kept for reference; not comparable with the CI files |

The CI files are produced by the `Benchmarks` workflow when a release is prepared. It is started by `/prepare-release`, not by pushing a tag. See [BENCHMARK_UPDATE_PROCESS.md](../BENCHMARK_UPDATE_PROCESS.md).

The workflow's jobs run on whichever runner is free, so one file can hold several CPU models. Compare allocations and bytes per operation between two files, not times:

```bash
benchstat benchmarks/benchmark-v1.74.0.txt benchmarks/benchmark-v1.74.1.txt
```

[benchmarks.md](../benchmarks.md) says what is measured, which numbers to trust and how to run the benchmarks locally. Local runs (`benchmark-baseline.txt`, `benchmark-<timestamp>.txt`) are written to the repository root and are ignored by git.
