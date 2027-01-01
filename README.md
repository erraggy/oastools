<p align="center">
  <img src="docs/img/banner.svg" alt="oastools: for validating, parsing, fixing, converting, diffing, joining, and building specs" width="100%">
</p>

A complete, self-contained OpenAPI toolkit for Go with minimal dependencies.

[![CI: Go](https://github.com/erraggy/oastools/actions/workflows/go.yml/badge.svg)](https://github.com/erraggy/oastools/actions/workflows/go.yml)
[![CI: golangci-lint](https://github.com/erraggy/oastools/actions/workflows/golangci-lint.yml/badge.svg)](https://github.com/erraggy/oastools/actions/workflows/golangci-lint.yml)
[![codecov](https://codecov.io/gh/erraggy/oastools/graph/badge.svg?token=T8768QXQAX)](https://codecov.io/gh/erraggy/oastools)
[![Go Reference](https://pkg.go.dev/badge/github.com/erraggy/oastools.svg)](https://pkg.go.dev/github.com/erraggy/oastools)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT)
[![Try it Online](https://img.shields.io/badge/Try_it-Online-blue)](https://oastools.robnrob.com)

**Parse, validate, fix, convert, diff, join, overlay, walk, generate, and build OpenAPI documents (2.0 to 3.2), all in one tool.**

oastools is one Go engine that ships three ways:

| Use it as | For | Start here |
|-----------|-----|------------|
| 🖥️ **CLI** | Terminals, shell scripts and CI pipelines | [CLI Reference](https://erraggy.github.io/oastools/cli-reference/) |
| 📦 **Go library** | 12 public packages with one functional options API | [Developer Guide](https://erraggy.github.io/oastools/developer-guide/) |
| 🤖 **MCP server** | 17 tools for Claude Code, Cursor, VS Code and other AI agents | [MCP Server](https://erraggy.github.io/oastools/mcp-server/) |

New here? The [Visual Tour](https://erraggy.github.io/oastools/tour/) walks a fleet of three services from broken documents to a gated platform catalog.

## What It Does

**Spec Lifecycle**: [parser](https://pkg.go.dev/github.com/erraggy/oastools/parser) · [validator](https://pkg.go.dev/github.com/erraggy/oastools/validator) · [fixer](https://pkg.go.dev/github.com/erraggy/oastools/fixer) · [converter](https://pkg.go.dev/github.com/erraggy/oastools/converter)<br>
**Multi-Spec Ops**: [joiner](https://pkg.go.dev/github.com/erraggy/oastools/joiner) · [differ](https://pkg.go.dev/github.com/erraggy/oastools/differ) · [overlay](https://pkg.go.dev/github.com/erraggy/oastools/overlay)<br>
**Code & Query**: [generator](https://pkg.go.dev/github.com/erraggy/oastools/generator) · [builder](https://pkg.go.dev/github.com/erraggy/oastools/builder) · [walker](https://pkg.go.dev/github.com/erraggy/oastools/walker)<br>
**Runtime**: [httpvalidator](https://pkg.go.dev/github.com/erraggy/oastools/httpvalidator) · [oaserrors](https://pkg.go.dev/github.com/erraggy/oastools/oaserrors)

12 packages covering the full OpenAPI lifecycle. [See full details →](https://erraggy.github.io/oastools/)

## Highlights

- 📦 **Minimal Dependencies**: Only [`go.yaml.in/yaml`](https://pkg.go.dev/go.yaml.in/yaml/v4), [`golang.org/x/tools`](https://pkg.go.dev/golang.org/x/tools), [`golang.org/x/text`](https://pkg.go.dev/golang.org/x/text), and the [MCP Go SDK](https://github.com/modelcontextprotocol/go-sdk) at runtime
- ✅ **Battle-Tested**: 11,000+ tests, and a corpus of 24 public API documents (Stripe, GitHub, Kubernetes, MS Graph 45MB)
- ⚡ **Performance**: Parse a document once and reuse it: pre-parsed workflows run 8x to 54x faster, with [benchmarks](benchmarks.md) recorded for every release
- 📋 **OAS 2.0 to 3.2**: Full JSON Schema Draft 2020-12 for OAS 3.1+; JSON and YAML are detected automatically and written back in the format they came in
- 🔁 **Deterministic Output**: Documents, issues and generated code are written in a stable order, never in Go's map order
- 🤖 **AI-Ready**: Built-in [MCP server](https://erraggy.github.io/oastools/mcp-server/) exposes every capability to LLM agents, with a [Claude Code plugin](https://erraggy.github.io/oastools/claude-code-plugin/) for one-command setup
- 🌐 **Try Online**: [oastools.robnrob.com](https://oastools.robnrob.com), no install required

## Quick Start

### CLI

```bash
oastools validate openapi.yaml                          # Validate a spec
oastools fix -o fixed.yaml api.yaml                     # Auto-fix common errors
oastools convert -t 3.0.3 -o openapi.yaml swagger.yaml  # Convert versions
oastools diff --breaking v1.yaml v2.yaml                # Detect breaking changes
oastools join -o merged.yaml base.yaml ext.yaml         # Merge specs
oastools overlay apply -s openapi.yaml -o prod.yaml changes.yaml  # Apply an Overlay
oastools walk operations --method get openapi.yaml      # Query a spec
oastools generate --client --server -o ./gen -p api openapi.yaml  # Generate Go code
oastools mcp                                            # Start the MCP server (stdio)
```

Most commands also read a URL or stdin (`-`), so they chain:

```bash
oastools fix api.yaml | oastools validate -q -
```

### Library

```go
// Parse once, then validate and fix the parsed result
result, err := parser.ParseWithOptions(parser.WithFilePath("api.yaml"))
if err != nil {
    log.Fatal(err)
}
vResult, _ := validator.ValidateWithOptions(validator.WithParsed(*result))
fResult, _ := fixer.FixWithOptions(fixer.WithParsed(*result))
```

[Full library guide →](https://erraggy.github.io/oastools/developer-guide/)

## Installation

### CLI

```bash
brew install erraggy/oastools/oastools                   # Homebrew (macOS/Linux)
go install github.com/erraggy/oastools/cmd/oastools@latest  # Go install
```

Pre-built binaries for macOS, Linux, and Windows on the [Releases](https://github.com/erraggy/oastools/releases/latest) page.

#### Verifying a download

With the [GitHub CLI](https://cli.github.com/), check that a file is the one published with a release. Replace `v1.78.1` with the version you downloaded:

```bash
gh release verify-asset v1.78.1 oastools_Linux_x86_64.tar.gz --repo erraggy/oastools
```

Releases after v1.78.1 also carry a signed record of how they were built. This checks that our release workflow built the file:

```bash
gh attestation verify oastools_Linux_x86_64.tar.gz --repo erraggy/oastools \
  --signer-workflow erraggy/oastools/.github/workflows/release.yml
```

Homebrew checks each download against the checksum in the formula, and `go install` checks modules against the Go checksum database.

### Library

```bash
go get github.com/erraggy/oastools@latest
```

Requires Go 1.26+.

## Documentation

📚 **[Documentation Site](https://erraggy.github.io/oastools/)**: Guides, examples, and package deep dives

🗺️ **[Visual Tour](https://erraggy.github.io/oastools/tour/)**: Three ways in, one engine, and a worked example

📖 **[CLI Reference](https://erraggy.github.io/oastools/cli-reference/)**: All commands, flags, and output formats

🤖 **[MCP Server](https://erraggy.github.io/oastools/mcp-server/)**: LLM agent integration via Model Context Protocol

📦 **[API Reference](https://pkg.go.dev/github.com/erraggy/oastools)**: Go package documentation with runnable examples

## Contributing

Fork, branch, `make check`, [conventional commits](https://conventionalcommits.org). See [CONTRIBUTING.md](CONTRIBUTING.md) for the guide and [WORKFLOW.md](WORKFLOW.md) for the full process.

## License

MIT

_Initial code was generated by Claude Code using sonnet/opus with minor edits and full control by [@erraggy](https://github.com/erraggy)._
